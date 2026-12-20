import AppKit
import ObjectiveC
import XCTest
@testable import CantripApp

final class OverlayWindowTests: XCTestCase {
    /// An ordering animation can't finish while the display sleeps, so each show or hide would keep a thread.
    @MainActor
    func testShowingAndHidingTheGlowStartsNoWindowAnimation() throws {
        typealias Start = @convention(c) (NSAnimation, Selector) -> Void
        let selector = NSSelectorFromString("startAnimation")
        let method = try XCTUnwrap(class_getInstanceMethod(NSAnimation.self, selector))
        let original = method_getImplementation(method)
        var started: [String] = []
        let counting: @convention(block) (NSAnimation) -> Void = { animation in
            started.append(String(describing: type(of: animation)))
            unsafeBitCast(original, to: Start.self)(animation, selector)
        }
        method_setImplementation(method, imp_implementationWithBlock(counting))
        defer { method_setImplementation(method, original) }

        let window = OverlayController.makeWindow(frame: NSRect(x: 0, y: 0, width: 64, height: 64))
        for _ in 0..<3 {
            window.orderFrontRegardless()
            window.orderOut(nil)
        }
        XCTAssertEqual(started, [])
    }
}
