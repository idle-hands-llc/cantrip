import XCTest
@testable import CantripApp

final class ThemePickerCatalogTests: XCTestCase {
    @MainActor
    func testPendingCustomThumbnailIsRecheckedWithoutNewRenderConsent() async throws {
        let cli = CatalogCLI()
        cli.status = .pending
        let picker = ThemePickerCatalog(run: cli.run)
        picker.open(.gallery)
        defer { picker.close(.gallery) }
        try await waitUntil { status(picker) == .pending }
        XCTAssertTrue(picker.customRenderRequests.isEmpty)
        cli.status = .ready
        cli.builtinUnchecked = true
        try await waitUntil { status(picker) == .ready }
        XCTAssertTrue(cli.commands.allSatisfy { $0 == ["theme", "list", "--json"] })
    }

    @MainActor
    func testPendingCustomRevisionIsRecheckedAfterHandoffOnFifthPassiveRefresh() async throws {
        let cli = CatalogCLI()
        cli.status = .pending
        let picker = ThemePickerCatalog(run: cli.run)
        picker.open(.gallery)
        defer { picker.close(.gallery) }
        let list = ["theme", "list", "--json"]
        // Keep the first revision pending through the initial listing and four passive checks.
        for count in 1...5 {
            try await waitUntil { cli.commands.filter { $0 == list }.count >= count && status(picker) == .pending }
        }
        let nextRevision = String(repeating: "b", count: 64)
        cli.revision = nextRevision
        try await waitUntil { picker.catalog?.customStyles.first?.thumbnail?.reference.revision == nextRevision }
        XCTAssertEqual(status(picker), .pending)
        XCTAssertTrue(picker.customRenderRequests.isEmpty)
        cli.status = .ready
        try await waitUntil { status(picker) == .ready }
        XCTAssertTrue(cli.commands.allSatisfy { $0 == list })
    }

    @MainActor
    func testReopenedPickerFindsCustomCompletionThatLandedBeforeItsCatalog() async throws {
        let cli = CatalogCLI()
        let picker = ThemePickerCatalog(run: cli.run)
        picker.open(.gallery)
        try await waitUntil { !picker.customRenderRequests.isEmpty }
        picker.renderCustom(picker.customRenderRequests)
        try await waitUntil { cli.releaseRender != nil }
        picker.close(.gallery)
        cli.status = .pending
        cli.holdList = true
        picker.open(.gallery)
        defer { picker.close(.gallery) }
        try await waitUntil { cli.releaseList != nil }
        cli.status = .ready
        cli.releaseRender?.resume()
        try await waitUntil { cli.renderFinished }
        cli.releaseList?.resume()
        try await waitUntil { status(picker) == .pending }
        try await waitUntil { status(picker) == .ready }
        XCTAssertEqual(cli.commands.filter { $0.contains("--allow-custom") }.count, 1)
    }

    @MainActor
    func testFreshCatalogReplacesPreRequestDiagnosticForSameRevision() async throws {
        let cli = CatalogCLI()
        cli.renderStatus = .unavailableRenderer
        let picker = ThemePickerCatalog(run: cli.run)
        picker.open(.gallery)
        defer { picker.close(.gallery) }
        try await waitUntil { !picker.customRenderRequests.isEmpty }
        picker.renderCustom(picker.customRenderRequests)
        try await waitUntil { cli.releaseRender != nil }
        cli.releaseRender?.resume()
        try await waitUntil { status(picker) == .unavailableRenderer }
        cli.status = .failedCheck
        picker.refresh()
        try await waitUntil { !picker.isLoading }
        XCTAssertEqual(status(picker), .failedCheck)
    }

    @MainActor
    func testRefreshKeepsRenderCompletionReceivedAfterRequest() async throws {
        let cli = CatalogCLI()
        let picker = ThemePickerCatalog(run: cli.run)
        picker.open(.gallery)
        defer { picker.close(.gallery) }
        try await waitUntil { !picker.customRenderRequests.isEmpty }
        picker.renderCustom(picker.customRenderRequests)
        try await waitUntil { cli.releaseRender != nil }
        cli.holdList = true
        picker.refresh()
        try await waitUntil { cli.releaseList != nil }
        cli.releaseRender?.resume()
        try await waitUntil { status(picker) == .ready }
        cli.releaseList?.resume()
        try await waitUntil { !picker.isLoading }
        XCTAssertEqual(status(picker), .ready)
    }

    @MainActor
    func testChangesDuringCatalogRequestCoalesceIntoOneNewSnapshot() async throws {
        let cli = CatalogCLI()
        cli.holdList = true
        let picker = ThemePickerCatalog(run: cli.run)
        picker.open(.panel)
        defer { picker.close(.panel) }
        try await waitUntil { cli.releaseList != nil }
        cli.configured = "orbit"
        picker.refresh(afterChange: true)
        cli.configured = "prism"
        picker.refresh(afterChange: true)
        cli.releaseList?.resume()
        try await waitUntil { !picker.isLoading }
        XCTAssertEqual(picker.catalog?.configuredStyle, "prism")
        XCTAssertEqual(picker.catalog?.shortList, ["prism"])
        XCTAssertEqual(cli.commands, Array(repeating: ["theme", "list", "--json"], count: 2))
    }

    @MainActor
    private func status(_ picker: ThemePickerCatalog) -> ThemeThumbnail.Status? {
        picker.catalog?.customStyles.first.flatMap { picker.thumbnail(for: $0)?.status }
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
private final class CatalogCLI {
    var commands: [[String]] = []
    var status = ThemeThumbnail.Status.unchecked
    var revision = String(repeating: "a", count: 64)
    var renderStatus = ThemeThumbnail.Status.ready
    var builtinUnchecked = false
    var configured = "horizon"
    var holdList = false
    var renderFinished = false
    var releaseList: CheckedContinuation<Void, Never>?
    var releaseRender: CheckedContinuation<Void, Never>?

    func run(_ args: [String]) async -> CantripCLI.Result {
        func thumbnail(_ status: ThemeThumbnail.Status, id: String = "custom/orbit") -> [String: Any] {
            ["version": 1, "id": id, "revision": revision,
             "status": status.rawValue, "path": "/fixture/orbit.png"]
        }
        commands.append(args)
        let response: [String: Any]
        if args[1] == "list" {
            let builtins = builtinUnchecked ? [["id": "orbit", "name": "Orbit", "thumbnail": thumbnail(.unchecked, id: "orbit")]] : []
            response = ["configured_style": configured, "short_list": [configured], "builtin_styles": builtins,
                        "custom_styles": [["id": "custom/orbit", "name": "Orbit", "thumbnail": thumbnail(status)]]]
            if holdList {
                holdList = false
                await withCheckedContinuation { releaseList = $0 }
            }
        } else if args.contains("--allow-custom") {
            await withCheckedContinuation { releaseRender = $0 }
            renderFinished = true
            response = thumbnail(renderStatus)
        } else {
            response = thumbnail(.unavailableRenderer, id: "orbit")
        }
        return .init(output: try! JSONSerialization.data(withJSONObject: response), error: nil, diagnostic: "")
    }
}
