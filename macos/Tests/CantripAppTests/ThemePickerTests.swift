import XCTest
@testable import CantripApp

final class ThemePickerTests: XCTestCase {
    @MainActor
    func testCloseStopsAcquiredSessionAfterProoflessRefresh() async throws {
        let cli = PreviewCLI()
        let picker = cli.makePicker()
        picker.open(.panel)
        picker.preview(.start)
        try await waitUntil { cli.session != nil }
        cli.holdRefresh = true
        cli.prooflessRefresh = true
        picker.preview(.start)
        try await waitUntil { cli.releaseRefresh != nil }
        picker.close(.panel)
        cli.releaseRefresh?.resume()
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.last, cli.conditionalStop)
    }

    @MainActor
    func testClosingGalleryStopsPreviewWhilePanelWindowStaysOpen() async throws {
        let cli = PreviewCLI()
        let picker = cli.makePicker()
        picker.open(.window)
        picker.open(.gallery)
        picker.select("orbit")
        try await waitUntil { cli.session != nil }
        picker.close(.gallery)
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.last, cli.conditionalStop)
        picker.preview(.start) // The panel window can still start one.
        try await waitUntil { cli.session != nil }
        picker.close(.window)
        try await waitUntil { cli.session == nil }
    }

    @MainActor
    func testChoosingNoneStopsPreviewAndDoesNotStartAnother() async throws {
        let cli = PreviewCLI()
        let picker = cli.makePicker()
        picker.open(.panel)
        picker.select("orbit")
        try await waitUntil { cli.session != nil }
        picker.select("none")
        try await waitUntil { cli.session == nil && cli.saves.last == "none" && cli.saving == nil }
        try await Task.sleep(for: .milliseconds(100))
        XCTAssertEqual(cli.commands.filter { $0 == ["preview", "start"] }.count, 1)
    }

    @MainActor
    func testFailedConditionalStopReportsFailureAndRetriesOnNextClose() async throws {
        let cli = PreviewCLI()
        let picker = cli.makePicker()
        picker.open(.panel)
        picker.preview(.start)
        try await waitUntil { cli.session != nil }
        cli.rejectStop = true
        picker.close(.panel)
        try await waitUntil { cli.commands.last == cli.conditionalStop }
        XCTAssertEqual(cli.session, 70)
        XCTAssertTrue(cli.previewMessage?.contains("connection lost") == true)
        cli.rejectStop = false
        picker.open(.gallery)
        picker.close(.gallery)
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.suffix(2), [cli.conditionalStop, cli.conditionalStop])
    }

    @MainActor
    func testManualStopSurvivesCloseDuringSlowSaveOfCLIStartedSession() async throws {
        let cli = PreviewCLI()
        _ = await cli.run(["preview", "start"])
        let picker = cli.makePicker()
        picker.open(.gallery)
        cli.holdSave = true
        picker.select("orbit")
        defer { cli.releaseSave?.resume() }
        try await waitUntil { cli.releaseSave != nil }
        XCTAssertEqual(cli.session, 70)
        XCTAssertEqual(cli.commands.map(\.first), ["preview", "config"])
        picker.preview(.stop)
        picker.close(.gallery)
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.last, ["preview", "stop"])
        let releaseSave = cli.releaseSave
        cli.releaseSave = nil
        releaseSave?.resume()
        try await waitUntil { cli.saving == nil }
        XCTAssertEqual(cli.commands.count, 3)
    }

    @MainActor
    func testReselectingInFlightFlavorAfterReopenStartsPreviewWithoutAnotherSave() async throws {
        let cli = PreviewCLI()
        let picker = cli.makePicker()
        picker.open(.panel)
        cli.holdSave = true
        picker.select("orbit")
        defer { cli.releaseSave?.resume() }
        try await waitUntil { cli.releaseSave != nil }
        picker.close(.panel)
        picker.open(.gallery)
        picker.select("orbit")
        let releaseSave = cli.releaseSave
        cli.releaseSave = nil
        releaseSave?.resume()
        try await waitUntil { cli.session != nil && cli.saving == nil }
        XCTAssertEqual(cli.saves, ["orbit"])
        XCTAssertEqual(cli.commands.last, ["preview", "start"])
        XCTAssertEqual(cli.commands.count, 2)
        picker.close(.gallery)
        try await waitUntil { cli.session == nil }
    }

    @MainActor
    func testReselectingInFlightFlavorAfterStopStartsPreviewWithoutAnotherSave() async throws {
        let cli = PreviewCLI()
        cli.session = 70
        let picker = cli.makePicker()
        picker.open(.gallery)
        cli.holdSave = true
        picker.select("orbit")
        defer { cli.releaseSave?.resume() }
        try await waitUntil { cli.releaseSave != nil }
        picker.preview(.stop)
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.last, ["preview", "stop"])
        let releaseSave = cli.releaseSave
        cli.releaseSave = nil
        picker.select("orbit")
        releaseSave?.resume()
        try await waitUntil { cli.session != nil && cli.saving == nil }
        XCTAssertEqual(cli.commands, [["config", "set", "glow_style", "orbit", "--json"],
                                      ["preview", "stop"], ["preview", "start"]])
        picker.close(.gallery)
        try await waitUntil { cli.session == nil }
    }

    @MainActor
    func testSelectionDoesNotPreviewReplacementFlavorAfterDelayedStop() async throws {
        let cli = PreviewCLI()
        cli.session = 70
        let picker = cli.makePicker()
        picker.open(.gallery)
        cli.holdFailingStop = true
        picker.preview(.stop)
        defer { cli.releaseStop?.resume() }
        try await waitUntil { cli.releaseStop != nil }
        picker.select("orbit")
        try await waitUntil { cli.saving == nil }
        XCTAssertEqual(cli.liveID, "orbit")
        cli.liveID = "prism"
        let releaseStop = cli.releaseStop
        cli.releaseStop = nil
        releaseStop?.resume()
        try await waitUntil { cli.selectionMessage != nil || cli.commands.last == ["preview", "start"] }
        XCTAssertEqual(cli.commands, [["preview", "stop"], ["config", "set", "glow_style", "orbit", "--json"]])
        XCTAssertTrue(cli.selectionMessage?.contains("orbit") == true)
        XCTAssertTrue(cli.selectionMessage?.contains("prism") == true)
    }

    @MainActor
    func testManualStopRetryDuringFailedStopSurvivesCloseOfCLIStartedSession() async throws {
        let cli = PreviewCLI()
        _ = await cli.run(["preview", "start"])
        let picker = cli.makePicker()
        picker.open(.gallery)
        cli.holdFailingStop = true
        picker.preview(.stop)
        defer { cli.releaseStop?.resume() }
        try await waitUntil { cli.releaseStop != nil }
        picker.preview(.stop)
        picker.close(.gallery)
        let releaseStop = cli.releaseStop
        cli.releaseStop = nil
        releaseStop?.resume()
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands, [["preview", "start"], ["preview", "stop"], ["preview", "stop"]])
    }

    @MainActor
    func testManualStopSurvivesCloseDuringRefreshOfCLIStartedSession() async throws {
        let cli = PreviewCLI()
        _ = await cli.run(["preview", "start"])
        let picker = cli.makePicker()
        picker.open(.panel)
        cli.holdRefresh = true
        picker.preview(.start)
        try await waitUntil { cli.releaseRefresh != nil }
        picker.preview(.stop)
        picker.close(.panel)
        cli.releaseRefresh?.resume()
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.last, ["preview", "stop"])
    }

    @MainActor
    func testSuccessfulReloadWithHotkeyWarningStillPreviewsVerifiedFlavor() async throws {
        let cli = PreviewCLI()
        cli.bindingWarning = true
        let picker = cli.makePicker()
        picker.open(.gallery)
        picker.select("orbit")
        try await waitUntil { cli.saving == nil }
        XCTAssertTrue(cli.warningMessage?.contains("hotkey binding") == true)
        XCTAssertNil(cli.selectionMessage)
        try await waitUntil { cli.session != nil }
        XCTAssertEqual(cli.liveID, "orbit")
        picker.close(.gallery)
        try await waitUntil { cli.session == nil }
        XCTAssertEqual(cli.commands.last, cli.conditionalStop)
    }

    @MainActor
    func testRepeatedLatestSelectionCoalescesWithoutDroppingAnInterveningChoice() async throws {
        let cli = PreviewCLI()
        let picker = cli.makePicker()
        picker.open(.panel)
        cli.holdSave = true
        picker.select("orbit")
        try await waitUntil { cli.releaseSave != nil }
        picker.select("orbit")
        cli.releaseSave?.resume()
        try await waitUntil { cli.saving == nil }
        XCTAssertEqual(cli.saves, ["orbit"])

        cli.holdSave = true
        cli.releaseSave = nil
        picker.select("prism")
        try await waitUntil { cli.releaseSave != nil }
        picker.select("orbit")
        picker.select("prism")
        picker.select("prism")
        cli.releaseSave?.resume()
        try await waitUntil { cli.saving == nil }
        XCTAssertEqual(Array(cli.saves.suffix(2)), ["prism", "prism"])
        picker.close(.panel)
        try await waitUntil { cli.session == nil }
    }

    @MainActor
    private func waitUntil(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + .seconds(20)
        while !condition(), ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        if !condition() { throw WaitTimeout() }
    }

    private struct WaitTimeout: Error {}
}

@MainActor
private final class PreviewCLI {
    let conditionalStop = ["preview", "stop", "--if-session", "fixture", "70"]
    var commands: [[String]] = []
    var saves: [String] { commands.filter { $0.first == "config" }.map { $0[3] } }
    var session: UInt64?
    var liveID: String?
    var holdRefresh = false
    var prooflessRefresh = false
    var holdSave = false
    var rejectStop = false
    var holdFailingStop = false
    var bindingWarning = false
    var releaseRefresh: CheckedContinuation<Void, Never>?
    var releaseSave: CheckedContinuation<Void, Never>?
    var releaseStop: CheckedContinuation<Void, Never>?
    var saving: String?
    var selectionMessage: String?
    var warningMessage: String?
    var previewMessage: String?

    func makePicker() -> ThemePickerCommands {
        ThemePickerCommands(run: run, usesVersionedSelection: { true }, liveID: { self.liveID }, canPreview: { true },
            selectionSaved: { _ in }, reportSaving: { self.saving = $0 },
            reportSelection: { self.selectionMessage = $0 }, reportWarning: { self.warningMessage = $0 },
            reportPreview: { self.previewMessage = $0 })
    }

    func run(_ args: [String]) async -> CantripCLI.Result {
        func reply(_ json: String = "{}", error: String? = nil) -> CantripCLI.Result {
            .init(output: Data(json.utf8), error: error, diagnostic: error ?? "")
        }
        commands.append(args)
        if args.first == "config" {
            if holdSave {
                holdSave = false
                await withCheckedContinuation { releaseSave = $0 }
            }
            liveID = args[3]
            return bindingWarning ? reply(#"{"saved":true,"reloaded":true,"error":"hotkey binding is not active"}"#,
                error: "hotkey binding is not active") : reply(#"{"saved":true,"reloaded":true}"#)
        }
        if args == ["preview", "start"] {
            let acquired = session == nil
            session = 70
            if !acquired && holdRefresh {
                holdRefresh = false
                await withCheckedContinuation { releaseRefresh = $0 }
                if prooflessRefresh { return reply() }
            }
            return reply("{\"preview_session\":{\"daemon_id\":\"fixture\",\"session\":70,\"acquired\":\(acquired)}}")
        }
        if args == ["preview", "stop"], holdFailingStop {
            holdFailingStop = false
            await withCheckedContinuation { releaseStop = $0 }
            return reply(error: "connection lost")
        }
        if args == conditionalStop && rejectStop { return reply(error: "connection lost") }
        if args == ["preview", "stop"] || args == conditionalStop { session = nil }
        return reply()
    }
}
