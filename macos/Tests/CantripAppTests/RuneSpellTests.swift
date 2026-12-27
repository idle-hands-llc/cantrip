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

    @MainActor
    private func host(in parent: NSView) -> (NSWindow, NSView, RuneSpellView) {
        let window = NSWindow(contentRect: parent.frame, styleMask: .borderless, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let root = NSView(frame: parent.frame), spell = RuneSpellView(haloRadius: 12)
        root.wantsLayer = true
        window.contentView = root
        root.addSubview(parent)
        // Join a view that is already on screen, as in the menu bar. AppKit turns those layers over after layout.
        window.orderBack(nil)
        window.displayIfNeeded()
        spell.translatesAutoresizingMaskIntoConstraints = false
        parent.addSubview(spell)
        NSLayoutConstraint.activate([
            spell.centerXAnchor.constraint(equalTo: parent.centerXAnchor),
            spell.centerYAnchor.constraint(equalTo: parent.centerYAnchor),
        ])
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
