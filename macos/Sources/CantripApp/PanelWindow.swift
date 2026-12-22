import AppKit
import SwiftUI

extension NSWindow {
    /// While a window is open, Cantrip is in the Dock and Cmd-Tab, so a covered window can be found again.
    func bringToFront() {
        NSApp.setActivationPolicy(.regular)
        // macOS declines the cooperative activate() here, which leaves the window without focus.
        NSApp.activate(ignoringOtherApps: true)
        makeKeyAndOrderFront(nil)
        orderFrontRegardless()
    }

    /// Call when a window closes. Without one, Cantrip is only a menu bar app.
    static func leaveDockAfterLastWindow() {
        Task { @MainActor in
            guard !NSApp.windows.contains(where: { $0.isVisible && $0.styleMask.contains(.titled) }) else { return }
            NSApp.setActivationPolicy(.accessory)
        }
    }
}

/// The menu's contents in a window, for when the menu bar has no room to show the icon.
@MainActor
final class PanelWindow: NSObject, NSWindowDelegate {
    private final class Window: NSWindow {
        override func cancelOperation(_ sender: Any?) { performClose(sender) }
    }

    private let manager: DaemonManager
    private let openSetup: () -> Void
    private let openGallery: () -> Void
    private let window = Window(contentRect: NSRect(x: 0, y: 0, width: 368, height: 600),
                                styleMask: [.titled, .closable], backing: .buffered, defer: false)
    private var hasShown = false

    init(manager: DaemonManager, openSetup: @escaping () -> Void, openGallery: @escaping () -> Void) {
        self.manager = manager
        self.openSetup = openSetup
        self.openGallery = openGallery
        super.init()
        window.title = "Cantrip"
        window.isReleasedWhenClosed = false
        window.animationBehavior = .none
        window.delegate = self
    }

    func show() {
        if !window.isVisible {
            window.contentViewController = NSHostingController(rootView: PanelView(
                manager: manager, picker: manager.pickerCatalog, surface: .window,
                openSetup: openSetup, openGallery: openGallery))
            // Near where the menu would open, so Setup and the gallery do not cover it.
            // The window has no width until SwiftUI lays it out, so use the panel's own.
            if !hasShown, let screen = NSScreen.main?.visibleFrame {
                window.setFrameTopLeftPoint(NSPoint(x: screen.maxX - PanelView.width - 20, y: screen.maxY - 20))
                hasShown = true
            }
        }
        window.bringToFront()
    }

    func windowWillClose(_ notification: Notification) {
        manager.closePicker(.window)
        NSWindow.leaveDockAfterLastWindow()
        // Drop the hidden view after the current event so it cannot reopen the picker.
        Task { if !window.isVisible { window.contentViewController = nil } }
    }
}
