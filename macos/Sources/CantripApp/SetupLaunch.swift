import Combine
import Foundation

@MainActor
final class SetupLaunch: ObservableObject {
    enum Step: String {
        case microphone, accessibility, hotkey, model
        case loginItem = "login_item"
    }

    enum Screen: Equatable {
        case offer(String), incompatible(String), newer(String)
        case step(Step), complete
        case readLaunchStatus, readSetupStatus, prepare(explicit: Bool), resume
    }

    @Published private(set) var screen: Screen?
    @Published private(set) var busy = false
    @Published private(set) var problem: String?
    @Published private(set) var model: ModelLoadState?
    @Published var hotkey = ""

    private let run: ([String]) async throws -> Data
    private let engine: ParakeetEngine
    private let microphone: () async -> Bool
    private let accessibility: () -> Bool
    private let loginItem: any LoginItemService
    private let startManager: () async -> Void
    private var launched = false
    private var managerStarted = false

    init(run: @escaping ([String]) async throws -> Data, engine: ParakeetEngine,
         microphone: @escaping () async -> Bool, accessibility: @escaping () -> Bool,
         loginItem: any LoginItemService, startManager: @escaping () async -> Void) {
        self.run = run
        self.engine = engine
        self.microphone = microphone
        self.accessibility = accessibility
        self.loginItem = loginItem
        self.startManager = startManager
    }

    func launch() async {
        guard !launched else { return }
        launched = true
        await attempt { try await readLaunchStatus() }
    }

    func openSetup() async {
        guard launched, !busy else { return }
        if case .step = screen { return }
        await attempt { try await readSetupStatus() }
    }

    func dismiss() {
        guard !busy else { return }
        screen = nil
    }

    func proceed() async {
        guard let screen else { return }
        await attempt {
            switch screen {
            case .readLaunchStatus: try await readLaunchStatus()
            case .readSetupStatus: try await readSetupStatus()
            case .offer, .incompatible: try await prepare(explicit: true)
            case .prepare(let explicit): try await prepare(explicit: explicit)
            case .resume: try await resume()
            case .step(let step): try await complete(step)
            case .newer, .complete: self.screen = nil
            }
        }
    }

    private func attempt(_ action: () async throws -> Void) async {
        guard !busy else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do { try await action() }
        catch { problem = error.localizedDescription }
    }

    private func readLaunchStatus() async throws {
        // The Go store claims one-time notices; the app does not write its own setup state.
        let status: Status
        do { status = try await readStatus("--start") }
        catch { screen = .readLaunchStatus; throw error }
        if status.can_run { await startManagerOnce() }
        switch status.kind {
        case .notStarted, .incomplete: try await prepare(explicit: false)
        case .incompatible: screen = .incompatible(status.message)
        case .compatible: screen = status.notify ? .offer(status.message) : nil
        case .newer: screen = status.notify ? .newer(status.message) : nil
        case .current: screen = nil
        }
    }

    private func readSetupStatus() async throws {
        let status: Status
        do { status = try await readStatus("--status") }
        catch { screen = .readSetupStatus; throw error }
        switch status.kind {
        case .newer: screen = .newer(status.message)
        case .incompatible: screen = .incompatible(status.message)
        case .current:
            if status.can_run { await startManagerOnce() }
            screen = .complete
        default: try await prepare(explicit: true)
        }
    }

    private func prepare(explicit: Bool) async throws {
        do { _ = try await run(["setup", "--prepare"] + (explicit ? ["--explicit"] : [])) }
        catch { screen = .prepare(explicit: explicit); throw error }
        try await resume()
    }

    private func resume() async throws {
        do {
            let status = try await readStatus("--status")
            if status.kind == .newer {
                screen = .newer(status.message)
            } else if let step = Step(rawValue: status.next_step) {
                if step == .hotkey {
                    let data = try await run(["status", "--json", "--no-health"])
                    hotkey = try JSONDecoder().decode(ConfigHotkey.self, from: data).hotkey
                }
                screen = .step(step)
            } else if status.kind == .current, status.can_run {
                await startManagerOnce()
                screen = .complete
            } else {
                throw SetupError.unknownStep(status.next_step)
            }
        } catch {
            screen = .resume
            throw error
        }
    }

    private func complete(_ step: Step) async throws {
        switch step {
        case .microphone:
            guard await microphone() else { throw SetupError.microphoneDenied }
        case .accessibility:
            guard accessibility() else { throw SetupError.accessibilityDenied }
        case .hotkey:
            let value = hotkey.trimmingCharacters(in: .whitespacesAndNewlines)
            try HostBridge.validateSetupHotkey(value)
            _ = try await run(["config", "set", "hotkey", value])
        case .model:
            model = .loading
            do {
                try await engine.loadForSetup { [weak self] phase in await self?.reportModel(phase) }
                model = .ready
            } catch {
                model = .failed(error.localizedDescription)
                return
            }
        case .loginItem:
            try loginItem.register()
        }
        _ = try await run(["setup", "--record-step", step.rawValue, "completed"])
        try await resume()
    }

    private func reportModel(_ phase: ModelLoadState) { model = phase }

    private func startManagerOnce() async {
        guard !managerStarted else { return }
        managerStarted = true
        await startManager()
    }

    private func readStatus(_ action: String) async throws -> Status {
        let data = try await run(["setup", action, "--json"])
        return try JSONDecoder().decode(Status.self, from: data)
    }

    private struct ConfigHotkey: Decodable { let hotkey: String }

    private struct Status: Decodable {
        enum Kind: String, Decodable {
            case notStarted = "not_started"
            case incomplete, current, newer
            case compatible = "older_compatible"
            case incompatible = "older_incompatible"
        }
        let kind: Kind
        let can_run: Bool
        let next_step: String
        let notify: Bool
        var message: String { messageText ?? "Cantrip setup has changed." }
        private let messageText: String?

        private enum CodingKeys: String, CodingKey {
            case kind, can_run, next_step, notify
            case messageText = "message"
        }
    }

    private enum SetupError: LocalizedError {
        case microphoneDenied, accessibilityDenied, unknownStep(String)

        var errorDescription: String? {
            switch self {
            case .microphoneDenied:
                return "Allow Cantrip in System Settings → Privacy & Security → Microphone, then click Retry."
            case .accessibilityDenied:
                return "Allow Cantrip in System Settings → Privacy & Security → Accessibility, then click Retry."
            case .unknownStep(let step): return "Cantrip could not resume setup at step ‘\(step)’."
            }
        }
    }
}
