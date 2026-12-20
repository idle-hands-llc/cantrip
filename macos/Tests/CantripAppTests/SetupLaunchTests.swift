import Combine
import Foundation
import XCTest
@testable import CantripApp

final class SetupLaunchTests: XCTestCase {
    private struct Unavailable: LocalizedError {
        var errorDescription: String? { "fixture model unavailable" }
    }

    private actor ModelAttempts {
        private(set) var count = 0

        func load(_ progress: (ModelLoadState) -> Void) throws -> ParakeetEngine.TranscribeFile {
            count += 1
            progress(.downloading(0.5))
            progress(.loading)
            if count == 1 { throw Unavailable() }
            return { _ in "ready" }
        }
    }

    @MainActor
    private final class Fixture {
        // The launch path consumes Go's policy decision and step order, not the state file.
        var kind = "not_started"
        var canRun = false
        var notify = true
        var completed: [String] = []
        var microphoneGranted = false
        var accessibilityGranted = false
        var microphoneRequests = 0
        var accessibilityRequests = 0
        var starts = 0
        var statusReadFailures = 0
        var hotkey = "OPTION + SPACE"
        let service = LoginItemFixture()
        private let steps = ["microphone", "accessibility", "hotkey", "model", "login_item"]

        func makeLaunch(engine: ParakeetEngine) -> SetupLaunch {
            SetupLaunch(run: run, engine: engine, microphone: {
                self.microphoneRequests += 1
                return self.microphoneGranted
            }, accessibility: {
                self.accessibilityRequests += 1
                return self.accessibilityGranted
            }, loginItem: service, startManager: {
                self.starts += 1
                // The real manager also warms up this same engine, after setup has completed.
                await engine.warmup { _ in }
            })
        }

        private func run(_ args: [String]) async throws -> Data {
            switch args {
            case ["setup", "--start", "--json"], ["setup", "--status", "--json"]:
                if statusReadFailures > 0 {
                    statusReadFailures -= 1
                    throw CocoaError(.fileReadUnknown)
                }
                let data = try JSONSerialization.data(withJSONObject: [
                    "kind": kind, "can_run": canRun, "notify": notify,
                    "next_step": steps.first { !completed.contains($0) } ?? "",
                    "message": "fixture setup notice",
                ])
                if args[1] == "--start", canRun { notify = false }
                return data
            case ["setup", "--prepare"], ["setup", "--prepare", "--explicit"]:
                if kind == "not_started" { kind = "incomplete" }
            case ["status", "--json", "--no-health"]:
                return try JSONSerialization.data(withJSONObject: ["hotkey": hotkey])
            default:
                if args.starts(with: ["setup", "--record-step"]), args.count == 4 {
                    XCTAssertEqual(args[3], "completed")
                    XCTAssertEqual(args[2], steps.first { !completed.contains($0) })
                    completed.append(args[2])
                    if completed == steps {
                        kind = "current"
                        canRun = true
                    }
                } else if args.starts(with: ["config", "set", "hotkey"]), args.count == 4 {
                    hotkey = args[3]
                } else {
                    XCTFail("unexpected CLI invocation: \(args)")
                }
            }
            return Data()
        }
    }

    @MainActor
    func testFirstRunResumesPermissionsAndRetriesModelBeforeStartingManagerOnce() async {
        let fixture = Fixture()
        let attempts = ModelAttempts()
        let engine = ParakeetEngine { progress in try await attempts.load(progress) }
        let launch = fixture.makeLaunch(engine: engine)
        await launch.launch()
        XCTAssertEqual(launch.screen, .step(.microphone))
        XCTAssertEqual(fixture.starts, 0)
        XCTAssertEqual(fixture.microphoneRequests, 0)
        XCTAssertEqual(fixture.accessibilityRequests, 0)
        let loadsAtLaunch = await attempts.count
        XCTAssertEqual(loadsAtLaunch, 0)

        await launch.proceed()
        XCTAssertEqual(launch.screen, .step(.microphone))
        XCTAssertNotNil(launch.problem)
        XCTAssertTrue(fixture.completed.isEmpty)
        fixture.microphoneGranted = true
        await launch.proceed()
        XCTAssertEqual(fixture.microphoneRequests, 2)
        XCTAssertEqual(launch.screen, .step(.accessibility))
        XCTAssertNil(launch.problem)

        let resumed = fixture.makeLaunch(engine: engine)
        await resumed.launch()
        XCTAssertEqual(resumed.screen, .step(.accessibility))
        XCTAssertEqual(fixture.microphoneRequests, 2)
        await resumed.proceed()
        XCTAssertEqual(resumed.screen, .step(.accessibility))
        XCTAssertNotNil(resumed.problem)
        fixture.accessibilityGranted = true
        await resumed.proceed()
        XCTAssertEqual(fixture.accessibilityRequests, 2)
        XCTAssertEqual(resumed.screen, .step(.hotkey))
        XCTAssertEqual(resumed.hotkey, "OPTION + SPACE")
        resumed.hotkey = "CTRL + INVALID"
        await resumed.proceed()
        XCTAssertEqual(resumed.screen, .step(.hotkey))
        XCTAssertEqual(fixture.hotkey, "OPTION + SPACE")
        resumed.hotkey = "CTRL + SHIFT + SPACE"
        await resumed.proceed()
        XCTAssertEqual(fixture.hotkey, "CTRL + SHIFT + SPACE")
        XCTAssertEqual(resumed.screen, .step(.model))

        await resumed.proceed()
        XCTAssertEqual(resumed.screen, .step(.model))
        XCTAssertEqual(resumed.model, .failed("fixture model unavailable"))
        XCTAssertEqual(fixture.starts, 0)
        await resumed.proceed()
        XCTAssertEqual(resumed.screen, .step(.loginItem))
        XCTAssertEqual(resumed.model, .ready)
        XCTAssertEqual(fixture.starts, 0)
        fixture.service.needsApproval = true
        await resumed.proceed()
        XCTAssertEqual(resumed.screen, .step(.loginItem))
        XCTAssertNotNil(resumed.problem)
        XCTAssertEqual(fixture.starts, 0)
        fixture.service.needsApproval = false
        await resumed.proceed()
        XCTAssertTrue(fixture.service.registered)
        XCTAssertEqual(resumed.screen, .complete)
        XCTAssertEqual(fixture.starts, 1)
        await resumed.launch()
        await resumed.openSetup()
        XCTAssertEqual(fixture.starts, 1)
        let loadsAfterCompletion = await attempts.count
        XCTAssertEqual(loadsAfterCompletion, 2, "one failed load and one successful load shared with manager warmup")
    }

    @MainActor
    func testSetupRejectsPlainEscapeButAcceptsModifiedEscape() async {
        let fixture = Fixture()
        fixture.kind = "incomplete"
        fixture.completed = ["microphone", "accessibility"]
        let launch = fixture.makeLaunch(engine: ParakeetEngine { _ in { _ in "ready" } })
        await launch.launch()
        XCTAssertEqual(launch.screen, .step(.hotkey))

        for value in ["ESC", "Escape"] {
            launch.hotkey = value
            await launch.proceed()
            XCTAssertEqual(launch.screen, .step(.hotkey))
            XCTAssertTrue(launch.problem?.contains("cancels dictation") == true)
            XCTAssertEqual(fixture.hotkey, "OPTION + SPACE")
            XCTAssertFalse(fixture.completed.contains("hotkey"))
        }

        launch.hotkey = "CTRL + ESC"
        await launch.proceed()
        XCTAssertEqual(launch.screen, .step(.model))
        XCTAssertEqual(fixture.hotkey, "CTRL + ESC")
        XCTAssertNil(launch.problem)
    }

    @MainActor
    func testOpeningSetupAfterDismissedLaunchStatusFailureStartsManagerOnce() async {
        let fixture = Fixture()
        fixture.kind = "current"
        fixture.canRun = true
        fixture.statusReadFailures = 1
        let launch = fixture.makeLaunch(engine: ParakeetEngine { _ in { _ in "ready" } })
        await launch.launch()
        XCTAssertEqual(launch.screen, .readLaunchStatus)
        XCTAssertNotNil(launch.problem)
        XCTAssertEqual(fixture.starts, 0)

        launch.dismiss()
        await launch.openSetup()
        XCTAssertEqual(launch.screen, .complete)
        XCTAssertNil(launch.problem)
        XCTAssertEqual(fixture.starts, 1)
        launch.dismiss()
        await launch.openSetup()
        XCTAssertEqual(fixture.starts, 1)
    }

    @MainActor
    func testFinderLaunchUsesLoginShellStateDirectoryForSetupAndServe() async throws {
        let files = FileManager.default
        let root = URL(fileURLWithPath: "/tmp/cantrip-\(UUID().uuidString)")
        let state = root.appendingPathComponent("state")
        let recordDir = state.appendingPathComponent("cantrip")
        try files.createDirectory(at: recordDir, withIntermediateDirectories: true)
        defer { try? files.removeItem(at: root) }
        let record = """
            {"kind":"current","can_run":true,"next_step":"","notify":false}
            """
        try record.write(to: recordDir.appendingPathComponent("setup.json"), atomically: true, encoding: .utf8)
        let profile = root.appendingPathComponent("profile-state")
        try state.path.write(to: profile, atomically: true, encoding: .utf8)
        let cli = root.appendingPathComponent("cantrip")
        try """
            #!/bin/sh
            case "$*" in
              'setup --start --json'|'setup --status --json') /bin/cat "$XDG_STATE_HOME/cantrip/setup.json" ;;
              serve) [ -f "$XDG_STATE_HOME/cantrip/setup.json" ] && /usr/bin/touch "$XDG_STATE_HOME/served" ;;
              *) exit 1 ;;
            esac
            """.write(to: cli, atomically: true, encoding: .utf8)
        try files.setAttributes([.posixPermissions: 0o700], ofItemAtPath: cli.path)
        let manager = DaemonManager(processEnvironment: ["HOME": root.path, "XDG_RUNTIME_DIR": root.appendingPathComponent("run").path],
                                    loginShellEnvironment: { ["XDG_STATE_HOME": (try? String(contentsOf: profile, encoding: .utf8)) ?? ""] },
                                    cliBinary: cli.path, engine: ParakeetEngine { _ in { _ in "ready" } })
        defer { manager.stopAllSync() }

        await manager.setup.launch()
        XCTAssertNil(manager.setup.screen)
        XCTAssertNil(manager.setup.problem)
        let served = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            files.fileExists(atPath: state.appendingPathComponent("served").path)
        }, object: nil)
        await fulfillment(of: [served], timeout: 5)

        try root.appendingPathComponent("other-state").path.write(to: profile, atomically: true, encoding: .utf8)
        await manager.setup.openSetup()
        XCTAssertEqual(manager.setup.screen, .complete)
        XCTAssertNil(manager.setup.problem)
    }

    @MainActor
    func testSetupDisplaysDownloadProgressThenLoadingBeforeTheModelIsReady() async {
        let fixture = Fixture()
        fixture.kind = "incomplete"
        fixture.completed = ["microphone", "accessibility", "hotkey"]
        let (download, downloadFinished) = AsyncStream<Void>.makeStream()
        let (loading, loadingFinished) = AsyncStream<Void>.makeStream()
        let engine = ParakeetEngine { progress in
            progress(.downloading(0.5))
            for await _ in download {}
            progress(.loading)
            for await _ in loading {}
            return { _ in "ready" }
        }
        let launch = fixture.makeLaunch(engine: engine)
        await launch.launch()
        let downloading = expectation(description: "setup reports download progress")
        let loadingAfterDownload = expectation(description: "setup reports loading after download")
        var didSeeDownload = false
        let changes = launch.$model.sink { state in
            if state == .downloading(0.5) {
                didSeeDownload = true
                downloading.fulfill()
            } else if state == .loading, didSeeDownload {
                loadingAfterDownload.fulfill()
            }
        }
        let load = Task { await launch.proceed() }
        await fulfillment(of: [downloading], timeout: 2)
        XCTAssertEqual(launch.model, .downloading(0.5))
        downloadFinished.finish()
        await fulfillment(of: [loadingAfterDownload], timeout: 2)
        XCTAssertEqual(launch.model, .loading)
        XCTAssertEqual(launch.screen, .step(.model))
        XCTAssertEqual(fixture.starts, 0)
        loadingFinished.finish()
        await load.value
        XCTAssertEqual(launch.model, .ready)
        XCTAssertEqual(launch.screen, .step(.loginItem))
        changes.cancel()
    }

    @MainActor
    func testCompatibleLaunchOffersOnceAndSetupRemainsAvailableAfterLater() async {
        let fixture = Fixture()
        let engine = ParakeetEngine { _ in { _ in "ready" } }
        fixture.kind = "older_compatible"
        fixture.canRun = true
        fixture.completed = ["microphone", "accessibility", "hotkey", "model"]
        let launch = fixture.makeLaunch(engine: engine)
        await launch.launch()
        XCTAssertEqual(fixture.starts, 1)
        XCTAssertEqual(launch.screen, .offer("fixture setup notice"))
        launch.dismiss()
        XCTAssertNil(launch.screen)
        let relaunched = fixture.makeLaunch(engine: engine)
        await relaunched.launch()
        XCTAssertEqual(fixture.starts, 2)
        XCTAssertNil(relaunched.screen)
        await relaunched.openSetup()
        XCTAssertEqual(relaunched.screen, .step(.loginItem))
        await relaunched.proceed()
        XCTAssertEqual(fixture.starts, 2, "applying changes must not start a second manager")
    }

    @MainActor
    func testDecliningIncompatibleSetupLeavesPermissionsModelAndDaemonStoppedOnEveryLaunch() async {
        let fixture = Fixture()
        let engine = ParakeetEngine { _ in XCTFail("loaded model despite incompatible setup"); return { _ in "" } }
        fixture.kind = "older_incompatible"
        for _ in 0..<2 {
            let launch = fixture.makeLaunch(engine: engine)
            await launch.launch()
            XCTAssertEqual(launch.screen, .incompatible("fixture setup notice"))
            launch.dismiss()
            XCTAssertNil(launch.screen)
        }
        XCTAssertEqual(fixture.starts, 0)
        XCTAssertEqual(fixture.microphoneRequests, 0)
        XCTAssertEqual(fixture.accessibilityRequests, 0)
        XCTAssertFalse(fixture.service.registered)
    }

    @MainActor
    func testDowngradeWarnsOnceAndRunsWithoutChangingSetup() async {
        let fixture = Fixture()
        let engine = ParakeetEngine { _ in { _ in "ready" } }
        fixture.kind = "newer"
        fixture.canRun = true
        let launch = fixture.makeLaunch(engine: engine)
        await launch.launch()
        XCTAssertEqual(launch.screen, .newer("fixture setup notice"))
        XCTAssertEqual(fixture.starts, 1)
        let relaunched = fixture.makeLaunch(engine: engine)
        await relaunched.launch()
        XCTAssertNil(relaunched.screen)
        XCTAssertEqual(fixture.starts, 2)
        XCTAssertTrue(fixture.completed.isEmpty)
    }

    @MainActor
    func testRestartRefusesWhenCallerCannotReachRunningAppsDaemon() throws {
        let files = FileManager.default
        let root = URL(fileURLWithPath: "/tmp/cantrip-\(UUID().uuidString)")
        let appRuntime = root.appendingPathComponent("app")
        let cliRuntime = root.appendingPathComponent("cli")
        for path in [appRuntime, cliRuntime] {
            try files.createDirectory(at: path, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        }
        defer { try? files.removeItem(at: root) }
        let listener = try UnixSocket.bindListener(path: appRuntime.appendingPathComponent("cantrip.sock").path)
        defer { close(listener) }
        let child = Process()
        child.executableURL = URL(fileURLWithPath: "/bin/sleep")
        child.arguments = ["30"]
        try child.run()
        defer { if child.isRunning { child.terminate(); child.waitUntilExit() } }

        let cli = root.appendingPathComponent("cantrip")
        let status = appRuntime.appendingPathComponent("status.json")
        try """
            #!/bin/sh
            [ "$*" = 'status --json --no-health' ] || exit 1
            if [ -S "$XDG_RUNTIME_DIR/cantrip.sock" ]; then
                /bin/cat "$XDG_RUNTIME_DIR/status.json"
            else
                printf '%s\\n' '{"daemon_running":false,"state":null}'
            fi
            """.write(to: cli, atomically: true, encoding: .utf8)
        try files.setAttributes([.posixPermissions: 0o700], ofItemAtPath: cli.path)
        func writeState(pid: pid_t, phase: String) throws {
            try """
                {"daemon_running":true,"state":{"pid":\(pid),"phase":"\(phase)"}}
                """.write(to: status, atomically: true, encoding: .utf8)
        }
        var quits = 0
        func restart(with runtime: URL) throws {
            try MacLifecycle.restart(appPIDs: [getpid()], cli: cli, environment: ["XDG_RUNTIME_DIR": runtime.path]) { quits += 1 }
        }

        try writeState(pid: child.processIdentifier, phase: "transcribing")
        XCTAssertThrowsError(try restart(with: cliRuntime)) { error in
            XCTAssertTrue(error.localizedDescription.contains("verify"))
        }
        XCTAssertThrowsError(try restart(with: appRuntime)) { error in
            XCTAssertTrue(error.localizedDescription.contains("transcribing"))
        }
        try writeState(pid: getpid(), phase: "idle")
        XCTAssertThrowsError(try restart(with: appRuntime))
        XCTAssertEqual(quits, 0)

        try writeState(pid: child.processIdentifier, phase: "idle")
        try restart(with: appRuntime)
        XCTAssertEqual(quits, 1)
    }

    @MainActor
    func testRemoveUnregistersBeforeQuittingAndDoesNotQuitOnUnregisterFailure() throws {
        let service = LoginItemFixture()
        try service.register()
        var quits = 0
        service.failUnregister = true
        XCTAssertThrowsError(try MacLifecycle.remove(loginItem: service) { quits += 1 })
        XCTAssertEqual(quits, 0)
        service.failUnregister = false
        try MacLifecycle.remove(loginItem: service) {
            XCTAssertFalse(service.registered)
            quits += 1
        }
        XCTAssertEqual(quits, 1)
    }
}

@MainActor
private final class LoginItemFixture: LoginItemService {
    var registered = false
    var needsApproval = false
    var failUnregister = false

    func register() throws {
        if needsApproval { throw LoginItemError.needsApproval }
        registered = true
    }

    func unregister() throws {
        if failUnregister { throw LoginItemError.needsApproval }
        registered = false
    }
}
