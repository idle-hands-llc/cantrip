import AppKit
import Dispatch
import SwiftUI

@main
enum CantripMain {
    @MainActor
    static func main() {
        if let option = CommandLine.arguments.dropFirst().first {
            if option == "--render-theme" {
                Task.detached { await ThemeRender.run() }
                dispatchMain()
            }
            MacLifecycle.run(option)
        }
        CantripDesktopApp.main()
    }
}

struct CantripDesktopApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) var appDelegate
    @StateObject private var manager = DaemonManager()
    @StateObject private var spell = MenuBarSpell()

    var body: some Scene {
        MenuBarExtra {
            PanelView(manager: manager, picker: manager.pickerCatalog, openSetup: appDelegate.openSetup, openGallery: appDelegate.openGallery)
        } label: {
            CantripMenuBarIcon(
                active: manager.isActive,
                stopped: !manager.startupSucceeded || !manager.daemonRunning || manager.state.phase == "stopped",
                blank: spell.isPlaying
            )
            .onAppear {
                appDelegate.bind(manager: manager)
                spell.bind(manager)
            }
        }
        .menuBarExtraStyle(.window)
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    private var manager: DaemonManager?
    private var setupWindow: SetupWindow?
    private var themeGalleryWindow: ThemeGalleryWindow?
    private var panelWindow: PanelWindow?
    private var launchFinished = false
    private var setupRequested = false
    private var reopenRequested = false

    func bind(manager: DaemonManager) {
        guard self.manager == nil else { return }
        self.manager = manager
        setupWindow = SetupWindow(setup: manager.setup)
        Task {
            await manager.setup.launch()
            launchFinished = true
            if setupRequested { openSetup() } else if reopenRequested { reopen() }
        }
    }

    func openSetup() {
        setupRequested = true
        guard launchFinished, let manager else { return }
        setupRequested = false
        if manager.setup.isVisible { setupWindow?.show() }
        Task { await manager.setup.openSetup() }
    }

    func openGallery() {
        guard let manager else { return }
        if themeGalleryWindow == nil { themeGalleryWindow = ThemeGalleryWindow(manager: manager) }
        themeGalleryWindow?.show()
    }

    /// Opening Cantrip again is the way in when the menu bar has no room for the icon.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        reopen()
        return false
    }

    private func reopen() {
        reopenRequested = true
        guard launchFinished, let manager else { return }
        reopenRequested = false
        if manager.setup.isVisible, !manager.startupSucceeded { // First-run setup comes before the panel.
            setupWindow?.show()
        } else {
            if panelWindow == nil {
                panelWindow = PanelWindow(manager: manager, openSetup: { [weak self] in self?.openSetup() },
                                          openGallery: { [weak self] in self?.openGallery() })
            }
            panelWindow?.show()
        }
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        // Explicit `cantrip setup` sends an open-document event with this bundle's CLI as its marker.
        let cli = Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/cantrip").resolvingSymlinksInPath()
        if urls.contains(where: { $0.isFileURL && $0.resolvingSymlinksInPath() == cli }) { openSetup() }
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if manager?.deferTerminationForClipboardRestore({ sender.reply(toApplicationShouldTerminate: true) }) == true {
            return .terminateLater
        }
        return .terminateNow
    }

    func applicationWillTerminate(_ notification: Notification) {
        // Synchronous bounded teardown prevents orphaning the Go daemon on app quit.
        manager?.stopAllSync()
    }
}

/// The app icon's rune in a voice wave, on a 20 by 16 grid. Stroke it with round caps and joins.
struct CantripMark: Shape {
    struct Bar { let x, height: CGFloat }
    static let iconBars = [Bar(x: 1.3, height: 2.8), Bar(x: 4.3, height: 6.6), Bar(x: 15.5, height: 6.6), Bar(x: 18.2, height: 2.8)]
    let bars: [Bar]

    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.addLines([CGPoint(x: 7.6, y: 14.3), CGPoint(x: 7.6, y: 1.7), CGPoint(x: 13.1, y: 5.2)])
        path.addLines([CGPoint(x: 7.6, y: 5.7), CGPoint(x: 13.1, y: 9.3)])
        for bar in bars {
            path.addLines([CGPoint(x: bar.x, y: 8 - bar.height / 2), CGPoint(x: bar.x, y: 8 + bar.height / 2)])
        }
        return path.applying(CGAffineTransform(scaleX: rect.width / 20, y: rect.height / 16))
    }
}

/// `CantripMark` simplified for the menu bar, blank while `MenuBarSpell` plays over it. Without the
/// spell, the bars grow while Cantrip is active.
///
/// Drawn as a static template image: a MenuBarExtra label renders shapes as nothing, and animating
/// it saturates the main thread, which starves the hotkey event tap and the overlay.
struct CantripMenuBarIcon: View {
    let active: Bool
    let stopped: Bool
    let blank: Bool

    var body: some View {
        Image(nsImage: Self.image(active: active, stopped: stopped, blank: blank))
    }

    private static func image(active: Bool, stopped: Bool, blank: Bool) -> NSImage {
        let image = NSImage(size: RuneSpellView.size, flipped: true) { rect in
            if blank { return true }
            let height: CGFloat = active ? 9 : 3
            let mark = CantripMark(bars: [.init(x: 3, height: height), .init(x: 17, height: height)])
            let glyph = NSBezierPath(cgPath: mark.path(in: rect).cgPath) // One path, so overlaps do not darken the faded icon.
            glyph.lineWidth = 1.9
            glyph.lineCapStyle = .round
            glyph.lineJoinStyle = .round
            NSColor.black.withAlphaComponent(stopped ? 0.35 : 1).setStroke()
            glyph.stroke()
            return true
        }
        image.isTemplate = true
        // The menu bar ignores SwiftUI accessibility labels here, so name the image for VoiceOver.
        image.accessibilityDescription = stopped ? "Cantrip, stopped" : active ? "Cantrip, active" : "Cantrip"
        return image
    }
}

struct PanelView: View {
    static let width: CGFloat = 368

    @ObservedObject var manager: DaemonManager
    @ObservedObject var picker: ThemePickerCatalog
    var surface = ThemePickerSurface.panel
    let openSetup: () -> Void
    let openGallery: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var detailsHeight: CGFloat = 480

    /// Scroll only when the contents would not fit on the shortest screen, less the header and title bar.
    private static var maxDetailsHeight: CGFloat {
        max(200, (NSScreen.screens.map(\.visibleFrame.height).min() ?? 600) - 120)
    }

    private var statusLabel: String {
        if !manager.startupSucceeded || !manager.daemonRunning { return "STOPPED" }
        switch manager.state.phase {
        case "preview": return "PREVIEW"
        case "listening": return "LISTENING"
        case "transcribing": return "TRANSCRIBING"
        case "pasting": return "PASTING"
        case "idle": return "IDLE"
        default: return "STOPPED"
        }
    }

    private var asrRouteLabel: String {
        let s = manager.state
        let policy: String
        switch s.asr_mode {
        case "local": policy = "local only"
        case "remote": policy = "remote only"
        default: policy = "auto (\(s.asr_prefer) first)"
        }
        return "\(policy) · \(manager.asrHealthSummary)  (switch)"
    }

    private var lastBackendLabel: String {
        let s = manager.state
        guard !s.last_asr_kind.isEmpty else { return "—" }
        if s.last_asr_fallback {
            return "\(s.last_asr_kind) (fallback)"
        }
        return s.last_asr_kind
    }

    private var displayedError: String {
        if !manager.cliError.isEmpty { return manager.cliError }
        return manager.state.last_error
    }

    private var latencyLabel: String {
        let s = manager.state
        if s.last_latency_ms <= 0 { return "—" }
        if s.last_llm_latency_ms > 0 {
            return "\(s.last_latency_ms) ms (\(s.last_asr_latency_ms) + \(s.last_llm_latency_ms))"
        }
        return "\(s.last_latency_ms) ms"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            // Header
            HStack {
                RuneSpellIcon(state: manager.spell)
                    .accessibilityHidden(true)
                Text("CANTRIP")
                    .font(.system(.body, design: .monospaced).bold())
                Spacer()
                Text(statusLabel)
                    .font(.system(.caption, design: .monospaced).bold())
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(manager.isActive ? Color.accentColor.opacity(0.18) : Color.secondary.opacity(0.12))
                    .overlay(
                        RoundedRectangle(cornerRadius: 6)
                            .stroke(manager.isActive ? Color.accentColor : Color.secondary.opacity(0.25), lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: 6))
                Menu {
                    Button("Setup…") { leave(openSetup) }
                    Button("Open config file") { leave(manager.openConfigFile) }
                    Divider()
                    Button("Quit Cantrip") { NSApp.terminate(nil) }
                } label: {
                    Label("Cantrip options", systemImage: "gearshape").labelStyle(.iconOnly)
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .help("Setup, config file and Quit")
            }

            if !manager.startupError.isEmpty {
                Text(manager.startupError)
                    .font(.system(.caption, design: .monospaced))
                    .foregroundStyle(.red)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.red.opacity(0.10))
                    .clipShape(RoundedRectangle(cornerRadius: 6))
            }

            if manager.startupSucceeded {
                ScrollView {
                    panelDetails
                        .onGeometryChange(for: CGFloat.self, of: \.size.height) { detailsHeight = $0 }
                }
                .scrollIndicators(.visible)
                .frame(height: min(detailsHeight, Self.maxDetailsHeight))
                .onAppear { manager.openPanel(surface) }
                .onDisappear { manager.closePicker(surface) }
            } else {
                Button { leave(openSetup) } label: { Text("Open Setup").frame(maxWidth: .infinity) }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
            }
        }
        .padding(14)
        .frame(width: Self.width)
    }

    /// Shows the next window before closing the menu, so a theme preview passes to the gallery.
    private func leave(_ open: () -> Void) {
        open()
        if surface == .panel { dismiss() }
    }

    private var panelDetails: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(spacing: 6) {
                telemetryRow("HOTKEY", value: HostBridge.hotkeySymbols(manager.state.hotkey))
                telemetryRow("ASR", value: asrRouteLabel, accent: manager.asrModeHealthy) { manager.cycleASRMode() }
                telemetryRow("LAST ASR", value: lastBackendLabel, warn: manager.state.last_asr_fallback)
                telemetryRow("MODEL", value: manager.state.model.split(separator: "/").last.map(String.init) ?? manager.state.model)
                telemetryRow(
                    "LLM",
                    value: (manager.state.postprocess_enabled ? (manager.state.postprocess_model.isEmpty ? "on" : manager.state.postprocess_model) : "off") + "  (toggle)",
                    accent: manager.state.postprocess_enabled
                ) { manager.togglePostProcess() }
                telemetryRow("GLOW", value: "\(manager.state.glow_target)  (switch)", accent: true) { manager.toggleGlowTarget() }
                telemetryRow("SOUNDS", value: (manager.state.sounds ? "on" : "off") + "  (toggle)", accent: true) { manager.toggleSounds() }
                telemetryRow("LATENCY", value: latencyLabel)
            }
            .padding(8)
            .background(Color.secondary.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: 8))

            if manager.bundledModelFailed {
                Text("Local model unavailable. Check internet access and free disk space, then quit and reopen Cantrip to retry.")
                    .font(.caption)
            }

            ThemeShortPicker(manager: manager, picker: picker, openGallery: { leave(openGallery) })

            if !displayedError.isEmpty {
                Text(displayedError)
                    .font(.system(.caption, design: .monospaced))
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.red.opacity(0.10))
                    .clipShape(RoundedRectangle(cornerRadius: 6))
            }

            if !manager.state.last_text.isEmpty {
                Button {
                    manager.copyLastTranscript()
                } label: {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(manager.copiedFeedback ? "COPIED TO CLIPBOARD" : "LAST TRANSCRIPT (CLICK TO COPY)")
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(.secondary)
                        Text(manager.state.last_text)
                            .font(.system(.caption, design: .monospaced))
                            .lineLimit(3)
                            .multilineTextAlignment(.leading)
                    }
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.bordered)
            }
        }
        .padding(2)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func telemetryRow(_ label: String, value: String, accent: Bool = false, warn: Bool = false, action: (() -> Void)? = nil) -> some View {
        let color: Color = warn ? .orange : (accent ? .accentColor : .primary)
        let row = HStack {
            Text(label)
                .font(.system(.caption2, design: .monospaced))
                .foregroundStyle(.secondary)
            Spacer()
            Text(value)
                .font(.system(.caption, design: .monospaced))
                .foregroundStyle(color)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        if let action {
            Button(action: action) { row }
                .buttonStyle(.borderless)
        } else {
            row
        }
    }
}
