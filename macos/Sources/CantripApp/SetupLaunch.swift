import AppKit
import Combine
import Foundation

@MainActor
final class SetupLaunch: ObservableObject {
    enum Step: String, CaseIterable {
        case microphone, accessibility, hotkey, model
        case loginItem = "login_item"
    }

    enum Notice: Equatable {
        case upgrade(String), requiredUpgrade(String), readOnly(String)
    }

    enum MicrophoneAccess {
        case notDetermined, denied, restricted, authorized
    }

    enum TapStatus: Equatable {
        case waiting, inactive(String), enabled(String, overridden: Bool)
    }

    enum HotkeyState: Equatable {
        case checking, needsConfirmation, waiting, inactive(String), active(String)
    }

    @Published private(set) var isVisible = false
    @Published private(set) var notice: Notice?
    @Published private(set) var isWorking = false
    @Published private(set) var activeStep: Step?
    @Published private(set) var problem: String?
    @Published private(set) var rowProblems: [Step: String] = [:]
    @Published private(set) var microphone: MicrophoneAccess?
    @Published private(set) var accessibilityGranted: Bool?
    @Published private(set) var loginStatus: LoginItemStatus?
    @Published private(set) var model: ModelLoadState?
    @Published private(set) var hotkeyState: HotkeyState = .checking
    @Published var hotkey = ""
    @Published private(set) var isRecordingHotkey = false
    @Published private(set) var heldModifiers = "" // Shown while recording, before the key itself is pressed.
    @Published private(set) var recordingProblem: String?

    private let run: ([String]) async throws -> Data
    private let engine: ParakeetEngine
    private let microphoneStatus: () -> MicrophoneAccess
    private let requestMicrophone: () async -> Void
    private let accessibilityStatus: () -> Bool
    private let requestAccessibility: () -> Void
    private let loginItem: any LoginItemService
    private let tapStatus: () -> TapStatus
    private let startManager: () -> Void
    private let pauseHotkey: (Bool) -> Void

    private var launched = false
    private var managerStarted = false
    private var upgradePrepared = false
    @Published private var status: Status?
    private var entryToRetry: Entry = .open
    private var confirmedHotkey: String?
    private var pendingHotkey: String? // Retained until the enabled tap acknowledges the save.
    private var suggestedHotkey = ""
    private var hotkeySaveFailed = false
    private var keyMonitor: Any?
    private var work: Task<Void, Never>?
    private var polling: Task<Void, Never>?
    private var presentation: UInt64 = 0
    private var probe: UInt64 = 0

    init(run: @escaping ([String]) async throws -> Data, engine: ParakeetEngine,
         microphoneStatus: @escaping () -> MicrophoneAccess, requestMicrophone: @escaping () async -> Void,
         accessibilityStatus: @escaping () -> Bool, requestAccessibility: @escaping () -> Void,
         loginItem: any LoginItemService, tapStatus: @escaping () -> TapStatus,
         startManager: @escaping () -> Void, pauseHotkey: @escaping (Bool) -> Void) {
        self.run = run
        self.engine = engine
        self.microphoneStatus = microphoneStatus
        self.requestMicrophone = requestMicrophone
        self.accessibilityStatus = accessibilityStatus
        self.requestAccessibility = requestAccessibility
        self.loginItem = loginItem
        self.tapStatus = tapStatus
        self.startManager = startManager
        self.pauseHotkey = pauseHotkey
    }

    deinit { polling?.cancel() }

    var canAct: Bool { isVisible && !isWorking && allowsActions }

    var canContinue: Bool {
        guard canAct, let next = status?.step else { return false }
        return verified(next)
    }

    var isReady: Bool {
        guard let status, status.can_run, status.next_step.isEmpty, problem == nil, rowProblems.isEmpty,
              case .active = hotkeyState else { return false }
        return microphone == .authorized && accessibilityGranted == true && model == .ready && loginStatus == .enabled
    }

    private var allowsActions: Bool { status != nil && notice == nil && problem == nil }

    func launch() async {
        guard !launched else { return }
        launched = true
        await enter(.launch)
    }

    func openSetup() async {
        guard launched else { return }
        if isVisible {
            await refresh()
            return
        }
        present()
        let window = presentation
        await refresh()
        await work?.value
        guard current(window) else { return }
        await enter(status == nil && entryToRetry == .launch ? .launch : .open)
    }

    func dismiss() {
        guard isVisible else { return }
        stopRecordingHotkey()
        presentation &+= 1
        polling?.cancel()
        polling = nil
        hotkeySaveFailed = false
        rowProblems = [:]
        isVisible = false
    }

    private func present() {
        guard !isVisible else { return }
        isVisible = true
        polling = Task { [weak self] in
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(1)) } catch { return }
                await self?.refresh()
            }
        }
    }

    private func current(_ window: UInt64) -> Bool { presentation == window }

    func refresh() async { _ = await refreshChecks(for: presentation) }

    private func refreshChecks(for window: UInt64) async -> Bool {
        guard isVisible, current(window) else { return false }
        probe &+= 1
        let request = probe
        let loadedModel = await engine.setupLoadState()
        guard current(window), request == probe else { return false }
        let audio = microphoneStatus()
        let trusted = accessibilityStatus()
        let login = loginItem.status
        let hotkey = observeHotkey()
        if model != loadedModel { model = loadedModel }
        if microphone != audio { microphone = audio }
        if accessibilityGranted != trusted { accessibilityGranted = trusted }
        if loginStatus != login { loginStatus = login }
        if hotkeyState != hotkey { hotkeyState = hotkey }
        return true
    }

    private func observeHotkey() -> HotkeyState {
        guard let status else { return .checking }
        guard status.outcomes[Step.hotkey.rawValue] == "completed" || confirmedHotkey != nil else { return .needsConfirmation }
        if hotkeySaveFailed { return .inactive("Hotkey not verified. Save it again to retry binding.") }
        switch tapStatus() {
        case .waiting: return .waiting
        case .inactive(let reason): return .inactive(reason)
        case .enabled(let binding, let overridden):
            if let pendingHotkey {
                guard HostBridge.sameHotkey(binding, pendingHotkey) else {
                    if overridden {
                        return .inactive("Cantrip is using \(HostBridge.hotkeySymbols(binding)) from CANTRIP_HOTKEY. Remove the override and reopen Cantrip to use the saved hotkey.")
                    }
                    return .inactive("Cantrip is still using \(HostBridge.hotkeySymbols(binding)). Save again to retry the binding.")
                }
                self.pendingHotkey = nil
            }
            if overridden && !(confirmedHotkey.map { HostBridge.sameHotkey(binding, $0) } ?? false) {
                return .inactive("CANTRIP_HOTKEY sets the running hotkey to \(HostBridge.hotkeySymbols(binding)). Save to confirm this binding, or remove the override and reopen Cantrip.")
            }
            updateHotkeySuggestion(binding)
            return .active(binding)
        }
    }

    func retrySetup() async {
        guard isVisible, problem != nil else { return }
        await enter(entryToRetry)
    }

    func applyUpgrade() async {
        guard isVisible else { return }
        switch notice {
        case .upgrade, .requiredUpgrade: await enter(.prepare(explicit: true))
        default: break
        }
    }

    private enum Entry: Equatable {
        case launch, open, prepare(explicit: Bool)
    }

    private func enter(_ entry: Entry) async {
        await serialize { [self] window in
            problem = nil
            entryToRetry = entry
            do {
                switch entry {
                case .launch, .open:
                    let status = try await readStatus(entry == .launch ? "--start" : "--status")
                    guard current(window) else { return }
                    entryToRetry = .open
                    if entry == .launch {
                        switch status.kind {
                        case .notStarted, .incomplete, .incompatible: present()
                        case .compatible, .newer: if status.notify { present() }
                        case .current: break
                        }
                        apply(status)
                        if status.kind == .incomplete || status.kind == .notStarted {
                            try await prepare(explicit: false, window: window)
                        }
                    } else {
                        apply(status)
                        if status.next_step == "config" && notice == nil {
                            entryToRetry = .prepare(explicit: false)
                            throw SetupError.configPending
                        }
                    }
                case .prepare(let explicit):
                    try await prepare(explicit: explicit, window: window)
                    if explicit { await recordVerifiedPrefix(window) }
                }
                guard current(window), isVisible else { return }
                await suggestHotkey(window)
            } catch {
                guard current(window) else { return }
                problem = error.localizedDescription
                present()
            }
            await refresh()
        }
    }

    private func prepare(explicit: Bool, window: UInt64) async throws {
        entryToRetry = .prepare(explicit: explicit)
        _ = try await run(["setup", "--prepare"] + (explicit ? ["--explicit"] : []))
        if explicit { upgradePrepared = true }
        entryToRetry = .open
        let status = try await readStatus("--status")
        guard current(window) else { return }
        apply(status)
        if status.next_step == "config" && notice == nil { throw SetupError.configPending }
    }

    private func suggestHotkey(_ window: UInt64) async {
        guard pendingHotkey == nil else { return }
        struct ConfigHotkey: Decodable { let hotkey: String }
        do {
            let data = try await run(["status", "--json", "--no-health"])
            let suggestion = try JSONDecoder().decode(ConfigHotkey.self, from: data).hotkey
            guard current(window) else { return }
            updateHotkeySuggestion(suggestion)
        } catch {
            if current(window) { rowProblems[.hotkey] = error.localizedDescription }
        }
    }

    private func updateHotkeySuggestion(_ suggestion: String) {
        if hotkey == suggestedHotkey && hotkey != suggestion { hotkey = suggestion }
        suggestedHotkey = suggestion
    }

    private func apply(_ status: Status) {
        self.status = status
        switch status.kind {
        case .newer: notice = .readOnly(status.message)
        case .compatible where !upgradePrepared: notice = .upgrade(status.message)
        case .incompatible where !upgradePrepared: notice = .requiredUpgrade(status.message)
        default: notice = nil
        }
        if status.kind != .newer, !status.next_step.isEmpty, status.next_step != "config", status.step == nil {
            problem = "This app does not recognize setup step ‘\(status.next_step)’. Use a matching Cantrip app and CLI, then retry."
        }
    }

    func perform(_ step: Step) async {
        guard canAct else { return }
        let draft = hotkey
        let value = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        await serialize(step: step) { [self] window in
            guard await checkBeforeAction(window) else { return }
            rowProblems[step] = nil
            do {
                switch step {
                case .microphone:
                    if microphoneStatus() != .authorized { await requestMicrophone() }
                case .accessibility:
                    if !accessibilityStatus() { requestAccessibility() }
                case .hotkey:
                    try HostBridge.validateSetupHotkey(value)
                    _ = try await run(["config", "set", "hotkey", value])
                    confirmedHotkey = value
                    pendingHotkey = value
                    hotkeySaveFailed = false
                    suggestedHotkey = draft
                    if current(window) { updateHotkeySuggestion(value) }
                case .model:
                    do { try await engine.loadForSetup() } catch {
                        _ = await refreshChecks(for: window)
                        return
                    }
                case .loginItem:
                    if loginItem.status == .notRegistered { try loginItem.register() }
                    if loginItem.status == .requiresApproval { loginItem.openSettings() }
                }
            } catch {
                guard current(window) else { return }
                if step == .hotkey { hotkeySaveFailed = true }
                rowProblems[step] = error.localizedDescription
                await refresh()
                return
            }
            await recordVerifiedPrefix(window)
        }
    }

    func startRecordingHotkey() {
        guard canAct, !isRecordingHotkey else { return }
        isRecordingHotkey = true
        pauseHotkey(true)
        // A monitor sees keys before menus and buttons do, so ⌘W or Return can be recorded too.
        keyMonitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .flagsChanged]) { [weak self] event in
            MainActor.assumeIsolated { self?.recordKey(event) }
            return nil
        }
    }

    func stopRecordingHotkey() {
        guard isRecordingHotkey else { return }
        if let keyMonitor { NSEvent.removeMonitor(keyMonitor) }
        keyMonitor = nil
        isRecordingHotkey = false
        heldModifiers = ""
        recordingProblem = nil
        pauseHotkey(false)
    }

    func recordKey(_ event: NSEvent) {
        guard isRecordingHotkey else { return }
        let modifiers = CGEventFlags(rawValue: UInt64(event.modifierFlags.intersection([.control, .option, .shift, .command]).rawValue))
        guard event.type == .keyDown else {
            heldModifiers = HostBridge.modifierSymbols(modifiers)
            return
        }
        guard !event.isARepeat else { return }
        if event.keyCode == 53, modifiers.isEmpty { return cancelHotkeyChange() }
        do {
            hotkey = try HostBridge.hotkeySpec(keyCode: event.keyCode, modifiers: modifiers)
            stopRecordingHotkey()
            Task { await perform(.hotkey) }
        } catch {
            recordingProblem = error.localizedDescription
        }
    }

    /// Drops an unsaved hotkey, and any failure to save it, in favor of the one in use.
    func cancelHotkeyChange() {
        stopRecordingHotkey()
        guard canAct else { return }
        hotkey = suggestedHotkey
        hotkeySaveFailed = false
        rowProblems[.hotkey] = nil
        hotkeyState = observeHotkey()
    }

    func continueSetup() async {
        guard canContinue else { return }
        await serialize(step: status?.step) { [self] window in
            guard await checkBeforeAction(window) else { return }
            await recordVerifiedPrefix(window)
        }
    }

    private func checkBeforeAction(_ window: UInt64) async -> Bool {
        do {
            let status = try await readStatus("--status")
            guard current(window) else { return false }
            apply(status)
            if status.next_step == "config" && notice == nil {
                entryToRetry = .prepare(explicit: false)
                throw SetupError.configPending
            }
            return allowsActions
        } catch {
            if current(window) { problem = error.localizedDescription }
            return false
        }
    }

    private func recordVerifiedPrefix(_ window: UInt64) async {
        while current(window) {
            guard await refreshChecks(for: window) else { continue }
            guard current(window), allowsActions, let next = status?.step, verified(next) else { return }
            activeStep = next
            rowProblems[next] = nil
            do {
                _ = try await run(["setup", "--record-step", next.rawValue, "completed"])
            } catch {
                if current(window) { rowProblems[next] = "Could not save setup progress. \(error.localizedDescription)" }
                return
            }
            // Re-read even if the window closed during the write: Go may now permit startup.
            guard await checkBeforeAction(window) else { return }
            if status?.step == next {
                rowProblems[next] = "Cantrip did not confirm this setup receipt. Retry saving progress."
                return
            }
        }
    }

    private func verified(_ step: Step) -> Bool {
        switch step {
        case .microphone: return microphone == .authorized
        case .accessibility: return accessibilityGranted == true
        // A saved binding is enough for the receipt. A live tap cannot be a prerequisite for first startup.
        case .hotkey: return confirmedHotkey != nil && !hotkeySaveFailed
        case .model: return model == .ready
        case .loginItem: return loginStatus == .enabled
        }
    }

    private func serialize(step: Step? = nil, _ action: @escaping (UInt64) async -> Void) async {
        guard work == nil else { return }
        stopRecordingHotkey() // Its save would be refused until this action ends.
        let window = presentation
        probe &+= 1
        isWorking = true
        activeStep = step
        let task = Task {
            await action(window)
            activeStep = nil
            isWorking = false
            work = nil
        }
        work = task
        await task.value
    }

    private func readStatus(_ action: String) async throws -> Status {
        let data = try await run(["setup", action, "--json"])
        let status = try JSONDecoder().decode(Status.self, from: data)
        let ids = status.steps.map(\.id)
        guard ids.first == "config", Set(ids).count == ids.count,
              Set(Step.allCases.map(\.rawValue)).isSubset(of: ids),
              status.next_step.isEmpty ? status.steps.allSatisfy(status.receipted) : ids.contains(status.next_step) else {
            throw SetupError.invalidStatus
        }
        if status.can_run && !managerStarted {
            managerStarted = true
            startManager()
        }
        return status
    }

    private struct Status: Decodable {
        enum Kind: String, Decodable {
            case notStarted = "not_started"
            case incomplete, current, newer
            case compatible = "older_compatible"
            case incompatible = "older_incompatible"
        }
        struct PolicyStep: Decodable { let id: String; let optional: Bool }
        let kind: Kind
        let can_run: Bool
        let next_step: String
        let steps: [PolicyStep]
        let outcomes: [String: String]
        let notify: Bool
        var step: Step? { Step(rawValue: next_step) }

        func receipted(_ step: PolicyStep) -> Bool {
            switch outcomes[step.id] {
            case "completed": return true
            case "declined", "not_applicable": return step.optional
            default: return false
            }
        }
        var message: String { messageText ?? "Cantrip setup has changed." }
        private let messageText: String?

        private enum CodingKeys: String, CodingKey {
            case kind, can_run, next_step, steps, outcomes, notify
            case messageText = "message"
        }
    }

    private enum SetupError: LocalizedError {
        case configPending, invalidStatus

        var errorDescription: String? {
            switch self {
            case .configPending: return "Cantrip could not prepare its configuration. Retry setup before changing any checks."
            case .invalidStatus: return "Cantrip returned an invalid setup status. Use a matching Cantrip app and CLI, then retry."
            }
        }
    }
}
