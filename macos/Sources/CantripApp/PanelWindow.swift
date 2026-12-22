import AppKit
import SwiftUI

extension NSWindow {
    /// macOS can refuse activation to a menu bar app, which would leave a new window behind the active app.
    func bringToFront() {
        NSApp.activate()
        makeKeyAndOrderFront(nil)
        orderFrontRegardless()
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
            if !hasShown, let screen = NSScreen.main?.visibleFrame {
                window.setFrameTopLeftPoint(NSPoint(x: screen.maxX - window.frame.width - 20, y: screen.maxY - 20))
                hasShown = true
            }
        }
        window.bringToFront()
    }

    func windowWillClose(_ notification: Notification) {
        manager.closePicker(.window)
        // Drop the hidden view after the current event so it cannot reopen the picker.
        Task { if !window.isVisible { window.contentViewController = nil } }
    }
}
