import AppKit
import SwiftUI
import Vision
import XCTest
@testable import CantripApp

final class ThemeGalleryTests: XCTestCase {
    @MainActor
    func testReturnOpensReusableGalleryAndEscapeClosesIt() async throws {
        _ = NSApplication.shared
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let manager = try await fixtureManager(root: root)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        try writeCatalog(root: root, mode: "normal")
        let gallery = ThemeGalleryWindow(manager: manager)
        let panel = host(PanelView(manager: manager, picker: manager.pickerCatalog, openSetup: {}, openGallery: { gallery.show() }),
                         size: NSSize(width: 368, height: 600))
        defer { panel.close(); withExtendedLifetime(gallery) {} }
        panel.appearance = NSAppearance(named: .aqua)
        NSApp.activate()
        panel.makeKeyAndOrderFront(nil)
        try await waitUntil { manager.pickerCatalog.catalog != nil }
        try await capture("menu-light-same-name-custom", window: panel)
        panel.appearance = NSAppearance(named: .darkAqua)
        try await capture("menu-dark", window: panel)
        panel.appearance = NSAppearance(named: .aqua)
        try sendKey("\r", code: 36, window: panel)
        try await waitUntil { self.visibleGallery != nil }
        let window = try XCTUnwrap(visibleGallery)
        window.appearance = NSAppearance(named: .aqua)
        panel.orderOut(nil)
        manager.closePicker(.panel)
        XCTAssertTrue(window.isVisible)
        try await capture("gallery-light", window: window)
        window.appearance = NSAppearance(named: .darkAqua)
        try await capture("gallery-dark", window: window)
        try sendKey("\u{1b}", code: 53, window: window)
        XCTAssertFalse(window.isVisible)
        XCTAssertNil(manager.pickerCatalog.catalog)
        gallery.show()
        XCTAssertIdentical(visibleGallery, window)
        window.close()
    }

    @MainActor
    func testPanelWindowStaysOpenBehindTheGallery() async throws {
        _ = NSApplication.shared
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let manager = try await fixtureManager(root: root)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        try writeCatalog(root: root, mode: "normal")
        let gallery = ThemeGalleryWindow(manager: manager)
        let controller = PanelWindow(manager: manager, openSetup: {}, openGallery: { gallery.show() })
        defer { withExtendedLifetime((gallery, controller)) {} }
        controller.show()
        let window = try XCTUnwrap(NSApp.windows.first { $0.title == "Cantrip" && $0.isVisible })
        try await waitUntil { manager.pickerCatalog.catalog != nil }
        // Short contents get a short window instead of blank space.
        try await waitUntil { (300..<500).contains(window.contentView?.bounds.height ?? 0) }
        let screen = try XCTUnwrap(NSScreen.main?.visibleFrame)
        XCTAssertTrue(screen.contains(window.frame), "\(window.frame) is not on screen \(screen)")
        window.appearance = NSAppearance(named: .aqua)
        try await capture("panel-window-light", window: window)
        window.appearance = NSAppearance(named: .darkAqua)
        try await capture("panel-window-dark", window: window)
        try sendKey("\r", code: 36, window: window)
        try await waitUntil { self.visibleGallery != nil }
        visibleGallery?.close()
        XCTAssertTrue(window.isVisible)
        XCTAssertNotNil(manager.pickerCatalog.catalog)
        window.close()
        XCTAssertNil(manager.pickerCatalog.catalog)
    }

    @MainActor
    func testPanelGrowsToShowAnErrorWithoutScrolling() async throws {
        _ = NSApplication.shared
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let manager = try await fixtureManager(root: root)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        try writeCatalog(root: root, mode: "normal")
        let controller = PanelWindow(manager: manager, openSetup: {}, openGallery: {})
        defer { withExtendedLifetime(controller) {} }
        controller.show()
        let window = try XCTUnwrap(NSApp.windows.first { $0.title == "Cantrip" && $0.isVisible })
        defer { window.close() }
        try await waitUntil { manager.pickerCatalog.catalog != nil }
        let empty = try await settledFrame(window)
        manager.state.last_text = "The quick brown fox jumps over the lazy dog, then stops to check that all three lines of this transcript fit."
        try await waitUntil { window.frame.height > empty.height + 30 }
        let before = try await settledFrame(window)
        window.appearance = NSAppearance(named: .aqua)
        try await capture("panel-no-error-light", window: window)

        manager.cliError = "Automatic delivery: destination changed. Run cantrip copy for the full text. "
            + String(repeating: "Cantrip could not save the recording. ", count: 6)
        try await waitUntil { window.frame.height > before.height + 60 }
        _ = try await settledFrame(window)
        let scroll = try XCTUnwrap(scrollView(in: XCTUnwrap(window.contentView)))
        XCTAssertLessThanOrEqual(try XCTUnwrap(scroll.documentView).frame.height, scroll.contentView.bounds.height + 1,
                                 "the error made the panel scroll")
        XCTAssertEqual(window.frame.maxY, before.maxY, accuracy: 1, "the panel's top edge moved")
        try await capture("panel-error-light", window: window)
        window.appearance = NSAppearance(named: .darkAqua)
        try await capture("panel-error-dark", window: window)
        manager.cliError = ""
        try await waitUntil { abs(window.frame.height - before.height) <= 1 }
    }

    @MainActor
    func testGalleryRendersLoadingEmptyAndLongDiagnosticsAtMinimumWidth() async throws {
        _ = NSApplication.shared
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let manager = try await fixtureManager(root: root)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        try writeCatalog(root: root, mode: "empty")
        let gate = root.appendingPathComponent("wait-for-catalog")
        try Data().write(to: gate)
        defer { try? FileManager.default.removeItem(at: gate) }
        let gallery = ThemeGalleryWindow(manager: manager)
        gallery.show()
        let window = try XCTUnwrap(visibleGallery)
        defer { window.close(); withExtendedLifetime(gallery) {} }
        XCTAssertTrue(manager.pickerCatalog.isLoading)
        try await capture("gallery-loading", window: window)
        try FileManager.default.removeItem(at: gate)
        try await waitUntil { !manager.pickerCatalog.isLoading }
        XCTAssertEqual(manager.pickerCatalog.catalog?.rows.count, 0)
        try await capture("gallery-empty", window: window)

        try writeCatalog(root: root, mode: "failure")
        manager.pickerCatalog.refresh()
        try await waitUntil { manager.pickerCatalog.catalog?.missingConfiguredStyle != nil }
        window.appearance = NSAppearance(named: .darkAqua)
        window.setContentSize(NSSize(width: 320, height: 410))
        try await capture("gallery-dark-narrow", window: window)
        try await scrollCatalogToBottom(window)
        let saveGate = root.appendingPathComponent("wait-for-save")
        try Data().write(to: saveGate)
        defer { try? FileManager.default.removeItem(at: saveGate) }
        // Center of the last tile's still at the bottom of this 320×410 fixture.
        try click(NSPoint(x: 80, y: 190), window: window)
        try await waitUntil { manager.savingFlavor == "custom/widest-unbroken-label-012345678" }
        try await Task.sleep(for: .milliseconds(250))
        let savingText = try galleryFooterText(window)
        XCTAssertTrue(savingText.contains("Saving"), savingText)
        try await capture("gallery-dark-narrow-last-row-saving", window: window)
        try FileManager.default.removeItem(at: saveGate)
        try await waitUntil { manager.themeSelectionError != nil }
        try await Task.sleep(for: .milliseconds(250))
        let footer = try galleryFooterText(window)
        XCTAssertTrue(footer.contains("Could not save"), footer)
        XCTAssertTrue(footer.contains("Close"), footer)
        try await capture("gallery-dark-narrow-last-row-save-failure", window: window)
    }

    @MainActor
    func testSetupOnlyPanelDoesNotLoadCatalogUntilPickerAppears() async throws {
        _ = NSApplication.shared
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        let manager = try await fixtureManager(root: root)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        manager.startupSucceeded = false
        try writeCatalog(root: root, mode: "normal")
        let panel = host(PanelView(manager: manager, picker: manager.pickerCatalog, openSetup: {}, openGallery: {}),
                         size: NSSize(width: 368, height: 600))
        defer { panel.close() }
        panel.makeKeyAndOrderFront(nil)
        manager.openPanel()
        XCTAssertNil(manager.pickerCatalog.catalog)
        XCTAssertFalse(manager.pickerCatalog.isLoading)
        manager.startupSucceeded = true
        try await waitUntil { manager.pickerCatalog.catalog != nil }
        XCTAssertEqual(try String(contentsOf: root.appendingPathComponent("catalog-requests"), encoding: .utf8), "list\n")
    }

    @MainActor
    func testVerifiedExternalStyleChangeRefreshesConfiguredSelectionAndShortList() async throws {
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        try writeCatalog(root: root, mode: "normal")
        let manager = try await fixtureManager(root: root, startFixtureDaemon: true)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        manager.openPanel()
        defer { manager.closePicker(.panel) }
        try await waitUntil { manager.pickerCatalog.catalog?.configuredStyle == "horizon" }
        try updateCatalog(root: root) {
            $0["configured_style"] = "orbit"
            $0["short_list"] = ["orbit", "horizon"]
        }
        try writeLiveStyle("orbit", manager: manager)
        manager.reloadState()
        try await waitUntil { manager.pickerCatalog.catalog?.configuredStyle == "orbit" }
        XCTAssertEqual(manager.liveFlavorID, "orbit")
        XCTAssertEqual(manager.pickerCatalog.catalog?.shortList?.first, "orbit")
    }

    @MainActor
    func testLegacyCatalogReportsMissingLiveCustomOnlyWhenDiscoverySucceeded() async throws {
        let root = try fixtureRoot()
        defer { try? FileManager.default.removeItem(at: root) }
        try writeCatalog(root: root, mode: "normal")
        try updateCatalog(root: root) { $0.removeValue(forKey: "configured_style") }
        let manager = try await fixtureManager(root: root, startFixtureDaemon: true)
        defer { manager.setup.dismiss(); manager.stopAllSync() }
        manager.openPanel()
        defer { manager.closePicker(.panel) }
        try writeLiveStyle("custom/missing", manager: manager)
        manager.reloadState()
        let picker = manager.pickerCatalog
        try await waitUntil { picker.catalog != nil && !picker.isLoading }
        XCTAssertEqual(picker.catalog?.missingFlavor(legacyCurrent: manager.liveFlavorID), "custom/missing")
        XCTAssertNil(picker.catalog?.missingFlavor(legacyCurrent: "custom/orbit"))
        try updateCatalog(root: root) { $0["discovery_error"] = "Custom themes could not be listed" }
        picker.refresh()
        try await waitUntil { picker.catalog?.discoveryError != nil }
        XCTAssertNil(picker.catalog?.missingFlavor(legacyCurrent: manager.liveFlavorID))
        try FileManager.default.removeItem(at: root.appendingPathComponent("catalog.json"))
        picker.refresh()
        try await waitUntil { picker.error != nil }
        XCTAssertNil(picker.catalog?.missingFlavor(legacyCurrent: manager.liveFlavorID))
    }

    @MainActor
    private var visibleGallery: NSWindow? {
        NSApp.windows.first { $0.title == "Glow Flavor Gallery" && $0.isVisible }
    }

    private func fixtureRoot() throws -> URL {
        let root = URL(fileURLWithPath: "/tmp/gallery-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        return root
    }

    @MainActor
    private func fixtureManager(root: URL, startFixtureDaemon: Bool = false) async throws -> DaemonManager {
        let cli = root.appendingPathComponent("cantrip-fixture")
        if startFixtureDaemon {
            let ids = ["config"] + SetupLaunch.Step.allCases.map(\.rawValue)
            let status: [String: Any] = ["kind": "current", "can_run": true, "next_step": "", "notify": false,
                "steps": ids.map { ["id": $0, "optional": false] },
                "outcomes": Dictionary(uniqueKeysWithValues: ids.map { ($0, "completed") })]
            try JSONSerialization.data(withJSONObject: status).write(to: root.appendingPathComponent("setup.json"))
        }
        try """
            #!/bin/sh
            case "$*" in
              'setup --start --json') exec /bin/cat "$HOME/setup.json" ;;
              'status --json'*)
                [ -f "$CANTRIP_STATE_FILE" ] || exit 1
                printf '{"state":'; /bin/cat "$CANTRIP_STATE_FILE"; printf '}\\n' ;;
              serve)
                [ -f "$HOME/setup.json" ] || exit 1
                printf '{"pid":%s,"phase":"idle","glow_style":"horizon"}\\n' "$$" > "$CANTRIP_STATE_FILE"
                exec /bin/sleep 120 ;;
              'theme list --json')
                echo list >> "$HOME/catalog-requests"
                while [ -e "$HOME/wait-for-catalog" ]; do /bin/sleep 0.1; done
                exec /bin/cat "$HOME/catalog.json" ;;
              'config set glow_style custom/'*)
                while [ -e "$HOME/wait-for-save" ]; do /bin/sleep 0.1; done
                printf '%s\\n' '{"saved":false,"reloaded":false,"error":"Shader check failed. Fix the source and try again."}'
                exit 1 ;;
              *) exit 1 ;;
            esac
            """.write(to: cli, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: cli.path)
        let manager = DaemonManager(processEnvironment: ["HOME": root.path, "XDG_RUNTIME_DIR": root.path,
            "XDG_CACHE_HOME": root.appendingPathComponent("cache").path, "XDG_CONFIG_HOME": root.appendingPathComponent("config").path,
            "XDG_STATE_HOME": root.appendingPathComponent("state").path, "CANTRIP_CONFIG": root.appendingPathComponent("config.toml").path],
                                    loginShellEnvironment: { [:] }, cliBinary: cli.path, engine: ParakeetEngine { _ in { _ in "ready" } })
        await manager.setup.launch()
        if startFixtureDaemon {
            do { try await waitUntil { manager.liveFlavorID == "horizon" } }
            catch { manager.stopAllSync(); throw error }
        } else {
            manager.startupSucceeded = true
            manager.daemonRunning = true
            manager.state.phase = "idle"
        }
        return manager
    }

    @MainActor
    private func writeLiveStyle(_ style: String, manager: DaemonManager) throws {
        let state = try JSONSerialization.data(withJSONObject: ["pid": manager.state.pid, "phase": "idle", "glow_style": style])
        try state.write(to: URL(fileURLWithPath: manager.stateFilePath), options: .atomic)
    }

    private func updateCatalog(root: URL, _ update: (inout [String: Any]) -> Void) throws {
        let path = root.appendingPathComponent("catalog.json")
        var catalog = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
        update(&catalog)
        try JSONSerialization.data(withJSONObject: catalog).write(to: path, options: .atomic)
    }

    private func writeCatalog(root: URL, mode: String) throws {
        let revision = String(repeating: "a", count: 64)
        let art = try ProcessInfo.processInfo.environment["THEME_GALLERY_PROOF_CATALOG"].map { path in
            try JSONDecoder().decode(ThemeCatalog.self, from: Data(contentsOf: URL(fileURLWithPath: path)))
        }
        func row(_ id: String, _ name: String, _ status: String, _ diagnostic: String? = nil) -> [String: Any] {
            var thumbnail: [String: Any] = ["version": 1, "id": id, "revision": revision, "status": status]
            if let diagnostic { thumbnail["diagnostic"] = diagnostic }
            if status == "ready", let still = art?.rows.first(where: { $0.id == id })?.thumbnail {
                thumbnail["path"] = still.imageURL?.path
                thumbnail["revision"] = still.reference.revision
            }
            return ["id": id, "name": name, "thumbnail": thumbnail]
        }
        let builtinRows = ThemeCatalog.fallback.builtinStyles
        if mode == "normal", let art {
            let ids = builtinRows.map(\.id) + ["custom/orbit"]
            let paths = try ids.map { id in
                try XCTUnwrap(art.rows.first(where: { $0.id == id })?.thumbnail?.imageURL?.path, id)
            }
            XCTAssertEqual(Set(paths).count, ids.count)
        }
        let builtins = builtinRows.map { fixture in
            row(fixture.id, fixture.name, mode == "normal" ? "ready" : "unavailable_renderer")
        }
        let broken = row("custom/widest-unbroken-label-012345678", "Long unbroken flavor name: LongUnbrokenAuthorLabelForAccessibility",
                         "failed_check", "Native shader rejected this source. Open themes/custom.frag, fix the reported syntax error, then render custom thumbnails again.")
        let shown = mode == "empty" ? [] : (mode == "failure" ? Array(builtins.prefix(4)) : builtins)
        let custom = mode == "empty" ? [] : (mode == "normal" ? [row("custom/orbit", "Orbit", "ready")] : [broken])
        var shortList = shown.prefix(7).compactMap { $0["id"] as? String }
        if mode == "normal" { shortList.insert("custom/orbit", at: 2); shortList.removeLast(); shortList.append("none") }
        let off = mode == "normal" ? [["id": "none", "name": "None"]] : []
        var result: [String: Any] = ["builtin_styles": shown + off, "custom_styles": custom,
            "short_list": shortList, "configured_style": mode == "normal" ? "horizon" : ""]
        if mode == "failure" {
            result["configured_style"] = "custom/missing"
            result["missing_configured_style"] = "custom/missing"
            result["configuration_error"] = "Check your configuration file, then refresh the catalog."
        }
        try JSONSerialization.data(withJSONObject: result).write(to: root.appendingPathComponent("catalog.json"), options: .atomic)
    }

    @MainActor
    private func host<Content: View>(_ content: Content, size: NSSize) -> NSWindow {
        let window = NSWindow(contentRect: NSRect(origin: .zero, size: size), styleMask: [.titled, .closable], backing: .buffered, defer: false)
        let host = NSHostingController(rootView: content)
        host.sizingOptions = []
        window.contentViewController = host
        window.setContentSize(size)
        window.isReleasedWhenClosed = false
        window.center()
        return window
    }

    @MainActor
    private func click(_ point: NSPoint, window: NSWindow) throws {
        for type: NSEvent.EventType in [.leftMouseDown, .leftMouseUp] {
            let event = try XCTUnwrap(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [], timestamp: 0,
                windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
            window.sendEvent(event)
        }
    }

    @MainActor
    private func galleryFooterText(_ window: NSWindow) throws -> String {
        let view = try XCTUnwrap(window.contentView)
        view.layoutSubtreeIfNeeded()
        var footer = view.bounds
        footer.size.height = 125
        if view.isFlipped { footer.origin.y = view.bounds.maxY - footer.height }
        let bitmap = try XCTUnwrap(view.bitmapImageRepForCachingDisplay(in: footer))
        view.cacheDisplay(in: footer, to: bitmap)
        let request = VNRecognizeTextRequest()
        try VNImageRequestHandler(cgImage: try XCTUnwrap(bitmap.cgImage)).perform([request])
        return (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }.joined(separator: " ")
    }

    @MainActor
    private func sendKey(_ characters: String, code: UInt16, window: NSWindow) throws {
        let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
              windowNumber: window.windowNumber, context: nil, characters: characters,
              charactersIgnoringModifiers: characters, isARepeat: false, keyCode: code))
        window.sendEvent(event)
    }

    @MainActor
    private func waitUntil(file: StaticString = #filePath, line: UInt = #line, _ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + .seconds(30)
        while !condition(), ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(25)) }
        _ = try XCTUnwrap(condition() ? true : nil, "Timed out waiting for the picker", file: file, line: line)
    }

    /// The window's frame once it has kept one size for 20 checks in a row.
    @MainActor
    private func settledFrame(_ window: NSWindow) async throws -> NSRect {
        var last = window.frame
        var same = 0
        try await waitUntil {
            same = window.frame == last ? same + 1 : 0
            last = window.frame
            return same >= 20
        }
        return last
    }

    @MainActor
    private func capture(_ name: String, window: NSWindow, bottom: Bool = false) async throws {
        try await captureWindowProof(name, window: window, directory: ProcessInfo.processInfo.environment["THEME_GALLERY_PROOF_DIR"],
                                     scrollToBottom: bottom)
    }
}

extension XCTestCase {
    @MainActor
    func captureWindowProof(_ name: String, window: NSWindow, directory: String?, scrollToBottom: Bool) async throws {
        guard let directory else { return }
        try await Task.sleep(for: .milliseconds(300))
        if scrollToBottom { try await scrollCatalogToBottom(window) }
        let view = try XCTUnwrap(window.contentView)
        view.layoutSubtreeIfNeeded()
        let bitmap = try XCTUnwrap(view.bitmapImageRepForCachingDisplay(in: view.bounds))
        view.cacheDisplay(in: view.bounds, to: bitmap)
        let content = NSImage(size: view.bounds.size)
        content.addRepresentation(bitmap)
        let canvas = NSImage(size: view.bounds.size, flipped: false) { rect in
            window.effectiveAppearance.performAsCurrentDrawingAppearance {
                NSColor.windowBackgroundColor.setFill()
                rect.fill(using: .copy)
                content.draw(in: rect, from: .zero, operation: .sourceOver, fraction: 1)
            }
            return true
        }
        let image = try XCTUnwrap(NSBitmapImageRep(data: XCTUnwrap(canvas.tiffRepresentation)))
        try XCTUnwrap(image.representation(using: .png, properties: [:]))
            .write(to: URL(fileURLWithPath: directory).appendingPathComponent(name + ".png"))
    }

    @MainActor
    func scrollCatalogToBottom(_ window: NSWindow) async throws {
        let view = try XCTUnwrap(window.contentView)
        view.layoutSubtreeIfNeeded()
        let scroll = try XCTUnwrap(scrollView(in: view))
        let document = try XCTUnwrap(scroll.documentView)
        let bottom = document.isFlipped ? max(0, document.bounds.height - scroll.contentView.bounds.height) : 0
        scroll.contentView.scroll(to: NSPoint(x: 0, y: bottom))
        scroll.reflectScrolledClipView(scroll.contentView)
        try await Task.sleep(for: .milliseconds(250))
    }

    func scrollView(in view: NSView) -> NSScrollView? {
        (view as? NSScrollView) ?? view.subviews.lazy.compactMap { self.scrollView(in: $0) }.first
    }
}
