import AppKit
import AVFoundation
import Combine
import Foundation

struct CantripState: Decodable {
    var pid: Int = 0
    var phase: String = "stopped"
    var hotkey: String = ""
    var model: String = "istupakov/parakeet-tdt-0.6b-v3-onnx"
    var local_endpoint: String?
    var local_model: String?
    var asr_mode: String = "auto"
    var asr_prefer: String = "local"
    var last_asr_kind: String = ""
    var last_asr_fallback: Bool = false
    var glow_target: String = "window"
    var glow_style: String = ""
    var theme_error: String?
    var preview_owner: String?
    var preview_mode: String?
    var sounds: Bool = true
    var postprocess_enabled: Bool = false
    var postprocess_model: String = ""
    var deliveries: Int = 0
    var last_text: String = ""
    var last_error: String = ""
    var last_latency_ms: Int = 0
    var last_asr_latency_ms: Int = 0
    var last_llm_latency_ms: Int = 0

    init() {}

    private enum CodingKeys: String, CodingKey {
        case pid, phase, hotkey, model, local_endpoint, local_model
        case asr_mode, asr_prefer, last_asr_kind, last_asr_fallback
        case glow_target, glow_style, sounds, theme_error, preview_owner, preview_mode
        case postprocess_enabled, postprocess_model
        case deliveries, last_text, last_error, last_latency_ms, last_asr_latency_ms, last_llm_latency_ms
    }

    init(from decoder: Decoder) throws {
        self.init()
        let c = try decoder.container(keyedBy: CodingKeys.self)
        pid = try c.decodeIfPresent(Int.self, forKey: .pid) ?? pid
        phase = try c.decodeIfPresent(String.self, forKey: .phase) ?? phase
        hotkey = try c.decodeIfPresent(String.self, forKey: .hotkey) ?? hotkey
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? model
        local_endpoint = try c.decodeIfPresent(String.self, forKey: .local_endpoint)
        local_model = try c.decodeIfPresent(String.self, forKey: .local_model)
        asr_mode = try c.decodeIfPresent(String.self, forKey: .asr_mode) ?? asr_mode
        asr_prefer = try c.decodeIfPresent(String.self, forKey: .asr_prefer) ?? asr_prefer
        last_asr_kind = try c.decodeIfPresent(String.self, forKey: .last_asr_kind) ?? last_asr_kind
        last_asr_fallback = try c.decodeIfPresent(Bool.self, forKey: .last_asr_fallback) ?? last_asr_fallback
        glow_target = try c.decodeIfPresent(String.self, forKey: .glow_target) ?? glow_target
        glow_style = try c.decodeIfPresent(String.self, forKey: .glow_style) ?? glow_style
        theme_error = try c.decodeIfPresent(String.self, forKey: .theme_error)
        preview_owner = try c.decodeIfPresent(String.self, forKey: .preview_owner)
        preview_mode = try c.decodeIfPresent(String.self, forKey: .preview_mode)
        sounds = try c.decodeIfPresent(Bool.self, forKey: .sounds) ?? sounds
        postprocess_enabled = try c.decodeIfPresent(Bool.self, forKey: .postprocess_enabled) ?? postprocess_enabled
        postprocess_model = try c.decodeIfPresent(String.self, forKey: .postprocess_model) ?? postprocess_model
        deliveries = try c.decodeIfPresent(Int.self, forKey: .deliveries) ?? deliveries
        last_text = try c.decodeIfPresent(String.self, forKey: .last_text) ?? last_text
        last_error = try c.decodeIfPresent(String.self, forKey: .last_error) ?? last_error
        last_latency_ms = try c.decodeIfPresent(Int.self, forKey: .last_latency_ms) ?? last_latency_ms
        last_asr_latency_ms = try c.decodeIfPresent(Int.self, forKey: .last_asr_latency_ms) ?? last_asr_latency_ms
        last_llm_latency_ms = try c.decodeIfPresent(Int.self, forKey: .last_llm_latency_ms) ?? last_llm_latency_ms
    }
}

struct ASRHealthEntry: Decodable {
    let ok: Bool
    let latency_ms: Int
    let detail: String?
    let bundled: Bool?
    let endpoint: String?
    let model: String?
}

struct StatusJSON: Decodable {
    let state: CantripState?
    let health: [String: ASRHealthEntry]?

    enum ReadError: Error {
        case launch, response
    }

    static func read(cli: URL, environment: [String: String], includeHealth: Bool = false) throws(ReadError) -> StatusJSON {
        let process = Process()
        process.executableURL = cli
        process.arguments = includeHealth ? ["status", "--json"] : ["status", "--json", "--no-health"]
        process.environment = environment
        let output = Pipe()
        process.standardOutput = output
        process.standardError = FileHandle.nullDevice
        do { try process.run() } catch { throw .launch }
        let data = output.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        guard process.terminationStatus == 0, let status = try? JSONDecoder().decode(Self.self, from: data) else {
            throw .response
        }
        return status
    }
}

/// Supervises the bundled pure-Go `cantrip` daemon, observes `cantrip-state.json`,
/// and runs CLI actions cleanly from SwiftUI.
@MainActor
final class DaemonManager: ObservableObject {
    @Published var state = CantripState()
    @Published var startupError: String = ""
    @Published var cliError: String = ""
    @Published var startupSucceeded = false
    @Published var copiedFeedback = false
    @Published var daemonRunning = false

    var spell: SpellState {
        guard startupSucceeded, daemonRunning else { return SpellState(act: .stopped, deliveries: state.deliveries) }
        let act: SpellState.Act = switch state.phase {
        case "listening", "preview": .speaking
        case "transcribing", "pasting": .working
        case "stopped": .stopped
        default: .idle
        }
        return SpellState(act: act, deliveries: state.deliveries)
    }

    var isActive: Bool {
        startupSucceeded && ["listening", "transcribing", "pasting", "preview"].contains(state.phase)
    }

    @Published private var lastLocalHealth: ASRHealthEntry?
    @Published private var lastRemoteHealth: ASRHealthEntry?
    @Published private var healthProbeStatus: String? = "checking..."
    @Published private var bundledModelState: LocalRecognitionState?
    private var healthProbeSeq: UInt64 = 0

    let runtimeDir: String
    let daemonSockPath: String
    let overlaySockPath: String
    let hostSockPath: String
    let audioSockPath: String
    let stateFilePath: String
    let configFilePath: String

    private var lockFD: Int32 = -1
    private var isRunning = false
    @Published private(set) var themeSelectionError: String?
    @Published private(set) var themeSelectionWarning: String?
    @Published private(set) var themePreviewError: String?
    @Published private(set) var savingFlavor: String?
    var liveFlavorID: String? {
        guard startupSucceeded, daemonRunning, hasOwnedState, !state.glow_style.isEmpty else { return nil }
        return state.glow_style
    }
    private(set) lazy var pickerCatalog = ThemePickerCatalog { [weak self] args in
        guard let self else { return Self.pickerUnavailable }
        return await self.runPickerCLI(args)
    }
    private lazy var themePicker = ThemePickerCommands(run: { [weak self] args in
        guard let self else { return Self.pickerUnavailable }
        let result = await self.runPickerCLI(args)
        self.reloadState()
        return result
    }, usesVersionedSelection: { [weak self] in self?.pickerCatalog.catalog?.configuredStyle != nil },
       liveID: { [weak self] in self?.liveFlavorID }, canPreview: { [weak self] in
        guard let self else { return false }
        return self.startupSucceeded && self.daemonRunning && self.state.preview_owner != "dev"
    }, selectionSaved: { [weak self] in self?.pickerCatalog.selectionSaved($0) },
       reportSaving: { [weak self] in self?.savingFlavor = $0 },
       reportSelection: { [weak self] in self?.themeSelectionError = $0 },
       reportWarning: { [weak self] in self?.themeSelectionWarning = $0 },
       reportPreview: { [weak self] in self?.themePreviewError = $0 })
    private var daemonProc: Process?
    private var hasOwnedState = false
    private var pollTimer: Timer?
    private let processEnvironment: [String: String]
    private let loginShellEnvironment: @Sendable () -> [String: String]
    private let cliBinary: String
    private var cliEnvironment: [String: String]?
    private let overlay: OverlayController
    private let hostBridge: HostBridge
    private let localRecognition: ParakeetEngine

    private var accessibilityPrompted = false
    private(set) lazy var setup = SetupLaunch(run: { [weak self] args in
        guard let self else { throw CancellationError() }
        let environment = await self.resolveCLIEnvironment()
        let result = await CantripCLI.run(binary: self.cliBinary, environment: environment, args: args, captureOutput: true)
        if let error = result.error { throw SetupCommandError(message: error) }
        return result.output
    }, engine: localRecognition, microphoneStatus: {
        switch AVCaptureDevice.authorizationStatus(for: .audio) {
        case .authorized: return .authorized
        case .notDetermined: return .notDetermined
        case .denied: return .denied
        default: return .restricted
        }
    }, requestMicrophone: {
        if AVCaptureDevice.authorizationStatus(for: .audio) == .notDetermined {
            _ = await AVCaptureDevice.requestAccess(for: .audio)
        } else {
            Self.openPrivacySettings("Microphone")
        }
    }, accessibilityStatus: HostBridge.hasAccessibility, requestAccessibility: { [weak self] in
        guard let self else { return }
        // Always ask: it lists Cantrip in System Settings again if the entry was removed. Open Settings
        // only on a later click, because it would cover the macOS prompt.
        _ = HostBridge.requestAccessibility()
        if self.accessibilityPrompted { Self.openPrivacySettings("Accessibility") }
        self.accessibilityPrompted = true
    }, loginItem: MainAppLoginItem(), tapStatus: { [weak self] in
        self?.setupHotkeyTap() ?? .waiting
    }, startManager: { [weak self] in self?.startAll() }, pauseHotkey: { [weak self] in self?.hostBridge.pauseHotkey($0) })

    private static func openPrivacySettings(_ pane: String) {
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_\(pane)") {
            NSWorkspace.shared.open(url)
        }
    }

    private func setupHotkeyTap() -> SetupLaunch.TapStatus {
        if !startupError.isEmpty { return .inactive("\(startupError) Quit and reopen Cantrip to retry startup.") }
        guard startupSucceeded, daemonRunning, let child = daemonProc, child.isRunning else { return .waiting }
        guard hasOwnedState, state.phase != "stopped", !state.hotkey.isEmpty else {
            return .inactive("Cannot read the running hotkey. Save again to retry binding.")
        }
        if state.last_error.hasPrefix("invalid config (") { return .inactive(state.last_error) }
        guard HostBridge.hasAccessibility() else {
            return .inactive("Allow Accessibility to enable the global hotkey.")
        }
        guard hostBridge.hasEnabledHotkey(state.hotkey, daemonPID: child.processIdentifier) else {
            return .inactive("The tap for \(HostBridge.hotkeySymbols(state.hotkey)) is not enabled. Check Accessibility or save again to retry binding.")
        }
        let override = cliEnvironment?["CANTRIP_HOTKEY"] ?? ""
        return .enabled(state.hotkey, overridden: !override.isEmpty)
    }

    private struct SetupCommandError: LocalizedError {
        let message: String
        var errorDescription: String? { message }
    }

    private var currentLocalHealth: ASRHealthEntry? {
        guard state.asr_mode != "remote", let local = lastLocalHealth else { return nil }
        if local.bundled == true {
            guard let endpoint = local.endpoint, endpoint == state.local_endpoint,
                  local.model == state.local_model else { return nil }
        }
        return local
    }

    private var liveBundledReadiness: LocalRecognitionState? {
        // Only replace a model state reported by the validated bundled route, not an
        // HTTP, socket or model-validation failure.
        guard let local = currentLocalHealth, local.bundled == true, !local.ok,
              local.detail == "loading" || local.detail == "model error" else { return nil }
        return bundledModelState
    }

    var asrHealthSummary: String {
        if let healthProbeStatus { return healthProbeStatus }
        var parts: [String] = []
        if let live = liveBundledReadiness {
            switch live {
            case .loading: parts.append("downloading/compiling")
            case .ready: parts.append("local ready")
            case .modelError: parts.append("local model error")
            }
        } else if let local = currentLocalHealth {
            if local.ok {
                parts.append("local ready (\(local.latency_ms)ms)")
            } else {
                parts.append("local \(local.bundled == true ? (local.detail ?? "unavailable") : "offline")")
            }
        }
        if let remote = lastRemoteHealth, remote.ok { parts.append("remote \(remote.latency_ms)ms") }
        return parts.isEmpty ? "offline" : parts.joined(separator: " · ")
    }

    var bundledModelFailed: Bool {
        if let live = liveBundledReadiness { return live == .modelError }
        guard let local = currentLocalHealth else { return false }
        return local.bundled == true && !local.ok && local.detail == "model error"
    }

    var asrModeHealthy: Bool {
        let locOK = currentLocalHealth?.ok == true || liveBundledReadiness == .ready
        let remOK = lastRemoteHealth?.ok == true
        switch state.asr_mode {
        case "local": return locOK
        case "remote": return remOK
        default: return locOK || remOK
        }
    }

    init(processEnvironment env: [String: String] = ProcessInfo.processInfo.environment,
         loginShellEnvironment: @escaping @Sendable () -> [String: String] = { LoginShell.environment() },
         cliBinary: String = Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/cantrip").path,
         engine: ParakeetEngine = ParakeetEngine()) {
        processEnvironment = env
        self.loginShellEnvironment = loginShellEnvironment
        self.cliBinary = cliBinary
        if let envDir = env["XDG_RUNTIME_DIR"], !envDir.isEmpty {
            runtimeDir = envDir
        } else {
            runtimeDir = (NSTemporaryDirectory() as NSString).appendingPathComponent("cantrip-\(getuid())")
        }

        func envOrDefault(_ key: String, _ fallback: String) -> String {
            if let v = env[key], !v.isEmpty { return v }
            return fallback
        }

        daemonSockPath = envOrDefault("CANTRIP_SOCK", (runtimeDir as NSString).appendingPathComponent("cantrip.sock"))
        overlaySockPath = envOrDefault("CANTRIP_OVERLAY_SOCK", (runtimeDir as NSString).appendingPathComponent("cantrip-overlay.sock"))
        hostSockPath = envOrDefault("CANTRIP_HOST_SOCK", (runtimeDir as NSString).appendingPathComponent("cantrip-host.sock"))
        audioSockPath = envOrDefault("CANTRIP_AUDIO_SOCK", (runtimeDir as NSString).appendingPathComponent("cantrip-audio.sock"))
        stateFilePath = envOrDefault("CANTRIP_STATE_FILE", (runtimeDir as NSString).appendingPathComponent("cantrip-state.json"))
        configFilePath = envOrDefault("CANTRIP_CONFIG", (NSHomeDirectory() as NSString).appendingPathComponent(".config/cantrip/config.toml"))

        overlay = OverlayController(sockPath: overlaySockPath)
        localRecognition = engine
        hostBridge = HostBridge(
            hostSockPath: hostSockPath,
            audioSockPath: audioSockPath,
            daemonSockPath: daemonSockPath,
            recognitionEngine: engine
        )
    }

    private static func isLexicallyCleanPath(_ path: String) -> Bool {
        if path.isEmpty || path.hasSuffix("/") {
            return false
        }
        let rawParts = path.split(separator: "/", omittingEmptySubsequences: false)
        let parts = path.hasPrefix("/") ? rawParts.dropFirst() : rawParts[...]
        if parts.isEmpty {
            return false
        }
        for comp in parts {
            if comp.isEmpty || comp == "." || comp == ".." {
                return false
            }
        }
        return true
    }

    private func validateAllRuntimeParents() throws {
        var dirs = Set<String>()
        dirs.insert(runtimeDir)
        for p in [daemonSockPath, overlaySockPath, hostSockPath, audioSockPath, stateFilePath] {
            guard Self.isLexicallyCleanPath(p) else {
                throw UnixSocketError.unsafeRuntimeDir("path must be clean (no '..', '.', or redundant '/'): \(p)")
            }
            dirs.insert((p as NSString).deletingLastPathComponent)
        }
        for d in dirs {
            try UnixSocket.validateRuntimeDir(d)
        }
    }

    private func unwindPartialStartup() {
        isRunning = false
        startupSucceeded = false
        hasOwnedState = false
        healthProbeSeq &+= 1
        lastLocalHealth = nil
        lastRemoteHealth = nil
        healthProbeStatus = "unavailable"
        hostBridge.stop()
        overlay.stop()
        if lockFD >= 0 {
            close(lockFD)
            lockFD = -1
        }
    }

    private func startAll() {
        guard let environment = cliEnvironment else { return }
        isRunning = true
        do {
            try validateAllRuntimeParents()
            lockFD = try UnixSocket.acquireInstanceLock(runtimeDir: runtimeDir)
            try overlay.start()
            try hostBridge.start()
        } catch {
            startupError = error.localizedDescription
            NSLog("[cantrip-mac] startup failed: \(error.localizedDescription)")
            unwindPartialStartup()
            return
        }

        startupError = ""
        Task { [localRecognition, weak self] in
            await localRecognition.warmup { [weak self] state in
                DispatchQueue.main.async { [weak self] in self?.updateBundledModelState(state) }
            }
        }

        Task { [weak self] in
            guard let self else { return }
            guard self.isRunning else { return }
            guard let child = self.launchDaemon(environment: environment) else {
                self.unwindPartialStartup()
                return
            }

            // Confirm our own spawned child daemon actually owns cantrip.sock (PID match)
            // before enabling UI controls, global hotkey tap, and initial health probe.
            let ownedState = await self.waitForChildServing(proc: child, environment: environment)
            guard self.isRunning else {
                if child.isRunning {
                    child.terminate()
                }
                return
            }
            guard let ownedState, self.daemonProc === child, self.daemonRunning, child.isRunning else {
                if child.isRunning {
                    child.terminate()
                }
                if self.startupError.isEmpty {
                    self.startupError = ownedState != nil
                        ? "cantrip daemon exited unexpectedly during startup"
                        : "cantrip daemon did not take ownership of \(self.daemonSockPath) (another daemon may already be running)"
                }
                if self.daemonProc === child {
                    self.daemonProc = nil
                }
                self.daemonRunning = false
                self.unwindPartialStartup()
                return
            }

            // Use the verified child for startup without overwriting any live sync already received.
            self.state = ownedState
            self.hostBridge.configureStartupHotkey(ownedState.hotkey)
            self.startupSucceeded = true
            self.hostBridge.enableEventTap(daemonPID: child.processIdentifier)
            self.startStatePolling()
            self.probeHealth()
        }
    }

    func deferTerminationForClipboardRestore(_ reply: @escaping () -> Void) -> Bool {
        hostBridge.deferTerminationForClipboardRestore(reply)
    }

    /// Synchronous shutdown invoked directly from `applicationWillTerminate` so the Go child
    /// daemon is cleanly terminated and waited on (bounded) before the app exits.
    func stopAllSync() {
        isRunning = false
        pollTimer?.invalidate()
        pollTimer = nil

        if let proc = daemonProc {
            if proc.isRunning {
                proc.terminate()
                let termDeadline = Date().addingTimeInterval(2.0)
                while proc.isRunning && Date() < termDeadline {
                    usleep(25_000)
                }
                if proc.isRunning {
                    let pid = proc.processIdentifier
                    if kill(pid, SIGKILL) != 0 && errno != ESRCH {
                        NSLog("[cantrip-mac] SIGKILL failed for pid \(pid): errno \(errno)")
                    }
                    let killDeadline = Date().addingTimeInterval(0.5)
                    while proc.isRunning && Date() < killDeadline {
                        usleep(20_000)
                    }
                }
            }
            daemonProc = nil
        }
        daemonRunning = false
        state.phase = "stopped"
        unwindPartialStartup()
    }

    private func resolveCLIEnvironment() async -> [String: String] {
        if let cliEnvironment { return cliEnvironment }
        // Setup serializes CLI calls. Resolve before the first query so setup and serve look
        // up the same setup record, including a login shell's XDG_STATE_HOME.
        let shellEnvironment = await Task.detached(operation: loginShellEnvironment).value
        var env = processEnvironment
        // Import shell-supplied API keys, but not its CANTRIP_* settings.
        for (key, value) in shellEnvironment where env[key] == nil && !key.hasPrefix("CANTRIP_") {
            env[key] = value
        }
        env["XDG_RUNTIME_DIR"] = runtimeDir
        env["CANTRIP_SOCK"] = daemonSockPath
        env["CANTRIP_OVERLAY_SOCK"] = overlaySockPath
        env["CANTRIP_HOST_SOCK"] = hostSockPath
        env["CANTRIP_AUDIO_SOCK"] = audioSockPath
        env["CANTRIP_STATE_FILE"] = stateFilePath
        env["CANTRIP_CONFIG"] = configFilePath
        cliEnvironment = env
        return env
    }

    private func launchDaemon(environment: [String: String]) -> Process? {
        let bin = cliBinary
        guard FileManager.default.isExecutableFile(atPath: bin) else {
            startupError = "cantrip Go binary not found at \(bin)"
            NSLog("[cantrip-mac] \(startupError)")
            return nil
        }
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: bin)
        proc.arguments = ["serve"]
        proc.environment = environment
        overlay.setThemeCache(Task {
            let result = await CantripCLI.run(binary: bin, environment: environment, args: ["paths", "--json"], captureOutput: true)
            guard result.error == nil, let cache = try? JSONDecoder().decode(ThemeCache.self, from: result.output) else {
                throw ThemeLoadError("cannot resolve the local theme cache with `cantrip paths --json`; restart Cantrip with a matching CLI")
            }
            return cache
        })
        proc.terminationHandler = { [weak self] exitedProc in
            Task { @MainActor in
                guard let self, self.daemonProc === exitedProc else { return }
                self.daemonProc = nil
                self.daemonRunning = false
                if self.startupSucceeded { self.startupError = "Cantrip's daemon stopped." }
                self.startupSucceeded = false
                self.hasOwnedState = false
                self.state.phase = "stopped"
                self.hostBridge.disableEventTap()
            }
        }
        do {
            try proc.run()
            daemonProc = proc
            daemonRunning = true
            return proc
        } catch {
            startupError = "failed to launch cantrip daemon: \(error.localizedDescription)"
            NSLog("[cantrip-mac] \(startupError)")
            return nil
        }
    }

    /// Verifies that the daemon answering on `daemonSockPath` is our own spawned child PID.
    private func waitForChildServing(proc: Process, environment: [String: String]) async -> CantripState? {
        let expectedPID = Int(proc.processIdentifier)
        let bin = cliBinary
        let deadline = Date().addingTimeInterval(3.0)

        while Date() < deadline {
            guard proc.isRunning else { return nil }
            let ownedState: CantripState? = await withCheckedContinuation { cont in
                DispatchQueue.global(qos: .userInitiated).async {
                    let status = try? StatusJSON.read(cli: URL(fileURLWithPath: bin), environment: environment)
                    cont.resume(returning: status?.state)
                }
            }
            if let ownedState, ownedState.pid == expectedPID { return ownedState }
            try? await Task.sleep(nanoseconds: 75_000_000)
        }
        return nil
    }

    private func startStatePolling() {
        reloadState()
        pollTimer = Timer.scheduledTimer(withTimeInterval: 0.35, repeats: true) { [weak self] _ in
            Task { @MainActor in
                self?.reloadState()
            }
        }
    }

    func reloadState() {
        guard startupSucceeded, daemonRunning else {
            state.phase = "stopped"
            hostBridge.setDaemonBusy(false)
            return
        }
        guard let child = daemonProc, child.isRunning,
              let data = try? Data(contentsOf: URL(fileURLWithPath: stateFilePath)),
              let decoded = try? JSONDecoder().decode(CantripState.self, from: data),
              decoded.pid == Int(child.processIdentifier) else {
            hasOwnedState = false
            return
        }
        let previousFlavor = liveFlavorID
        hasOwnedState = true
        state = decoded
        if let liveFlavorID, liveFlavorID != previousFlavor {
            pickerCatalog.refresh(afterChange: true)
        }
        hostBridge.setDaemonBusy(decoded.phase != "idle" && decoded.phase != "stopped")
        if decoded.phase != "stopped", !decoded.last_error.hasPrefix("invalid config ("),
           !hostBridge.hasHotkeyBinding(decoded.hotkey) {
            Task { await hostBridge.reconcileHotkey(decoded.hotkey, daemonPID: child.processIdentifier) }
        }
    }

    func runCLI(_ args: [String], onSuccess: (() -> Void)? = nil) {
        guard startupSucceeded, let environment = cliEnvironment else { return }
        cliError = ""
        Task {
            let result = await CantripCLI.run(binary: cliBinary, environment: environment, args: args)
            reloadState()
            cliError = result.error ?? ""
            if result.error == nil { onSuccess?() }
        }
    }

    func openPanel(_ surface: ThemePickerSurface = .panel) {
        guard startupSucceeded else { return }
        openPicker(surface)
        reloadState()
        probeHealth()
    }

    func openPicker(_ surface: ThemePickerSurface) {
        themePicker.open(surface)
        pickerCatalog.open(surface)
    }

    func closePicker(_ surface: ThemePickerSurface) {
        themePicker.close(surface)
        pickerCatalog.close(surface)
    }

    func selectFlavor(_ id: String) { themePicker.select(id) }

    func preview(_ action: ThemePickerCommands.PreviewAction) { themePicker.preview(action) }

    private static let pickerUnavailable = CantripCLI.Result(output: Data(), error: "Cantrip CLI is not ready. Open Setup and try again.", diagnostic: "")

    private func runPickerCLI(_ args: [String]) async -> CantripCLI.Result {
        guard let environment = cliEnvironment else { return Self.pickerUnavailable }
        return await CantripCLI.run(binary: cliBinary, environment: environment, args: args, captureOutput: true)
    }

    func cycleASRMode() {
        let order = ["auto", "local", "remote"]
        let idx = order.firstIndex(of: state.asr_mode) ?? 0
        let next = order[(idx + 1) % order.count]
        runCLI(["config", "set", "asr.mode", next], onSuccess: {
            self.probeHealth()
        })
    }

    func toggleGlowTarget() {
        let next = state.glow_target == "window" ? "monitor" : "window"
        runCLI(["config", "set", "glow_target", next])
    }

    func toggleSounds() {
        runCLI(["config", "set", "sounds", state.sounds ? "false" : "true"])
    }

    func togglePostProcess() {
        runCLI(["config", "set", "postprocess.enabled", state.postprocess_enabled ? "false" : "true"])
    }

    func copyLastTranscript() {
        guard !state.last_text.isEmpty else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(state.last_text, forType: .string)
        copiedFeedback = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) {
            self.copiedFeedback = false
        }
    }

    func openConfigFile() {
        NSWorkspace.shared.open(URL(fileURLWithPath: configFilePath))
    }

    func updateBundledModelState(_ state: LocalRecognitionState) {
        bundledModelState = state
    }

    func applyASRHealth(_ health: [String: ASRHealthEntry]?) {
        lastLocalHealth = health?["local"]
        lastRemoteHealth = health?["remote"]
        healthProbeStatus = nil
    }

    func probeHealth() {
        guard startupSucceeded, let environment = cliEnvironment else { return }
        healthProbeSeq &+= 1
        let mySeq = healthProbeSeq
        healthProbeStatus = "checking..."

        let bin = cliBinary

        DispatchQueue.global(qos: .utility).async {
            do {
                let status = try StatusJSON.read(cli: URL(fileURLWithPath: bin), environment: environment, includeHealth: true)
                Task { @MainActor in
                    guard self.healthProbeSeq == mySeq else { return }
                    self.applyASRHealth(status.health)
                }
            } catch {
                let launchFailed = (error as? StatusJSON.ReadError) == .launch
                Task { @MainActor in
                    guard self.healthProbeSeq == mySeq else { return }
                    self.lastLocalHealth = nil
                    self.lastRemoteHealth = nil
                    self.healthProbeStatus = launchFailed ? "cli unavailable" : "offline"
                }
            }
        }
    }
}
