import Darwin
import Foundation
import XCTest
@testable import CantripApp

private struct FixtureRecognitionEngine: LocalRecognitionEngine {
    var state: LocalRecognitionState = .ready
    var transcribe: @Sendable (Data) async throws -> String

    func readiness() async -> LocalRecognitionState { state }
    func transcribeWAV(_ wavData: Data) async throws -> String { try await transcribe(wavData) }
}

final class HostRecognitionTests: XCTestCase {
    private struct FixtureError: Error {}

    private actor FixtureModelAttempts {
        private var first = true

        func failFirstLoad() throws {
            guard first else { return }
            first = false
            throw FixtureError()
        }
    }

    private let model = "parakeet-tdt-0.6b-v3"
    private let wav = Data([0x52, 0x49, 0x46, 0x46, 0x00, 0x0A, 0xFF])

    private func withHost(engine: FixtureRecognitionEngine, run: (String) throws -> Void) throws {
        let root = "/tmp/cantrip-asr-\(UUID().uuidString.prefix(12))"
        try UnixSocket.validateRuntimeDir(root)
        defer { try? FileManager.default.removeItem(atPath: root) }
        let path = root + "/host.sock"
        let host = HostBridge(hostSockPath: path, audioSockPath: root + "/audio.sock",
                              daemonSockPath: root + "/daemon.sock", recognitionEngine: engine)
        try host.start()
        defer { host.stop() }
        try run(path)
    }

    private func connectHost(_ path: String) throws -> Int32 {
        var addr = try UnixSocket.makeAddress(path)
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw FixtureError() }
        UnixSocket.disableSigPipe(fd: fd)
        let rc = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard rc == 0 else { close(fd); throw FixtureError() }
        return fd
    }

    @MainActor
    func testHotkeySymbolsMatchMacMenusAndParseBack() throws {
        for (spec, symbols) in [("COMMAND + SHIFT + SPACE", "⇧⌘Space"), ("ctrl+alt+f9", "⌃⌥F9"), ("CTRL + OPTION + D", "⌃⌥D"), ("CMD + RETURN", "⌘↩"), ("CTRL + ESC", "⌃⎋"), ("CMD + TAB", "⌘⇥")] {
            XCTAssertEqual(HostBridge.hotkeySymbols(spec), symbols)
            XCTAssertTrue(HostBridge.sameHotkey(symbols, spec), symbols)
        }
        for (code, spec) in [(49, "CMD + SHIFT + SPACE"), (2, "CTRL + D"), (53, "CTRL + ESC"), (36, "CMD + RETURN"), (101, "F9")] as [(CGKeyCode, String)] {
            let flags: CGEventFlags = spec.hasPrefix("CTRL") ? .maskControl : spec == "F9" ? [] : spec.contains("SHIFT") ? [.maskCommand, .maskShift] : .maskCommand
            XCTAssertTrue(HostBridge.sameHotkey(try HostBridge.hotkeySpec(keyCode: code, modifiers: flags), spec), spec)
        }
        XCTAssertTrue(HostBridge.sameHotkey("⇧ ⌘ Space", "COMMAND + SHIFT + SPACE"))
        for typo in ["CTRL + NOPE", "CTRL + + D"] { XCTAssertEqual(HostBridge.hotkeySymbols(typo), typo) }
    }

    @MainActor
    func testHotkeyReconciliationRepairsRapidEditorRestoreWithoutUndoingCLISaves() async throws {
        let root = "/tmp/cantrip-hotkey-\(UUID().uuidString.prefix(12))"
        try UnixSocket.validateRuntimeDir(root)
        defer { try? FileManager.default.removeItem(atPath: root) }
        let hostPath = root + "/host.sock"
        let daemonPath = root + "/daemon.sock"
        let listener = try UnixSocket.bindListener(path: daemonPath)
        defer { close(listener) }
        let host = HostBridge(hostSockPath: hostPath, audioSockPath: root + "/audio.sock",
                              daemonSockPath: daemonPath, recognitionEngine: ParakeetEngine(), accessibilityTrusted: { false })
        try host.start()
        defer { host.stop() }
        let pid = getpid()
        let a = "CTRL + SPACE", b = "OPTION + SPACE"
        host.configureStartupHotkey(a)
        host.enableEventTap(daemonPID: pid)

        func saveViaHostSocket(_ hotkey: String) throws {
            let client = try connectHost(hostPath)
            defer { close(client) }
            XCTAssertTrue(UnixSocket.writeAll(fd: client, data: Data("{\"action\":\"hotkey\",\"hotkey\":\"\(hotkey)\"}\n".utf8)))
            let line = try XCTUnwrap(UnixSocket.readLine(fd: client))
            let ack = try JSONSerialization.jsonObject(with: line) as? [String: Bool]
            XCTAssertEqual(ack?["ok"], true)
        }

        func poll(state: String, reloaded: String, duringReload: @escaping () throws -> Void = {}) async throws {
            let daemon = Task.detached {
                var event = pollfd(fd: listener, events: Int16(POLLIN), revents: 0)
                guard Darwin.poll(&event, 1, 2_000) == 1 else { throw FixtureError() }
                let client = accept(listener, nil, nil)
                guard client >= 0 else { throw FixtureError() }
                defer { close(client) }
                UnixSocket.disableSigPipe(fd: client)
                let line = try XCTUnwrap(UnixSocket.readLine(fd: client))
                let request = try JSONSerialization.jsonObject(with: line) as? [String: String]
                XCTAssertEqual(request?["command"], "reload")
                try duringReload()
                let response = "{\"ok\":true,\"state\":{\"pid\":\(pid),\"phase\":\"idle\",\"hotkey\":\"\(reloaded)\"}}\n"
                XCTAssertTrue(UnixSocket.writeAll(fd: client, data: Data(response.utf8)))
            }
            await host.reconcileHotkey(state, daemonPID: pid)
            try await daemon.value
        }

        try saveViaHostSocket(b)
        try await poll(state: a, reloaded: b) // CLI synced B; the polled state still says A.
        XCTAssertTrue(host.hasHotkeyBinding(b))

        try await poll(state: a, reloaded: a) // Editor restored A before the watcher saw B.
        XCTAssertTrue(host.hasHotkeyBinding(a))
        XCTAssertFalse(host.hasEnabledHotkey(a, daemonPID: pid), "a repaired binding is not proof of an enabled tap")

        try saveViaHostSocket(b)
        let c = "SHIFT + SPACE"
        try await poll(state: a, reloaded: a) { try saveViaHostSocket(c) }
        XCTAssertTrue(host.hasHotkeyBinding(c), "an in-flight reload must yield to a newer CLI sync")

        let otherPID = pid + 1
        host.enableEventTap(daemonPID: otherPID)
        await host.reconcileHotkey(a, daemonPID: otherPID)
        var event = pollfd(fd: listener, events: Int16(POLLIN), revents: 0)
        guard Darwin.poll(&event, 1, 2_000) == 1 else { return XCTFail("expected a socket peer check") }
        let client = accept(listener, nil, nil)
        guard client >= 0 else { return XCTFail("could not accept the peer check") }
        defer { close(client) }
        XCTAssertNil(UnixSocket.readLine(fd: client), "the wrong socket peer must not receive a reload command")
        XCTAssertTrue(host.hasHotkeyBinding(c))
    }

    private func control(_ action: String, model: String, size: Int? = nil, timeout: TimeInterval = 3) throws -> Data {
        var request = ["action": action, "model": model,
                       "deadline_ms": String(Int64((Date().timeIntervalSince1970 + timeout) * 1000))]
        if let size { request["wav_bytes"] = String(size) }
        var line = try JSONSerialization.data(withJSONObject: request)
        line.append(0x0A)
        return line
    }

    private func reply(_ fd: Int32) throws -> [String: String] {
        let line = try XCTUnwrap(UnixSocket.readLine(fd: fd, maxBytes: 1 << 20, timeoutSeconds: 3))
        return try XCTUnwrap(JSONSerialization.jsonObject(with: line) as? [String: String])
    }

    private func assertEOF(_ fd: Int32) {
        var pfd = pollfd(fd: fd, events: Int16(POLLIN), revents: 0)
        guard poll(&pfd, 1, 2000) == 1 else { return XCTFail("host did not close promptly") }
        var byte: UInt8 = 0
        XCTAssertEqual(read(fd, &byte, 1), 0, "expected EOF without a recognition result")
    }

    func testFragmentedWAVAndLargeResultOnHostSocket() throws {
        let audio = wav
        let text = String(repeating: "界", count: 4096)
        try withHost(engine: FixtureRecognitionEngine { data in
            XCTAssertEqual(data, audio)
            return text
        }) { path in
            let fd = try connectHost(path)
            defer { close(fd) }
            let line = try control("asr_transcribe", model: model, size: wav.count)
            XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: line.prefix(7)))
            var next = Data(line.dropFirst(7))
            next.append(wav.prefix(4))
            XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: next))
            XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: wav.suffix(3)))
            XCTAssertEqual(try reply(fd)["text"], text)
        }
    }

    func testHealthReportsModelStateAndValidatesModel() throws {
        let cases: [(LocalRecognitionState, String)] = [(.ready, "ready"), (.loading, "loading"), (.modelError, "model_error")]
        for (state, name) in cases {
            try withHost(engine: FixtureRecognitionEngine(state: state) { _ in
                XCTFail("health started inference")
                return ""
            }) { path in
                for (requested, expected) in [(model, name), ("not-parakeet", "unsupported_model")] {
                    let fd = try connectHost(path)
                    defer { close(fd) }
                    XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: try control("asr_health", model: requested)))
                    XCTAssertEqual(try reply(fd)["state"], expected)
                }
            }
        }
    }

    func testInvalidAudioLengthShortInputAndUnsupportedModelDoNotStartInference() throws {
        try withHost(engine: FixtureRecognitionEngine { _ in
            XCTFail("invalid WAV started inference")
            return ""
        }) { path in
            let oversize = try connectHost(path)
            defer { close(oversize) }
            XCTAssertTrue(UnixSocket.writeAll(fd: oversize, data: try control("asr_transcribe", model: model, size: (64 << 20) + 1)))
            XCTAssertEqual(try reply(oversize)["state"], "invalid_audio")

            let unsupported = try connectHost(path)
            defer { close(unsupported) }
            XCTAssertTrue(UnixSocket.writeAll(fd: unsupported, data: try control("asr_transcribe", model: "other-model", size: wav.count)))
            XCTAssertTrue(UnixSocket.writeAll(fd: unsupported, data: wav))
            XCTAssertEqual(try reply(unsupported)["state"], "unsupported_model")

            let short = try connectHost(path)
            defer { close(short) }
            XCTAssertTrue(UnixSocket.writeAll(fd: short, data: try control("asr_transcribe", model: model, size: wav.count)))
            XCTAssertTrue(UnixSocket.writeAll(fd: short, data: wav.prefix(3)))
            XCTAssertEqual(shutdown(short, SHUT_WR), 0)
            assertEOF(short)

            let timedOut = try connectHost(path)
            defer { close(timedOut) }
            XCTAssertTrue(UnixSocket.writeAll(fd: timedOut, data: try control("asr_transcribe", model: model, size: wav.count, timeout: 0.25)))
            XCTAssertTrue(UnixSocket.writeAll(fd: timedOut, data: wav.prefix(3)))
            assertEOF(timedOut)
        }
    }

    func testRecognitionBoundsResultAndDoesNotExposeEngineError() throws {
        for shouldThrow in [false, true] {
            try withHost(engine: FixtureRecognitionEngine { _ in
                if shouldThrow { throw FixtureError() }
                return String(repeating: "x", count: 1 << 20)
            }) { path in
                let fd = try connectHost(path)
                defer { close(fd) }
                XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: try control("asr_transcribe", model: model, size: wav.count)))
                XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: wav))
                XCTAssertEqual(try reply(fd)["state"], shouldThrow ? "recognition_error" : "result_too_large")
            }
        }
    }

    func testCancelledParakeetRequestReleasesWAVWhileSharedLoadIsSuspended() async throws {
        let started = expectation(description: "shared model load is suspended")
        let released = expectation(description: "cancelled request released its WAV")
        let recovered = expectation(description: "retry announced that the bundled model is ready")
        let (gate, resumeLoad) = AsyncStream<Void>.makeStream()
        let attempts = FixtureModelAttempts()
        let engine = ParakeetEngine { _ in
            try await attempts.failFirstLoad()
            started.fulfill()
            for await _ in gate {}
            try Task.checkCancellation()
            return { url in
                XCTAssertEqual(try Data(contentsOf: url), Data([0x52, 0x49, 0x46, 0x46]))
                return "fixture transcript"
            }
        }
        await engine.warmup { state in
            if state == .ready { recovered.fulfill() }
        }
        let failed = await engine.readiness()
        XCTAssertEqual(failed, .modelError)

        let cancelled = Task {
            let count = 4096
            let bytes = UnsafeMutableRawPointer.allocate(byteCount: count, alignment: 1)
            bytes.initializeMemory(as: UInt8.self, repeating: 0, count: count)
            let audio = Data(bytesNoCopy: bytes, count: count, deallocator: .custom { buffer, _ in
                buffer.deallocate()
                released.fulfill()
            })
            do {
                _ = try await engine.transcribeWAV(audio)
                XCTFail("cancelled request completed recognition")
            } catch is CancellationError {
            } catch {
                XCTFail("expected cancellation, got \(error)")
            }
        }
        await fulfillment(of: [started], timeout: 2)
        cancelled.cancel()
        await fulfillment(of: [released], timeout: 2)
        let suspended = await engine.readiness()
        XCTAssertEqual(suspended, .loading)

        resumeLoad.finish()
        await fulfillment(of: [recovered], timeout: 2)
        await cancelled.value
        let text = try await engine.transcribeWAV(Data([0x52, 0x49, 0x46, 0x46]))
        XCTAssertEqual(text, "fixture transcript")
    }

    @MainActor
    func testDaemonManagerShowsBundledModelRecoveryWithoutReplacingCustomHealth() async throws {
        let manager = DaemonManager()
        manager.state = try JSONDecoder().decode(CantripState.self, from: Data("""
        {"asr_mode":"local","local_endpoint":"http://bundled.invalid","local_model":"\(model)"}
        """.utf8))
        func report(_ local: String) throws {
            let status = try JSONDecoder().decode(StatusJSON.self, from: Data("""
            {"health":{"local":\(local)}}
            """.utf8))
            manager.applyASRHealth(status.health)
        }

        let modelError = """
        {"bundled":true,"ok":false,"latency_ms":0,"detail":"model error","endpoint":"http://bundled.invalid","model":"\(model)"}
        """
        let bundledRoute = manager.state
        func assertStaleBundledHealthIsIgnored() {
            for change in ["endpoint", "model", "mode"] {
                var route = bundledRoute
                switch change {
                case "endpoint": route.local_endpoint = "https://custom.invalid"
                case "model": route.local_model = "other-model"
                default: route.asr_mode = "remote"
                }
                manager.state = route
                XCTAssertFalse(manager.bundledModelFailed, change)
                XCTAssertFalse(manager.asrModeHealthy, change)
                XCTAssertFalse(manager.asrHealthSummary.contains("model error"), change)
                XCTAssertFalse(manager.asrHealthSummary.contains("ready"), change)
            }
            manager.state = bundledRoute
        }

        try report(modelError)
        XCTAssertTrue(manager.bundledModelFailed)
        XCTAssertTrue(manager.asrHealthSummary.contains("model error"))
        assertStaleBundledHealthIsIgnored()

        manager.updateBundledModelState(.modelError)
        XCTAssertTrue(manager.bundledModelFailed)
        XCTAssertFalse(manager.asrModeHealthy)
        XCTAssertTrue(manager.asrHealthSummary.contains("model error"))
        assertStaleBundledHealthIsIgnored()

        manager.updateBundledModelState(.loading)
        XCTAssertFalse(manager.bundledModelFailed)
        XCTAssertTrue(manager.asrHealthSummary.contains("loading"))
        manager.updateBundledModelState(.ready)
        // A late status result sampled before the retry finished must not undo readiness.
        try report(modelError)
        XCTAssertTrue(manager.asrModeHealthy)
        XCTAssertFalse(manager.bundledModelFailed)
        XCTAssertTrue(manager.asrHealthSummary.contains("local ready"))
        assertStaleBundledHealthIsIgnored()

        manager.state.local_endpoint = "https://custom.invalid"
        try report(#"{"ok":false,"latency_ms":0,"detail":"offline","endpoint":"https://custom.invalid"}"#)
        XCTAssertFalse(manager.asrModeHealthy)
        XCTAssertTrue(manager.asrHealthSummary.contains("offline"))
    }

    func testDisconnectAndDeadlineCancelInferenceAndDiscardLateResults() throws {
        for disconnect in [true, false] {
            let started = expectation(description: "fixture is transcribing")
            let cancelled = expectation(description: "inference task was cancelled")
            try withHost(engine: FixtureRecognitionEngine { _ in
                started.fulfill()
                do {
                    try await Task.sleep(nanoseconds: 10_000_000_000)
                } catch is CancellationError {
                    cancelled.fulfill()
                }
                return "late result"
            }) { path in
                let fd = try connectHost(path)
                defer { close(fd) }
                XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: try control("asr_transcribe", model: model, size: wav.count,
                                                                            timeout: disconnect ? 3 : 1)))
                XCTAssertTrue(UnixSocket.writeAll(fd: fd, data: wav))
                wait(for: [started], timeout: 2)
                if disconnect { XCTAssertEqual(shutdown(fd, SHUT_WR), 0) }
                assertEOF(fd)
                wait(for: [cancelled], timeout: 2)
            }
        }
    }
}
