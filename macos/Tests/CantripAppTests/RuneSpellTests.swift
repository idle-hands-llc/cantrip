import AppKit
import XCTest
@testable import CantripApp

final class RuneSpellTests: XCTestCase {
    private final class FlippedView: NSView {
        override var isFlipped: Bool { true }
    }

    /// AppKit turns layers over inside a flipped view, such as the menu bar's button.
    @MainActor
    func testTheRuneStandsUprightInsideFlippedAndOrdinaryViews() throws {
        let frame = NSRect(x: 0, y: 0, width: 40, height: 24)
        for parent in [NSView(frame: frame), FlippedView(frame: frame), NSButton(frame: frame)] {
            let (window, root, spell) = host(in: parent)
            let layer = try XCTUnwrap(root.layer)
            let top = spell.stage.convert(CGPoint(x: 10, y: 0), to: layer)
            let bottom = spell.stage.convert(CGPoint(x: 10, y: 16), to: layer)
            XCTAssertGreaterThan(top.y, bottom.y, "upside down in \(type(of: parent))")
            window.close()
        }
    }

    /// An animation left running would redraw the menu bar all day.
    @MainActor
    func testTheRuneStopsChangingWhenDictationEnds() throws {
        try XCTSkipIf(NSWorkspace.shared.accessibilityDisplayShouldReduceMotion, "Reduce Motion is on")
        let (window, _, spell) = host(in: NSView(frame: NSRect(x: 0, y: 0, width: 40, height: 24)))
        defer { window.close() }
        for deliveries in [0, 1] { // Canceled, then landed.
            for act in [SpellState.Act.speaking, .working] {
                spell.show(SpellState(act: act))
                XCTAssertFalse(endless(spell.stage).isEmpty, "\(act)")
            }
            spell.show(SpellState(act: .idle, deliveries: deliveries))
            XCTAssertEqual(endless(spell.stage), [], "\(deliveries) deliveries")
        }
    }

    /// Pictures of the icon in the menu bar, and enlarged on light and dark, for a person to look at.
    @MainActor
    func testPicturesOfTheIcon() async throws {
        guard let directory = ProcessInfo.processInfo.environment["RUNE_ICON_PROOF_DIR"] else {
            throw XCTSkip("RUNE_ICON_PROOF_DIR is not set")
        }
        NSApplication.shared.setActivationPolicy(.accessory)
        let item = NSStatusBar.system.statusItem(withLength: 28)
        defer { NSStatusBar.system.removeStatusItem(item) }
        let button = try XCTUnwrap(item.button)
        let window = NSWindow(contentRect: NSRect(x: 60, y: 120, width: 640, height: 192), styleMask: .borderless,
                              backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.level = .floating
        defer { window.close() }
        let root = NSView(frame: NSRect(x: 0, y: 0, width: 640, height: 192))
        root.wantsLayer = true
        window.contentView = root
        window.orderFrontRegardless()
        var spells = [place(in: button)]
        for (index, name) in [NSAppearance.Name.aqua, .darkAqua].enumerated() {
            let half = NSView(frame: NSRect(x: 320 * index, y: 0, width: 320, height: 192))
            half.wantsLayer = true
            half.appearance = NSAppearance(named: name)
            root.addSubview(half)
            half.layer?.backgroundColor = CGColor(gray: index == 0 ? 0.93 : 0.12, alpha: 1)
            half.layer?.sublayerTransform = CATransform3DMakeScale(8, 8, 1)
            let bar = NSView(frame: NSRect(x: 0, y: 0, width: 40, height: 24))
            half.addSubview(bar)
            spells.append(place(in: bar))
        }
        try await Task.sleep(for: .seconds(1))
        let scenes: [(String, SpellState, [Double])] = [
            ("1-speaking", SpellState(act: .speaking), [0.8, 1.2, 1.2]),
            ("2-transcribing", SpellState(act: .working), [0.6, 0.4]),
            ("3-landing", SpellState(act: .idle, deliveries: 1), [0, 0, 0]),
            ("4-resting", SpellState(act: .idle, deliveries: 1), [1.5]),
        ]
        for (name, state, waits) in scenes {
            spells.forEach { $0.show(state) }
            for (index, wait) in waits.enumerated() {
                try await Task.sleep(for: .seconds(wait))
                try await capture(window.frame, to: "\(directory)/\(name)-\(index).png")
                if index == 0 {
                    let bar = try XCTUnwrap(button.window).frame
                    try await capture(bar.insetBy(dx: -60, dy: 0), to: "\(directory)/\(name)-menu-bar.png")
                }
            }
        }
    }

    /// Only the window server draws a running animation, so this takes a real screenshot.
    @MainActor
    private func capture(_ rect: NSRect, to path: String) async throws {
        let top = try XCTUnwrap(NSScreen.screens.first).frame.maxY - rect.maxY
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
        process.arguments = ["-x", "-R", [rect.minX, top, rect.width, rect.height].map { "\(Int($0))" }.joined(separator: ","), path]
        try process.run()
        while process.isRunning { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(process.terminationStatus, 0, path)
    }

    @MainActor
    private func place(in parent: NSView) -> RuneSpellView {
        let spell = RuneSpellView(haloRadius: 12)
        spell.translatesAutoresizingMaskIntoConstraints = false
        parent.addSubview(spell)
        NSLayoutConstraint.activate([
            spell.centerXAnchor.constraint(equalTo: parent.centerXAnchor),
            spell.centerYAnchor.constraint(equalTo: parent.centerYAnchor),
        ])
        return spell
    }

    @MainActor
    private func host(in parent: NSView) -> (NSWindow, NSView, RuneSpellView) {
        let window = NSWindow(contentRect: parent.frame, styleMask: .borderless, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let root = NSView(frame: parent.frame)
        root.wantsLayer = true
        window.contentView = root
        root.addSubview(parent)
        // Join a view that is already on screen, as in the menu bar. AppKit turns those layers over after layout.
        window.orderBack(nil)
        window.displayIfNeeded()
        let spell = place(in: parent)
        window.layoutIfNeeded()
        window.displayIfNeeded()
        return (window, root, spell)
    }

    @MainActor
    private func endless(_ layer: CALayer) -> [String] {
        let own = (layer.animationKeys() ?? []).filter { layer.animation(forKey: $0)?.repeatCount == .infinity }
        return own + (layer.sublayers ?? []).flatMap { endless($0) }
    }
}
