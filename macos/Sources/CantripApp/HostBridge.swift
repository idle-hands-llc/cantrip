import AppKit
import ApplicationServices
import AVFoundation
import Carbon
import Foundation

/// Bounded serial PCM writer so the real-time CoreAudio tap callback never blocks on socket I/O.
/// Remains gated until `enable()` is called after the `{"ok":true}\n` ready ack is written,
/// guaranteeing PCM bytes can never precede the handshake line.
private final class BoundedPCMWriter {
    private let fd: Int32
    private let queue = DispatchQueue(label: "sh.cantrip.pcm-writer", qos: .userInteractive)
    private let sem = DispatchSemaphore(value: 16) // cap queued buffers (~0.5s)
    private let lock = NSLock()
    private var enabled = false
    private var cancelled = false

    init(fd: Int32) {
        self.fd = fd
    }

    var isCancelled: Bool {
        lock.lock()
        let c = cancelled
        lock.unlock()
        return c
    }

    func enable() {
        lock.lock()
        enabled = true
        lock.unlock()
    }

    func cancel() {
        lock.lock()
        cancelled = true
        enabled = false
        lock.unlock()
    }

    /// Synchronously writes the ready ack line on the writer queue before enabling PCM.
    func writeHandshakeSync(_ data: Data) -> Bool {
        var ok = false
        queue.sync {
            if !self.isCancelled {
                ok = UnixSocket.writeAll(fd: self.fd, data: data)
                if !ok {
                    self.cancel()
                }
            }
        }
        return ok
    }

    /// Non-blocking enqueue from the CoreAudio tap thread. Drops the frame if pre-ack or stalled
    /// rather than blocking real-time audio.
    func enqueue(_ data: Data) {
        lock.lock()
        let active = enabled && !cancelled
        lock.unlock()
        guard active else { return }

        guard sem.wait(timeout: .now()) == .success else { return }
        queue.async { [weak self] in
            guard let self else { return }
            defer { self.sem.signal() }
            if self.isCancelled { return }
            if !UnixSocket.writeAll(fd: self.fd, data: data) {
                self.cancel()
            }
        }
    }

    func drain() {
        queue.sync {}
    }
}

/// Bridges macOS native OS capabilities to the pure-Go cantrip daemon:
///  1. `cantrip-host.sock`  — recognition, glow geometry, Stop destination, guarded paste and hotkey rebinding
///  2. `cantrip-audio.sock` — low-latency AVAudioEngine mono s16le PCM capture stream with ordered ready handshake
///  3. Global `CGEventTap` — intercepts configured hotkey (default CTRL + SPACE) and triggers toggle
final class HostBridge {
    private let hostSockPath: String
    private let audioSockPath: String
    private let daemonSockPath: String
    private let recognitionEngine: any LocalRecognitionEngine

    private let stateLock = NSLock()
    private var running = false
    private let loopGroup = DispatchGroup()

    private var eventTap: CFMachPort?
    private var runLoopSource: CFRunLoopSource?
    private var axRetryTimer: Timer?

    private let hotkeyLock = NSLock()
    private var hotkeyKeyCode: CGKeyCode = 49 // Space
    private var hotkeyModifiers: CGEventFlags = [.maskControl]

    /// Escape cancels only while a dictation is under way; otherwise it reaches the focused app.
    private let activeLock = NSLock()
    private var captureStreams = 0
    private var daemonBusy = false

    // Main thread only; set after DaemonManager verifies its bundled child owns the daemon socket.
    private var deliveryDaemonPID: pid_t?
    private let paste = HostPaste(board: { NSPasteboard.general }, focusedWindow: { HostBridge.focusedPasteWindow() })

    init(hostSockPath: String, audioSockPath: String, daemonSockPath: String, initialHotkey: String,
         recognitionEngine: any LocalRecognitionEngine) {
        self.hostSockPath = hostSockPath
        self.audioSockPath = audioSockPath
        self.daemonSockPath = daemonSockPath
        self.recognitionEngine = recognitionEngine
        _ = try? updateHotkey(initialHotkey)
    }

    func start() throws {
        let hFD = try UnixSocket.bindListener(path: hostSockPath)
        let aFD: Int32
        do {
            aFD = try UnixSocket.bindListener(path: audioSockPath)
        } catch {
            close(hFD)
            unlink(hostSockPath)
            throw error
        }

        stateLock.lock()
        running = true
        stateLock.unlock()

        loopGroup.enter()
        DispatchQueue.global(qos: .userInteractive).async { [weak self] in
            defer { self?.loopGroup.leave() }
            self?.acceptLoop(listenFD: hFD, sockPath: self?.hostSockPath ?? "") { clientFD in
                self?.handleHostClient(fd: clientFD)
            }
        }

        loopGroup.enter()
        DispatchQueue.global(qos: .userInteractive).async { [weak self] in
            defer { self?.loopGroup.leave() }
            self?.acceptLoop(listenFD: aFD, sockPath: self?.audioSockPath ?? "") { clientFD in
                self?.streamAudio(to: clientFD)
            }
        }
    }

    /// Installs the global hotkey tap once our own Go daemon child is verified serving.
    /// Runs synchronously when already on the main thread so startup/teardown stay ordered.
    func enableEventTap(daemonPID: pid_t) {
        let setupTap = {
            self.deliveryDaemonPID = daemonPID
            self.installEventTap(prompt: true)
        }
        if Thread.isMainThread {
            setupTap()
        } else {
            DispatchQueue.main.sync(execute: setupTap)
        }
    }

    /// Tears down the global hotkey tap if the child daemon exits or startup fails.
    func disableEventTap() {
        let teardownTap = {
            self.deliveryDaemonPID = nil
            self.paste.invalidateDestination()
            self.axRetryTimer?.invalidate()
            self.axRetryTimer = nil
            if let tap = self.eventTap {
                CGEvent.tapEnable(tap: tap, enable: false)
            }
            if let src = self.runLoopSource {
                CFRunLoopRemoveSource(CFRunLoopGetMain(), src, .commonModes)
            }
            self.eventTap = nil
            self.runLoopSource = nil
        }
        if Thread.isMainThread {
            teardownTap()
        } else {
            DispatchQueue.main.sync(execute: teardownTap)
        }
    }

    func deferTerminationForClipboardRestore(_ reply: @escaping () -> Void) -> Bool {
        paste.deferTerminationForClipboardRestore(reply)
    }

    func stop() {
        stateLock.lock()
        let wasRunning = running
        running = false
        stateLock.unlock()

        if wasRunning {
            _ = loopGroup.wait(timeout: .now() + 0.5)
        }
        disableEventTap()
    }

    private func isRunning() -> Bool {
        stateLock.lock()
        let r = running
        stateLock.unlock()
        return r
    }

    /// Called on the main thread with the daemon phase as last read from its state file.
    /// An open audio stream covers the moment right after recording starts.
    func setDaemonBusy(_ busy: Bool) {
        activeLock.lock()
        daemonBusy = busy
        let idle = !busy && captureStreams == 0
        activeLock.unlock()
        if idle { paste.invalidateDestination() }
    }

    private func addCaptureStream(_ delta: Int) {
        activeLock.lock()
        captureStreams += delta
        activeLock.unlock()
    }

    private func dictationActive() -> Bool {
        activeLock.lock()
        defer { activeLock.unlock() }
        return daemonBusy || captureStreams > 0
    }

    func updateHotkey(_ spec: String) throws {
        let parsed = try Self.parseHotkey(spec)
        hotkeyLock.lock()
        hotkeyKeyCode = parsed.keyCode
        hotkeyModifiers = parsed.modifiers
        hotkeyLock.unlock()
    }

    // MARK: - Global Hotkey (CGEventTap)

    static func requestAccessibility() -> Bool {
        if AXIsProcessTrusted() { return true }
        let opts = [kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String: true] as CFDictionary
        return AXIsProcessTrustedWithOptions(opts)
    }

    private func installEventTap(prompt: Bool) {
        if eventTap != nil { return }

        guard prompt ? Self.requestAccessibility() : AXIsProcessTrusted() else {
            scheduleAccessibilityRetry()
            return
        }

        let mask = CGEventMask(1 << CGEventType.keyDown.rawValue)
        let refcon = UnsafeMutableRawPointer(Unmanaged.passUnretained(self).toOpaque())

        guard let tap = CGEvent.tapCreate(
            tap: .cgSessionEventTap,
            place: .headInsertEventTap,
            options: .defaultTap,
            eventsOfInterest: mask,
            callback: { _, type, event, userInfo in
                guard let userInfo else { return Unmanaged.passUnretained(event) }
                let bridge = Unmanaged<HostBridge>.fromOpaque(userInfo).takeUnretainedValue()
                if type == .tapDisabledByTimeout || type == .tapDisabledByUserInput {
                    if let t = bridge.eventTap {
                        CGEvent.tapEnable(tap: t, enable: true)
                    }
                    return Unmanaged.passUnretained(event)
                }
                if event.getIntegerValueField(.eventSourceUserData) == HostPaste.injectedEventTag {
                    return Unmanaged.passUnretained(event)
                }
                let keyCode = CGKeyCode(event.getIntegerValueField(.keyboardEventKeycode))
                if type == .keyDown && HostBridge.isPlainEscape(keyCode, event.flags) && bridge.dictationActive() {
                    if event.getIntegerValueField(.keyboardEventAutorepeat) == 0 {
                        DispatchQueue.global(qos: .userInteractive).async {
                            bridge.sendDaemonCommand("cancel")
                        }
                    }
                    return nil
                }
                if type == .keyDown && bridge.matchesHotkey(event) {
                    if event.getIntegerValueField(.keyboardEventAutorepeat) == 0 {
                        DispatchQueue.global(qos: .userInteractive).async {
                            bridge.sendDaemonCommand("toggle")
                        }
                    }
                    return nil
                }
                return Unmanaged.passUnretained(event)
            },
            userInfo: refcon
        ) else {
            NSLog("[cantrip-mac] CGEventTap creation failed — retrying once Accessibility permission is active")
            scheduleAccessibilityRetry()
            return
        }

        axRetryTimer?.invalidate()
        axRetryTimer = nil
        eventTap = tap
        let source = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, tap, 0)
        runLoopSource = source
        CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)
        CGEvent.tapEnable(tap: tap, enable: true)
    }

    private func scheduleAccessibilityRetry() {
        guard axRetryTimer == nil else { return }
        axRetryTimer = Timer.scheduledTimer(withTimeInterval: 2.0, repeats: true) { [weak self] _ in
            guard let self else { return }
            if !self.isRunning() {
                self.axRetryTimer?.invalidate()
                self.axRetryTimer = nil
                return
            }
            if AXIsProcessTrusted() {
                self.installEventTap(prompt: false)
            }
        }
    }

    private static let escapeKeyCode: CGKeyCode = 53
    private static let hotkeyModifierMask: CGEventFlags = [.maskControl, .maskAlternate, .maskShift, .maskCommand]

    private static func isPlainEscape(_ keyCode: CGKeyCode, _ flags: CGEventFlags) -> Bool {
        keyCode == escapeKeyCode && flags.intersection(hotkeyModifierMask).isEmpty
    }

    private func matchesHotkey(_ event: CGEvent) -> Bool {
        let code = CGKeyCode(event.getIntegerValueField(.keyboardEventKeycode))
        let flags = event.flags.intersection(Self.hotkeyModifierMask)

        hotkeyLock.lock()
        let wantCode = hotkeyKeyCode
        let wantMods = hotkeyModifiers
        hotkeyLock.unlock()

        return code == wantCode && flags == wantMods
    }

    enum HotkeyParseError: Error, LocalizedError {
        case empty
        case unknownToken(String)
        case missingKey
        case reservedEscape

        var errorDescription: String? {
            switch self {
            case .empty: return "hotkey specification is empty"
            case .unknownToken(let t): return "unknown hotkey token: \(t)"
            case .missingKey: return "hotkey specification has no primary key"
            case .reservedEscape: return "Escape alone cancels dictation. Add a modifier or choose another key."
            }
        }
    }

    private static let keyCodeTable: [String: CGKeyCode] = [
        "SPACE": 49, "RETURN": 36, "ENTER": 36, "TAB": 48, "ESCAPE": escapeKeyCode, "ESC": escapeKeyCode,
        "A": 0, "S": 1, "D": 2, "F": 3, "H": 4, "G": 5, "Z": 6, "X": 7, "C": 8, "V": 9,
        "B": 11, "Q": 12, "W": 13, "E": 14, "R": 15, "Y": 16, "T": 17, "1": 18, "2": 19,
        "3": 20, "4": 21, "6": 22, "5": 23, "9": 25, "7": 26, "8": 28, "0": 29, "O": 31,
        "U": 32, "I": 34, "P": 35, "L": 37, "J": 38, "K": 40, "N": 45, "M": 46,
        "F1": 122, "F2": 120, "F3": 99, "F4": 118, "F5": 96, "F6": 97, "F7": 98,
        "F8": 100, "F9": 101, "F10": 109, "F11": 103, "F12": 111,
    ]

    static func validateSetupHotkey(_ spec: String) throws {
        let parsed = try parseHotkey(spec)
        guard !isPlainEscape(parsed.keyCode, parsed.modifiers) else { throw HotkeyParseError.reservedEscape }
    }

    private static func parseHotkey(_ spec: String) throws -> (keyCode: CGKeyCode, modifiers: CGEventFlags) {
        let trimmed = spec.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { throw HotkeyParseError.empty }

        var mods: CGEventFlags = []
        var key: CGKeyCode?

        let parts = trimmed.uppercased().split(separator: "+").map { $0.trimmingCharacters(in: .whitespaces) }
        for part in parts {
            switch part {
            case "CTRL", "CONTROL": mods.insert(.maskControl)
            case "ALT", "OPT", "OPTION": mods.insert(.maskAlternate)
            case "SHIFT": mods.insert(.maskShift)
            case "SUPER", "CMD", "COMMAND", "META": mods.insert(.maskCommand)
            default:
                guard let code = keyCodeTable[part], key == nil else {
                    throw HotkeyParseError.unknownToken(part)
                }
                key = code
            }
        }
        guard let finalKey = key else {
            throw HotkeyParseError.missingKey
        }
        return (finalKey, mods)
    }

    private func sendDaemonCommand(_ command: String) {
        guard var addr = try? UnixSocket.makeAddress(daemonSockPath) else { return }
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { return }
        defer { close(fd) }
        UnixSocket.disableSigPipe(fd: fd)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard rc == 0 else { return }
        _ = UnixSocket.writeAll(fd: fd, data: Data("{\"command\":\"\(command)\"}\n".utf8))
    }

    private func acceptLoop(listenFD: Int32, sockPath: String, onClient: @escaping (Int32) -> Void) {
        UnixSocket.acceptLoop(listenFD: listenFD, path: sockPath, isRunning: isRunning) { client in
            DispatchQueue.global(qos: .userInteractive).async {
                onClient(client)
            }
        }
    }

    // MARK: - Host Control Socket (`cantrip-host.sock`)

    private func writeJSONLine(fd: Int32, object: [String: Any]) {
        guard var data = try? JSONSerialization.data(withJSONObject: object) else { return }
        data.append(0x0A)
        _ = UnixSocket.writeAll(fd: fd, data: data)
    }

    private func handleHostClient(fd: Int32) {
        var transferred = false
        defer { if !transferred { close(fd) } }
        guard let line = UnixSocket.readLine(fd: fd, maxBytes: 256 * 1024, timeoutSeconds: 2.0),
              let req = try? JSONSerialization.jsonObject(with: line) as? [String: String],
              let action = req["action"] else {
            writeJSONLine(fd: fd, object: ["ok": false, "error": "malformed host request"])
            return
        }

        switch action {
        case "asr_health", "asr_transcribe":
            transferred = true
            HostRecognition.serve(fd: fd, request: req, engine: recognitionEngine)
        case "target":
            let mode = req["mode"] ?? "window"
            let resp = resolveTarget(mode: mode)
            writeJSONLine(fd: fd, object: resp)
        case "hotkey":
            let hk = req["hotkey"] ?? ""
            do {
                try updateHotkey(hk)
                writeJSONLine(fd: fd, object: ["ok": true])
            } catch {
                writeJSONLine(fd: fd, object: ["ok": false, "error": error.localizedDescription])
            }
        case "capture_destination":
            let pid = UnixSocket.peerPID(fd: fd)
            let captured: Result<String, HostPasteError> = DispatchQueue.main.sync {
                guard let pid, pid == deliveryDaemonPID else { return .failure(.unknownDestination) }
                activeLock.lock()
                let capturing = captureStreams > 0
                activeLock.unlock()
                guard capturing else { return .failure(.unknownDestination) }
                return paste.captureDestination()
            }
            switch captured {
            case .success(let token): writeJSONLine(fd: fd, object: ["ok": true, "destination": token])
            case .failure(let error): writeJSONLine(fd: fd, object: ["ok": false, "error": error.rawValue])
            }
        case "paste_guarded":
            let pid = UnixSocket.peerPID(fd: fd)
            guard let pid, DispatchQueue.main.sync(execute: { pid == deliveryDaemonPID }),
                  let token = req["destination"], let text = req["text"],
                  let milliseconds = req["dispatch_deadline_ms"].flatMap({ Int64($0) }) else {
                writeJSONLine(fd: fd, object: ["ok": false, "error": HostPasteError.unknownDestination.rawValue])
                return
            }
            let deadline = Date(timeIntervalSince1970: Double(milliseconds) / 1000)
            paste.deliver(token: token, text: text, deadline: deadline, dispatched: { error, restorePending in
                var ack: [String: Any] = ["ok": error == nil, "restore_pending": restorePending]
                if let error { ack["error"] = error.rawValue }
                writeJSONLine(fd: fd, object: ack)
            }, restored: { result in
                switch result {
                case .success(let didRestore): writeJSONLine(fd: fd, object: ["ok": true, "skipped": !didRestore])
                case .failure(let error): writeJSONLine(fd: fd, object: ["ok": false, "error": error.rawValue])
                }
            })
        default:
            writeJSONLine(fd: fd, object: ["ok": false, "error": "unknown host action"])
        }
    }

    private static func focusedPasteWindow() -> Result<PasteWindow, HostPasteError> {
        guard AXIsProcessTrusted() else { return .failure(.accessibilityDenied) }
        guard let pid = NSWorkspace.shared.frontmostApplication?.processIdentifier, pid > 0,
              let window = focusedAXWindow(pid: pid),
              NSWorkspace.shared.frontmostApplication?.processIdentifier == pid else {
            return .failure(.unknownDestination)
        }
        return .success(PasteWindow(pid: pid, window: window))
    }

    private static func focusedAXWindow(pid: pid_t) -> AXUIElement? {
        let app = AXUIElementCreateApplication(pid)
        _ = AXUIElementSetMessagingTimeout(app, 0.1)
        var focused: CFTypeRef?
        guard AXUIElementCopyAttributeValue(app, kAXFocusedWindowAttribute as CFString, &focused) == .success,
              let focused, CFGetTypeID(focused) == AXUIElementGetTypeID() else { return nil }
        return (focused as! AXUIElement)
    }

    private func resolveTarget(mode: String) -> [String: Any] {
        var result: [String: Any] = ["monitor": "main", "radius": 12.0]
        guard mode == "window" else { return result }

        let snapshot: (pid: pid_t?, screens: [(name: String, frame: CGRect)], primaryHeight: CGFloat) = DispatchQueue.main.sync {
            let pid = NSWorkspace.shared.frontmostApplication?.processIdentifier
            let screens = NSScreen.screens.map { ($0.localizedName, $0.frame) }
            let primaryH = NSScreen.screens.first?.frame.height ?? 900
            return (pid, screens, primaryH)
        }
        guard let pid = snapshot.pid, let axWin = Self.focusedAXWindow(pid: pid) else { return result }

        var posRef: CFTypeRef?
        var sizeRef: CFTypeRef?
        guard AXUIElementCopyAttributeValue(axWin, kAXPositionAttribute as CFString, &posRef) == .success,
              AXUIElementCopyAttributeValue(axWin, kAXSizeAttribute as CFString, &sizeRef) == .success,
              let posVal = posRef, let sizeVal = sizeRef else {
            return result
        }

        var origin = CGPoint.zero
        var size = CGSize.zero
        AXValueGetValue(posVal as! AXValue, .cgPoint, &origin)
        AXValueGetValue(sizeVal as! AXValue, .cgSize, &size)
        guard size.width > 16, size.height > 16 else { return result }

        let winCenterYAppKit = snapshot.primaryHeight - (origin.y + size.height * 0.5)
        let winCenter = CGPoint(x: origin.x + size.width * 0.5, y: winCenterYAppKit)

        let screen = snapshot.screens.first(where: { $0.frame.contains(winCenter) }) ?? snapshot.screens.first
        if let screen {
            let screenTopQuartz = snapshot.primaryHeight - (screen.frame.origin.y + screen.frame.height)
            let rawX1 = origin.x - screen.frame.origin.x
            let rawY1 = origin.y - screenTopQuartz
            let rawX2 = rawX1 + size.width
            let rawY2 = rawY1 + size.height

            let x1 = max(0, min(screen.frame.width, rawX1))
            let y1 = max(0, min(screen.frame.height, rawY1))
            let x2 = max(0, min(screen.frame.width, rawX2))
            let y2 = max(0, min(screen.frame.height, rawY2))
            let rw = x2 - x1
            let rh = y2 - y1
            if rw > 16 && rh > 16 {
                result["monitor"] = screen.name
                result["rect"] = [Double(x1), Double(y1), Double(rw), Double(rh)]
            }
        }
        return result
    }

    // MARK: - CoreAudio Capture Socket (`cantrip-audio.sock`)

    private func streamAudio(to clientFD: Int32) {
        defer { close(clientFD) }
        addCaptureStream(1)
        defer { addCaptureStream(-1) }

        guard let line = UnixSocket.readLine(fd: clientFD, maxBytes: 4096, timeoutSeconds: 2.0),
              let obj = try? JSONSerialization.jsonObject(with: line) as? [String: Any],
              let sr = obj["sample_rate"] as? Int,
              sr >= 8000 && sr <= 48000 else {
            writeJSONLine(fd: clientFD, object: ["ok": false, "error": "invalid audio capture header"])
            return
        }
        let sampleRate = Double(sr)
        if let pid = UnixSocket.peerPID(fd: clientFD) {
            DispatchQueue.main.sync {
                if pid == deliveryDaemonPID { paste.invalidateDestination() }
            }
        }

        let engine = AVAudioEngine()
        let input = engine.inputNode
        let hwFmt = input.outputFormat(forBus: 0)
        guard hwFmt.sampleRate > 0,
              let outFmt = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: sampleRate, channels: 1, interleaved: true),
              let converter = AVAudioConverter(from: hwFmt, to: outFmt) else {
            writeJSONLine(fd: clientFD, object: ["ok": false, "error": "failed to configure audio format converter"])
            return
        }
        // Record the first input channel. Left to choose, the converter turns a multichannel
        // interface (such as a 4-input USB box with the mic on input 1) into silence.
        converter.channelMap = [0]

        let writer = BoundedPCMWriter(fd: clientFD)
        defer {
            writer.cancel()
            _ = shutdown(clientFD, SHUT_RDWR)
            engine.stop()
            input.removeTap(onBus: 0)
            writer.drain()
        }

        // Install tap while writer is still disabled so NO PCM frames can precede the ready ack.
        input.installTap(onBus: 0, bufferSize: 1024, format: hwFmt) { buffer, _ in
            if writer.isCancelled { return }
            let ratio = sampleRate / hwFmt.sampleRate
            let outFrames = AVAudioFrameCount(max(1, Int(Double(buffer.frameLength) * ratio) + 16))
            guard let converted = AVAudioPCMBuffer(pcmFormat: outFmt, frameCapacity: outFrames) else { return }

            var consumed = false
            var convErr: NSError?
            let status = converter.convert(to: converted, error: &convErr) { _, outStatus in
                if consumed {
                    outStatus.pointee = .noDataNow
                    return nil
                }
                consumed = true
                outStatus.pointee = .haveData
                return buffer
            }
            guard status != .error, converted.frameLength > 0, let ch = converted.int16ChannelData else { return }
            let byteCount = Int(converted.frameLength) * MemoryLayout<Int16>.size
            writer.enqueue(Data(bytes: ch[0], count: byteCount))
        }

        do {
            try engine.start()
        } catch {
            writeJSONLine(fd: clientFD, object: ["ok": false, "error": "microphone start failed: \(error.localizedDescription)"])
            return
        }

        // Write {"ok":true}\n FIRST on the writer queue; only then enable PCM streaming.
        guard writer.writeHandshakeSync(Data("{\"ok\":true}\n".utf8)) else {
            return
        }
        writer.enable()

        var pfd = pollfd(fd: clientFD, events: Int16(POLLHUP | POLLERR), revents: 0)
        while isRunning() && !writer.isCancelled {
            let r = poll(&pfd, 1, 50)
            if r > 0 && (pfd.revents & Int16(POLLHUP | POLLERR | POLLNVAL)) != 0 {
                writer.cancel()
                break
            }
        }
    }
}
