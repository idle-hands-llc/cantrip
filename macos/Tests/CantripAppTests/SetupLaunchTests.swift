import AppKit
import Foundation
import XCTest
@testable import CantripApp

final class SetupLaunchTests: XCTestCase {
    @MainActor
    private final class Fixture {
        static let steps = ["microphone", "accessibility", "hotkey", "model", "login_item"]
        var steps = Fixture.steps
        var kind = "not_started"
        var canRun = false
        var notify = true
        var completed: [String] = []
        var microphoneGranted = false
        var accessibilityGranted = false
        var microphoneRequests = 0
        var microphoneReads = 0
        var accessibilityRequests = 0
        var starts = 0
        var hotkeyPaused = false
        var hotkey = "CTRL + SPACE"
        var tap: SetupLaunch.TapStatus = .waiting
        var commands: [[String]] = []
        var failSave = false
        var failRecord = false
        var failStatus = false
        var emptyCursor = false
        var failPrepare = false
        var save: (() async -> Void)?
        var onStart: (() -> Void)?
        let service = LoginItemFixture()

        func makeLaunch(engine: ParakeetEngine = ParakeetEngine { _ in { _ in "ready" } }) -> SetupLaunch {
            SetupLaunch(run: run, engine: engine, microphoneStatus: {
                self.microphoneReads += 1
                return self.microphoneGranted ? .authorized : .notDetermined
            }, requestMicrophone: {
                self.microphoneRequests += 1
            }, accessibilityStatus: { self.accessibilityGranted }, requestAccessibility: {
                self.accessibilityRequests += 1
            }, loginItem: service, tapStatus: { self.tap }, startManager: {
                self.starts += 1
                self.onStart?()
            }, pauseHotkey: { self.hotkeyPaused = $0 })
        }

        func markCurrent() {
            kind = "current"
            canRun = true
            completed = steps
        }

        private func run(_ args: [String]) async throws -> Data {
            commands.append(args)
            switch args {
            case ["setup", "--start", "--json"], ["setup", "--status", "--json"]:
                if failStatus { throw CocoaError(.fileReadUnknown) }
                let data = try JSONSerialization.data(withJSONObject: [
                    "kind": kind, "can_run": canRun, "notify": notify,
                    "next_step": emptyCursor ? "" : ((kind == "not_started" ? "config" : steps.first { !completed.contains($0) }) ?? ""),
                    "steps": (["config"] + steps).map { ["id": $0, "optional": false] },
                    "outcomes": Dictionary(uniqueKeysWithValues: (kind == "not_started" ? [] : ["config"] + completed).map { ($0, "completed") }),
                    "message": "Fixture setup notice",
                ])
                if args[1] == "--start", canRun { notify = false }
                return data
            case ["setup", "--prepare"], ["setup", "--prepare", "--explicit"]:
                if failPrepare { throw CocoaError(.fileWriteUnknown) }
                if kind == "not_started" { kind = "incomplete" }
                if completed == steps { markCurrent() }
            case ["status", "--json", "--no-health"]:
                return try JSONSerialization.data(withJSONObject: ["hotkey": hotkey])
            default:
                if args.starts(with: ["setup", "--record-step"]), args.count == 4 {
                    XCTAssertEqual(args[3], "completed")
                    XCTAssertEqual(args[2], steps.first { !completed.contains($0) })
                    if failRecord { throw CocoaError(.fileWriteUnknown) }
                    completed.append(args[2])
                    if completed == steps { markCurrent() }
                } else if args.starts(with: ["config", "set", "hotkey"]), args.count == 4 {
                    await save?()
                    if failSave { throw CocoaError(.fileWriteUnknown) }
                    hotkey = args[3]
                } else {
                    XCTFail("unexpected CLI invocation: \(args)")
                }
            }
            return Data()
        }
    }

    @MainActor
    func testChecklistKeepsUntouchedHotkeyAndIdleModelPendingWithoutPassiveEffects() async {
        let fixture = Fixture()
        let engine = ParakeetEngine { _ in XCTFail("passive refresh loaded model"); return { _ in "" } }
        fixture.microphoneGranted = true
        fixture.accessibilityGranted = true
        let setup = fixture.makeLaunch(engine: engine)
        await setup.launch()
        let commands = fixture.commands
        await setup.refresh()
        XCTAssertTrue(setup.isVisible)
        XCTAssertEqual(setup.model, .idle)
        XCTAssertEqual(setup.hotkeyState, .needsConfirmation)
        XCTAssertFalse(setup.isReady)
        XCTAssertEqual(fixture.commands, commands)
        XCTAssertEqual(fixture.microphoneRequests, 0)
        XCTAssertEqual(fixture.accessibilityRequests, 0)
        await setup.continueSetup()
        XCTAssertEqual(fixture.completed, ["microphone", "accessibility"])
        XCTAssertEqual(fixture.starts, 0)
    }

    @MainActor
    func testFirstRunRechecksOutOfOrderActionsButRequiresAnotherUnreceiptedHotkeyAfterInterruption() async {
        let fixture = Fixture()
        let engine = ParakeetEngine { _ in { _ in "ready" } }
        let first = fixture.makeLaunch(engine: engine)
        await first.launch()
        await first.perform(.model)
        await first.perform(.loginItem)
        await first.perform(.hotkey)
        XCTAssertTrue(fixture.completed.isEmpty)
        XCTAssertEqual(first.hotkeyState, .waiting)
        first.dismiss()
        await first.openSetup()
        XCTAssertEqual(first.hotkeyState, .waiting, "reopening in the same app does not require another save")

        let resumed = fixture.makeLaunch(engine: engine)
        await resumed.launch()
        XCTAssertEqual(resumed.hotkeyState, .needsConfirmation)
        XCTAssertEqual(resumed.model, .ready)
        XCTAssertEqual(resumed.loginStatus, .enabled)
        await resumed.perform(.accessibility)
        XCTAssertEqual(fixture.accessibilityRequests, 1)
        fixture.microphoneGranted = true
        fixture.accessibilityGranted = true
        await resumed.refresh()
        XCTAssertEqual(resumed.microphone, .authorized)
        XCTAssertEqual(resumed.accessibilityGranted, true)
        XCTAssertTrue(fixture.completed.isEmpty, "permission polling does not write receipts")

        fixture.failSave = true
        await resumed.perform(.hotkey)
        XCTAssertNotNil(resumed.rowProblems[.hotkey])
        XCTAssertFalse(fixture.completed.contains("hotkey"))
        fixture.failSave = false
        await resumed.perform(.hotkey)
        XCTAssertEqual(fixture.completed, Fixture.steps)
        XCTAssertEqual(fixture.starts, 1, "a tap was not a prerequisite for permitting startup")
        XCTAssertEqual(resumed.hotkeyState, .waiting)
        XCTAssertFalse(resumed.isReady)
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        await resumed.refresh()
        XCTAssertEqual(resumed.hotkeyState, .active(fixture.hotkey))
        XCTAssertTrue(resumed.isReady)
        XCTAssertEqual(fixture.service.registrations, 1)
    }

    @MainActor
    func testCompletedChecklistRepairsRevocationAndTracksTapLossChangeAndOverride() async {
        let fixture = Fixture()
        fixture.markCurrent()
        fixture.microphoneGranted = true
        fixture.service.status = .enabled
        fixture.tap = .inactive("Tap disabled")
        let setup = fixture.makeLaunch()
        await setup.launch()
        XCTAssertFalse(setup.isVisible)
        XCTAssertEqual(fixture.starts, 1)
        XCTAssertEqual(fixture.accessibilityRequests, 0)
        await setup.openSetup()
        XCTAssertEqual(setup.accessibilityGranted, false)
        XCTAssertFalse(setup.isReady)
        XCTAssertEqual(fixture.accessibilityRequests, 0)
        await setup.perform(.accessibility)
        XCTAssertEqual(fixture.accessibilityRequests, 1)
        fixture.accessibilityGranted = true
        await setup.perform(.model)
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        await setup.refresh()
        XCTAssertTrue(setup.isReady)
        fixture.tap = .inactive("Tap disabled")
        fixture.service.status = .notRegistered
        await setup.refresh()
        XCTAssertFalse(setup.isReady)
        await setup.perform(.loginItem)
        XCTAssertEqual(setup.loginStatus, .enabled)

        setup.hotkey = "CTRL + ESC"
        await setup.perform(.hotkey)
        XCTAssertFalse(setup.isReady)
        fixture.tap = .enabled("OPTION + SPACE", overridden: true)
        await setup.refresh()
        guard case .inactive(let issue) = setup.hotkeyState else { return XCTFail("override reported healthy") }
        XCTAssertTrue(issue.contains("CANTRIP_HOTKEY"))
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        await setup.refresh()
        XCTAssertTrue(setup.isReady)
        fixture.failSave = true
        await setup.perform(.hotkey)
        XCTAssertFalse(setup.isReady, "an unsuccessful sync must not be shown as ready")
        XCTAssertFalse(fixture.commands.contains { $0.starts(with: ["setup", "--record-step"]) })
        XCTAssertEqual(fixture.starts, 1)
    }

    @MainActor
    func testAcknowledgedHotkeyFollowsExternalChangesWithoutDiscardingEdits() async {
        let fixture = Fixture()
        fixture.markCurrent()
        let setup = fixture.makeLaunch()
        await setup.launch()
        await setup.openSetup()

        let saved = "CTRL + ESC"
        setup.hotkey = saved
        await setup.perform(.hotkey)
        fixture.tap = .enabled("CONTROL + ESCAPE", overridden: false)
        await setup.refresh()
        XCTAssertEqual(setup.hotkeyState, .active("CONTROL + ESCAPE"))

        fixture.hotkey = "OPTION + SPACE"
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        await setup.refresh()
        XCTAssertEqual(setup.hotkeyState, .active(fixture.hotkey))
        XCTAssertEqual(setup.hotkey, fixture.hotkey)
        setup.dismiss()
        await setup.openSetup()
        XCTAssertEqual(setup.hotkeyState, .active(fixture.hotkey))
        XCTAssertEqual(setup.hotkey, fixture.hotkey)

        setup.hotkey = ""
        setup.dismiss()
        fixture.hotkey = "SHIFT + SPACE"
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        await setup.openSetup()
        XCTAssertEqual(setup.hotkeyState, .active(fixture.hotkey))
        XCTAssertEqual(setup.hotkey, "", "a cleared editor is still a draft")
    }

    @MainActor
    func testCancelAfterRejectedHotkeyRestoresTheRunningOne() async {
        let fixture = Fixture()
        fixture.markCurrent()
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        let setup = fixture.makeLaunch()
        await setup.launch()
        await setup.openSetup()
        setup.hotkey = "CTRL + NOPE"
        await setup.perform(.hotkey)
        XCTAssertNotNil(setup.rowProblems[.hotkey])
        XCTAssertEqual(setup.hotkey, "CTRL + NOPE", "a rejected hotkey stays editable")

        setup.cancelHotkeyChange()
        XCTAssertEqual(setup.hotkey, fixture.hotkey)
        XCTAssertEqual(setup.hotkeyState, .active(fixture.hotkey))
        XCTAssertNil(setup.rowProblems[.hotkey])
        XCTAssertFalse(fixture.commands.contains { $0.first == "config" })
    }

    @MainActor
    private func key(_ code: UInt16, _ modifiers: NSEvent.ModifierFlags = [], type: NSEvent.EventType = .keyDown) throws -> NSEvent {
        try XCTUnwrap(NSEvent.keyEvent(with: type, location: .zero, modifierFlags: modifiers, timestamp: 0, windowNumber: 0,
                                       context: nil, characters: "", charactersIgnoringModifiers: "", isARepeat: false, keyCode: code))
    }

    @MainActor
    func testPressingAShortcutSavesItAndUnusableKeysKeepRecording() async throws {
        _ = NSApplication.shared
        let fixture = Fixture()
        fixture.markCurrent()
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        let setup = fixture.makeLaunch()
        let controller = SetupWindow(setup: setup)
        defer { setup.dismiss(); withExtendedLifetime(controller) {} }
        await setup.launch()
        await setup.openSetup()
        let window = try XCTUnwrap(NSApp.windows.first { $0.title == "Cantrip Setup" && $0.isVisible })

        setup.startRecordingHotkey()
        XCTAssertTrue(fixture.hotkeyPaused, "the running hotkey must not start a dictation while recording")
        setup.recordKey(try key(0))
        setup.recordKey(try key(0, .shift))
        XCTAssertTrue(setup.isRecordingHotkey, "a plain letter would take over typing")
        XCTAssertNotNil(setup.recordingProblem)
        window.appearance = NSAppearance(named: .darkAqua)
        try await capture("recording-rejected-dark", window: window)
        setup.recordKey(try key(126, .command))
        XCTAssertTrue(setup.isRecordingHotkey, "arrow keys have no config name")
        XCTAssertFalse(fixture.commands.contains { $0.first == "config" })

        setup.recordKey(try key(53))
        XCTAssertFalse(setup.isRecordingHotkey, "Escape cancels")
        XCTAssertFalse(fixture.hotkeyPaused)
        XCTAssertEqual(setup.hotkey, "CTRL + SPACE")

        setup.startRecordingHotkey()
        setup.recordKey(try key(55, [.command, .shift], type: .flagsChanged))
        XCTAssertEqual(setup.heldModifiers, "⇧⌘")
        window.appearance = NSAppearance(named: .aqua)
        try await capture("recording-held", window: window)
        // Through the app's event queue, as a real key press arrives.
        NSApp.postEvent(try key(49, [.command, .shift]), atStart: false)
        while let event = NSApp.nextEvent(matching: .any, until: Date().addingTimeInterval(0.2), inMode: .default, dequeue: true) {
            NSApp.sendEvent(event)
        }
        XCTAssertFalse(fixture.hotkeyPaused)
        for _ in 0..<200 where fixture.hotkey == "CTRL + SPACE" { await Task.yield() }
        XCTAssertTrue(HostBridge.sameHotkey(fixture.hotkey, "CMD + SHIFT + SPACE"), fixture.hotkey)

        for _ in 0..<200 where setup.isWorking { await Task.yield() }
        setup.startRecordingHotkey()
        XCTAssertTrue(setup.isRecordingHotkey)
        await setup.perform(.model)
        XCTAssertFalse(setup.isRecordingHotkey, "a shortcut pressed during another action could not be saved")
        XCTAssertFalse(fixture.hotkeyPaused)

        setup.startRecordingHotkey()
        XCTAssertTrue(fixture.hotkeyPaused)
        setup.dismiss()
        XCTAssertFalse(fixture.hotkeyPaused, "closing Setup turns the hotkey back on")
    }

    @MainActor
    func testUnacknowledgedHotkeySaveRemainsPendingOnReopen() async {
        let fixture = Fixture()
        fixture.markCurrent()
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        let setup = fixture.makeLaunch()
        await setup.launch()
        await setup.openSetup()
        setup.hotkey = "CTRL + ESC"
        await setup.perform(.hotkey)
        setup.dismiss()
        await setup.openSetup()
        guard case .inactive = setup.hotkeyState else { return XCTFail("the running tap did not acknowledge the save") }
        XCTAssertEqual(setup.hotkey, "CTRL + ESC")
    }

    @MainActor
    func testLoginRequiresApprovalAndRecordRetryDoesNotRegisterAgain() async {
        let fixture = Fixture()
        fixture.kind = "incomplete"
        fixture.completed = Array(Fixture.steps.dropLast())
        fixture.service.requiresApprovalOnRegister = true
        let setup = fixture.makeLaunch()
        await setup.launch()
        await setup.perform(.loginItem)
        XCTAssertEqual(setup.loginStatus, .requiresApproval)
        XCTAssertFalse(fixture.completed.contains("login_item"))
        fixture.service.status = .enabled
        await setup.refresh()
        XCTAssertTrue(setup.canContinue)
        fixture.failRecord = true
        await setup.continueSetup()
        XCTAssertNotNil(setup.rowProblems[.loginItem])
        fixture.failRecord = false
        await setup.continueSetup()
        XCTAssertNil(setup.rowProblems[.loginItem])
        XCTAssertEqual(fixture.completed, Fixture.steps)
        XCTAssertEqual(fixture.starts, 1)
        XCTAssertEqual(fixture.service.registrations, 1)
    }

    private actor ModelAttempts {
        private(set) var count = 0
        func next() -> Int { count += 1; return count }
    }

    @MainActor
    func testModelProgressSurvivesReopenAndFailureIsRetryable() async {
        let fixture = Fixture()
        let (release, finish) = AsyncStream<Void>.makeStream()
        let (progress, report) = AsyncStream<Void>.makeStream()
        let attempts = ModelAttempts()
        let engine = ParakeetEngine { update in
            if await attempts.next() > 1 { return { _ in "ready" } }
            update(.downloading(0.5))
            report.finish()
            for await _ in release {}
            throw CocoaError(.fileReadUnknown)
        }
        let setup = fixture.makeLaunch(engine: engine)
        await setup.launch()
        let load = Task { await setup.perform(.model) }
        for await _ in progress {}
        setup.dismiss()
        let reopen = Task { await setup.openSetup() }
        await Task.yield()
        for _ in 0..<100 where setup.model != .downloading(0.5) {
            await setup.refresh()
            await Task.yield()
        }
        XCTAssertEqual(setup.model, .downloading(0.5))
        finish.finish()
        await load.value
        await reopen.value
        guard case .failed = setup.model else { return XCTFail("missing actual model load failure") }
        XCTAssertNil(setup.rowProblems[.model], "the closed action's error must not patch the reopened presentation")
        await setup.perform(.model)
        XCTAssertEqual(setup.model, .ready)
        await engine.warmup { _ in }
        let loads = await attempts.count
        XCTAssertEqual(loads, 2, "one failed load and one successful load shared with manager warmup")
    }

    @MainActor
    func testFailedManualModelLoadClearsWhenManagerWarmupSucceeds() async {
        let fixture = Fixture()
        fixture.kind = "incomplete"
        fixture.completed = Array(Fixture.steps.dropLast())
        fixture.microphoneGranted = true
        fixture.accessibilityGranted = true
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        let attempts = ModelAttempts()
        let engine = ParakeetEngine { _ in
            if await attempts.next() == 1 { throw CocoaError(.fileReadUnknown) }
            return { _ in "ready" }
        }
        var warmup: Task<Void, Never>?
        fixture.onStart = { warmup = Task { await engine.warmup { _ in } } }
        let setup = fixture.makeLaunch(engine: engine)
        await setup.launch()
        await setup.perform(.model)
        guard case .failed = setup.model else { return XCTFail("missing model load failure") }
        XCTAssertNil(setup.rowProblems[.model])
        XCTAssertFalse(setup.isReady)

        await setup.perform(.loginItem)
        XCTAssertEqual(fixture.starts, 1)
        await warmup?.value
        await setup.refresh()
        XCTAssertEqual(setup.model, .ready)
        XCTAssertTrue(setup.isReady)
    }

    @MainActor
    func testLoadedModelReceiptFailureRemainsRetryable() async {
        let fixture = Fixture()
        fixture.kind = "incomplete"
        fixture.completed = ["microphone", "accessibility", "hotkey"]
        fixture.failRecord = true
        let setup = fixture.makeLaunch()
        await setup.launch()
        await setup.perform(.model)
        XCTAssertEqual(setup.model, .ready)
        XCTAssertNotNil(setup.rowProblems[.model])
        await setup.refresh()
        XCTAssertNotNil(setup.rowProblems[.model])
        fixture.failRecord = false
        await setup.continueSetup()
        XCTAssertTrue(fixture.completed.contains("model"))
        XCTAssertNil(setup.rowProblems[.model])
    }

    @MainActor
    func testPlainEscapeCannotSave() async {
        let fixture = Fixture()
        let setup = fixture.makeLaunch()
        await setup.launch()
        setup.hotkey = "ESC"
        await setup.perform(.hotkey)
        XCTAssertTrue(setup.rowProblems[.hotkey]?.contains("cancels dictation") == true)
        XCTAssertFalse(fixture.commands.contains { $0.starts(with: ["config", "set"]) })
    }

    @MainActor
    func testLateSaveErrorDoesNotInvalidateReopenedCompletedChecklist() async {
        let fixture = Fixture()
        fixture.markCurrent()
        fixture.microphoneGranted = true
        fixture.accessibilityGranted = true
        fixture.service.status = .enabled
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        let setup = fixture.makeLaunch()
        await setup.launch()
        await setup.openSetup()
        await setup.perform(.model)
        XCTAssertTrue(setup.isReady)

        let (started, notify) = AsyncStream<Void>.makeStream()
        let (pending, finish) = AsyncStream<Void>.makeStream()
        fixture.save = { notify.finish(); for await _ in pending {} }
        fixture.failSave = true
        setup.hotkey = "CTRL + ESC"
        let save = Task { await setup.perform(.hotkey) }
        for await _ in started {}
        setup.dismiss()
        let reopen = Task { await setup.openSetup() }
        finish.finish()
        await save.value
        await reopen.value
        XCTAssertNil(setup.rowProblems[.hotkey])
        XCTAssertEqual(setup.hotkeyState, .active(fixture.hotkey))
        XCTAssertTrue(setup.isReady)
        XCTAssertEqual(setup.hotkey, "CTRL + ESC", "the failed write did not erase the user's draft")
        XCTAssertEqual(fixture.commands.filter { $0.starts(with: ["config", "set"]) }.count, 1)
    }

    @MainActor
    func testCompatibleUpgradeStartsOnceAndAppliesOnlyOnAction() async {
        let fixture = Fixture()
        fixture.kind = "older_compatible"
        fixture.canRun = true
        fixture.completed = Array(Fixture.steps.dropLast())
        let first = fixture.makeLaunch()
        await first.launch()
        XCTAssertEqual(first.notice, .upgrade("Fixture setup notice"))
        XCTAssertEqual(fixture.starts, 1)
        XCTAssertFalse(fixture.commands.contains { $0.contains("--prepare") })
        first.dismiss()
        let resumed = fixture.makeLaunch()
        await resumed.launch()
        XCTAssertFalse(resumed.isVisible)
        await resumed.openSetup()
        XCTAssertEqual(resumed.notice, .upgrade("Fixture setup notice"))
        fixture.service.status = .enabled
        await resumed.applyUpgrade()
        XCTAssertEqual(fixture.completed, Fixture.steps)
        XCTAssertEqual(fixture.service.registrations, 0)
        XCTAssertEqual(fixture.starts, 2)
    }

    @MainActor
    func testIncompatibleUpgradeWaitsForApplyAndDowngradeIsReadOnly() async {
        let fixture = Fixture()
        fixture.kind = "older_incompatible"
        let incompatible = fixture.makeLaunch()
        await incompatible.launch()
        XCTAssertEqual(incompatible.notice, .requiredUpgrade("Fixture setup notice"))
        await incompatible.perform(.loginItem)
        XCTAssertEqual(fixture.starts, 0)
        XCTAssertEqual(fixture.service.registrations, 0)

        fixture.kind = "newer"
        fixture.canRun = true
        let newer = fixture.makeLaunch()
        await newer.launch()
        XCTAssertEqual(newer.notice, .readOnly("Fixture setup notice"))
        await newer.applyUpgrade()
        await newer.perform(.hotkey)
        await newer.continueSetup()
        XCTAssertEqual(fixture.starts, 1)
        XCTAssertFalse(fixture.commands.contains { $0.contains("--prepare") || $0.contains("--record-step") || $0.starts(with: ["config", "set"]) })
        newer.dismiss()
        await newer.openSetup()
        XCTAssertEqual(newer.notice, .readOnly("Fixture setup notice"))
        let relaunched = fixture.makeLaunch()
        await relaunched.launch()
        XCTAssertFalse(relaunched.isVisible)
    }

    @MainActor
    func testBootstrapFailureRetriesAndUnknownStepStopsRecording() async {
        let fixture = Fixture()
        fixture.failPrepare = true
        let setup = fixture.makeLaunch()
        await setup.launch()
        XCTAssertNotNil(setup.problem)
        XCTAssertFalse(setup.canAct)
        fixture.failPrepare = false
        fixture.steps.insert("future_step", at: 0)
        await setup.retrySetup()
        XCTAssertTrue(setup.problem?.contains("future_step") == true)
        await setup.perform(.loginItem)
        XCTAssertEqual(fixture.service.registrations, 0)
        XCTAssertEqual(fixture.starts, 0)
    }

    @MainActor
    func testOpeningAfterFailedLaunchStartsManagerOnce() async {
        let fixture = Fixture()
        fixture.markCurrent()
        fixture.failStatus = true
        let setup = fixture.makeLaunch()
        await setup.launch()
        XCTAssertNotNil(setup.problem)
        XCTAssertEqual(fixture.starts, 0)
        setup.dismiss()
        fixture.failStatus = false
        await setup.openSetup()
        XCTAssertNil(setup.problem)
        XCTAssertEqual(fixture.starts, 1)
        setup.dismiss()
        await setup.openSetup()
        XCTAssertEqual(fixture.starts, 1)
    }

    @MainActor
    func testEmptyCursorDoesNotPermitMalformedStatusToStartOrWrite() async {
        let fixture = Fixture()
        fixture.kind = "current"
        fixture.canRun = true
        fixture.emptyCursor = true
        let setup = fixture.makeLaunch()
        await setup.launch()
        XCTAssertNotNil(setup.problem)
        XCTAssertEqual(fixture.starts, 0)
        XCTAssertFalse(setup.canAct)
        XCTAssertFalse(setup.isReady)
    }

    @MainActor
    func testPollingObservesPermissionChangesAndStopsOnCloseWithoutStartingCLIProcesses() async throws {
        let fixture = Fixture()
        let setup = fixture.makeLaunch()
        await setup.launch()
        fixture.microphoneGranted = true
        let commands = fixture.commands
        let deadline = ContinuousClock.now + .seconds(3)
        while setup.microphone != .authorized && ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(50))
        }
        XCTAssertEqual(setup.microphone, .authorized)
        XCTAssertEqual(fixture.commands, commands)
        setup.dismiss()
        let reads = fixture.microphoneReads
        try await Task.sleep(for: .milliseconds(1100))
        XCTAssertEqual(fixture.microphoneReads, reads)
        XCTAssertEqual(fixture.commands, commands)
    }

    @MainActor
    func testSetupWindowRendersUpgradeFailureAndReopensTheSameNativeWindow() async throws {
        _ = NSApplication.shared
        let fixture = Fixture()
        fixture.kind = "older_compatible"
        fixture.canRun = true
        fixture.completed = ["microphone", "accessibility", "hotkey"]
        let attempts = ModelAttempts()
        let engine = ParakeetEngine { _ in
            if await attempts.next() == 1 { throw CocoaError(.fileReadUnknown) }
            return { _ in "ready" }
        }
        let setup = fixture.makeLaunch(engine: engine)
        let controller = SetupWindow(setup: setup)
        defer { setup.dismiss(); withExtendedLifetime(controller) {} }

        await setup.launch()
        let window = try XCTUnwrap(NSApp.windows.first { $0.title == "Cantrip Setup" && $0.isVisible })
        let view = try XCTUnwrap(window.contentView)
        XCTAssertGreaterThan(view.bounds.height, 400)
        try await capture("upgrade", window: window)
        await setup.applyUpgrade()
        await setup.perform(.model)
        guard case .failed = setup.model else { return XCTFail("fixture should display a failure") }
        window.appearance = NSAppearance(named: .darkAqua)
        window.setContentSize(NSSize(width: 340, height: 410))
        try await capture("failure-dark-narrow", window: window, scrollToBottom: true)

        let escape = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
                                                    windowNumber: window.windowNumber, context: nil, characters: "\u{1b}",
                                                    charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53))
        window.sendEvent(escape)
        await Task.yield()
        XCTAssertFalse(window.isVisible)
        XCTAssertFalse(setup.isVisible)
        fixture.markCurrent()
        fixture.tap = .enabled(fixture.hotkey, overridden: false)
        fixture.accessibilityGranted = true
        fixture.microphoneGranted = true
        window.appearance = NSAppearance(named: .aqua)
        window.setContentSize(NSSize(width: 500, height: 590))
        await setup.openSetup()
        XCTAssertTrue(window.isVisible)
        XCTAssertEqual(NSApp.windows.filter { $0.title == "Cantrip Setup" && $0.isVisible }, [window])
        XCTAssertNil(setup.notice)
        XCTAssertEqual(setup.hotkeyState, .active(fixture.hotkey))
        try await capture("reopen", window: window)
        await setup.perform(.model)
        await setup.perform(.loginItem)
        XCTAssertTrue(setup.isReady)
        try await capture("ready", window: window)
    }

    @MainActor
    private func capture(_ name: String, window: NSWindow, scrollToBottom: Bool = false) async throws {
        try await captureWindowProof(name, window: window, directory: ProcessInfo.processInfo.environment["SETUP_WINDOW_PROOF_DIR"],
                                     scrollToBottom: scrollToBottom)
    }

    @MainActor
    func testRevokedTrustUsesNonpromptingHostProbeOnStartupAndRecovery() {
        var reads = 0
        let bridge = HostBridge(hostSockPath: "", audioSockPath: "", daemonSockPath: "",
                                recognitionEngine: ParakeetEngine(), accessibilityTrusted: { reads += 1; return false })
        defer { bridge.disableEventTap() }
        bridge.enableEventTap(daemonPID: getpid())
        XCTAssertFalse(bridge.hasEnabledHotkey("CTRL + SPACE", daemonPID: getpid()))
        bridge.recoverEventTap()
        XCTAssertEqual(reads, 3)
        XCTAssertFalse(bridge.hasEnabledHotkey("CTRL + SPACE", daemonPID: getpid()))
    }

    @MainActor
    func testFinderLaunchUsesLoginShellStateDirectoryForSetupAndServe() async throws {
        let files = FileManager.default
        let root = URL(fileURLWithPath: "/tmp/cantrip-\(UUID().uuidString)")
        let state = root.appendingPathComponent("state")
        let recordDir = state.appendingPathComponent("cantrip")
        try files.createDirectory(at: recordDir, withIntermediateDirectories: true)
        defer { try? files.removeItem(at: root) }
        let ids = ["config"] + Fixture.steps
        let record = try JSONSerialization.data(withJSONObject: [
            "kind": "current", "can_run": true, "next_step": "", "notify": false,
            "steps": ids.map { ["id": $0, "optional": false] },
            "outcomes": Dictionary(uniqueKeysWithValues: ids.map { ($0, "completed") }),
        ])
        try record.write(to: recordDir.appendingPathComponent("setup.json"), options: .atomic)
        let profile = root.appendingPathComponent("profile-state")
        try state.path.write(to: profile, atomically: true, encoding: .utf8)
        let cli = root.appendingPathComponent("cantrip")
        try """
            #!/bin/sh
            case "$*" in
              'setup --start --json'|'setup --status --json') /bin/cat "$XDG_STATE_HOME/cantrip/setup.json" ;;
              'status --json --no-health') printf '%s\\n' '{"hotkey":"CTRL + SPACE"}' ;;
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
        XCTAssertFalse(manager.setup.isVisible)
        XCTAssertNil(manager.setup.problem)
        let served = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            files.fileExists(atPath: state.appendingPathComponent("served").path)
        }, object: nil)
        await fulfillment(of: [served], timeout: 5)

        try root.appendingPathComponent("other-state").path.write(to: profile, atomically: true, encoding: .utf8)
        await manager.setup.openSetup()
        XCTAssertTrue(manager.setup.isVisible)
        XCTAssertNil(manager.setup.problem)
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
            XCTAssertEqual(service.status, .notRegistered)
            quits += 1
        }
        XCTAssertEqual(quits, 1)
    }
}

@MainActor
private final class LoginItemFixture: LoginItemService {
    var status: LoginItemStatus = .notRegistered
    var requiresApprovalOnRegister = false
    var failUnregister = false
    var registrations = 0

    func register() throws {
        registrations += 1
        status = requiresApprovalOnRegister ? .requiresApproval : .enabled
    }

    func openSettings() {}

    func unregister() throws {
        if failUnregister { throw CocoaError(.fileWriteUnknown) }
        status = .notRegistered
    }
}
