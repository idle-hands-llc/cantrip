import AppKit
import SwiftUI

@main
enum CantripMain {
    @MainActor
    static func main() {
        if let option = CommandLine.arguments.dropFirst().first { MacLifecycle.run(option) }
        CantripDesktopApp.main()
    }
}

struct CantripDesktopApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) var appDelegate
    @StateObject private var manager = DaemonManager()

    var body: some Scene {
        MenuBarExtra {
            PanelView(manager: manager, openSetup: appDelegate.openSetup)
                .onAppear { manager.openPanel() }
                .onDisappear { manager.closePanel() }
        } label: {
            CantripMenuBarIcon(
                active: manager.isActive,
                stopped: !manager.startupSucceeded || !manager.daemonRunning || manager.state.phase == "stopped"
            )
            .onAppear {
                appDelegate.bind(manager: manager)
            }
        }
        .menuBarExtraStyle(.window)
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    private var manager: DaemonManager?
    private var setupWindow: SetupWindow?
    private var launchFinished = false
    private var setupRequested = false

    func bind(manager: DaemonManager) {
        guard self.manager == nil else { return }
        self.manager = manager
        setupWindow = SetupWindow(setup: manager.setup)
        Task {
            await manager.setup.launch()
            launchFinished = true
            if setupRequested { openSetup() }
        }
    }

    func openSetup() {
        setupRequested = true
        guard launchFinished, let manager else { return }
        setupRequested = false
        if manager.setup.screen != nil { setupWindow?.show() }
        Task { await manager.setup.openSetup() }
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

/// 4-bar waveform menu bar icon matching Linux `CantripIcon.qml`.
///
/// Drawn as a static template image: a MenuBarExtra label renders shapes as nothing, and animating
/// it saturates the main thread, which starves the hotkey event tap and the overlay.
struct CantripMenuBarIcon: View {
    let active: Bool
    let stopped: Bool

    var body: some View {
        Image(nsImage: Self.image(active: active, stopped: stopped))
    }

    private static func image(active: Bool, stopped: Bool) -> NSImage {
        let heights: [CGFloat] = active ? [0.55, 0.95, 0.95, 0.55] : [0.38, 0.82, 0.62, 0.34]
        let image = NSImage(size: NSSize(width: 18, height: 16), flipped: false) { rect in
            NSColor.black.withAlphaComponent(stopped ? 0.35 : 1.0).setFill()
            let barWidth: CGFloat = 2.2
            let gap: CGFloat = 2
            var x = (rect.width - (barWidth * 4 + gap * 3)) / 2
            for h in heights {
                let barHeight = max(4, h * 14)
                let bar = NSRect(x: x, y: (rect.height - barHeight) / 2, width: barWidth, height: barHeight)
                NSBezierPath(roundedRect: bar, xRadius: barWidth / 2, yRadius: barWidth / 2).fill()
                x += barWidth + gap
            }
            return true
        }
        image.isTemplate = true
        return image
    }
}

struct PanelView: View {
    @ObservedObject var manager: DaemonManager
    let openSetup: () -> Void

    private var catalog: ThemeCatalog { manager.themeCatalog ?? .fallback }
    private var isPreview: Bool { manager.startupSucceeded && manager.state.phase == "preview" }
    private var isDevPreview: Bool { isPreview && manager.state.preview_owner == "dev" }
    private var previewHint: String {
        if isDevPreview { return manager.state.preview_mode == "synthetic" ? "SIMULATED DEV PREVIEW" : "LIVE DEV PREVIEW" }
        return isPreview ? "LIVE PREVIEW · SPEAK TO TEST" : "CLICK TO PREVIEW LIVE"
    }

    private var statusLabel: String {
        if !manager.startupSucceeded || !manager.daemonRunning { return "STOPPED" }
        switch manager.state.phase {
        case "preview": return "PREVIEW"
        case "listening": return "LISTENING"
        case "transcribing": return "TRANSCRIBING"
        case "pasting": return "PASTING"
        case "idle": return manager.asrModeHealthy ? "READY" : "IDLE"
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
                CantripMenuBarIcon(active: manager.isActive, stopped: !manager.startupSucceeded || !manager.daemonRunning)
                    .foregroundStyle(manager.isActive ? Color.accentColor : Color.primary)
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
                // Telemetry card
                VStack(spacing: 6) {
                    telemetryRow("HOTKEY", value: manager.state.hotkey)
                    telemetryRow("ASR", value: asrRouteLabel, accent: manager.asrModeHealthy) {
                        manager.cycleASRMode()
                    }
                    telemetryRow("LAST ASR", value: lastBackendLabel, warn: manager.state.last_asr_fallback)
                    telemetryRow("MODEL", value: manager.state.model.split(separator: "/").last.map(String.init) ?? manager.state.model)
                    telemetryRow(
                        "LLM",
                        value: (manager.state.postprocess_enabled ? (manager.state.postprocess_model.isEmpty ? "on" : manager.state.postprocess_model) : "off") + "  (toggle)",
                        accent: manager.state.postprocess_enabled
                    ) { manager.togglePostProcess() }
                    telemetryRow("GLOW", value: "\(manager.state.glow_target)  (switch)", accent: true) {
                        manager.toggleGlowTarget()
                    }
                    telemetryRow("SOUNDS", value: (manager.state.sounds ? "on" : "off") + "  (toggle)", accent: true) {
                        manager.toggleSounds()
                    }
                    telemetryRow("LATENCY", value: latencyLabel)
                }
                .padding(8)
                .background(Color.secondary.opacity(0.08))
                .clipShape(RoundedRectangle(cornerRadius: 8))

                if manager.bundledModelFailed {
                    Text("Local model unavailable. Check internet access and free disk space, then quit and reopen Cantrip to retry.")
                        .font(.caption)
                        .foregroundStyle(.red)
                }

                // Live flavor picker
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("GLOW FLAVOR")
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(.secondary)
                        Spacer()
                        Text(previewHint)
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(isPreview ? Color.accentColor : Color.secondary)
                    }

                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 6), count: 4), spacing: 6) {
                        ForEach(catalog.builtinStyles) { theme in
                            themeButton(theme.id) { _ in Text(theme.id) }
                        }
                    }
                    if !catalog.customStyles.isEmpty {
                        Text("CUSTOM")
                            .font(.system(.caption2, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .accessibilityAddTraits(.isHeader)
                            .padding(.top, 4)
                        if catalog.customStyles.count > 3 {
                            ScrollView { customThemes }
                                .frame(height: 130)
                        } else {
                            customThemes
                        }
                    }
                    if manager.state.glow_style.hasPrefix("custom/"),
                       !catalog.customStyles.contains(where: { $0.id == manager.state.glow_style }) {
                        let id = manager.state.glow_style
                        let status = manager.themeCatalog == nil || manager.themeCatalogError != nil ? "not listed" : "source missing"
                        themeDiagnostic("Configured: \(id) (\(status)). Run cantrip theme check \(id).")
                    }
                }

                if !displayedError.isEmpty {
                    Text(displayedError)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.red)
                        .padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color.red.opacity(0.10))
                        .clipShape(RoundedRectangle(cornerRadius: 6))
                }

                if let error = manager.themeSelectionError { themeDiagnostic(error) }
                if let error = manager.themePreviewError { themeDiagnostic(error) }
                if let error = manager.state.theme_error, !error.isEmpty { themeDiagnostic(error) }
                if let error = manager.themeCatalogError { themeDiagnostic(error) }

                if !manager.state.last_text.isEmpty {
                    Button {
                        manager.copyLastTranscript()
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(manager.copiedFeedback ? "COPIED TO CLIPBOARD" : "LAST TRANSCRIPT (CLICK TO COPY)")
                                .font(.system(.caption2, design: .monospaced))
                                .foregroundStyle(manager.copiedFeedback ? Color.accentColor : Color.secondary)
                            Text(manager.state.last_text)
                                .font(.system(.caption, design: .monospaced))
                                .lineLimit(3)
                                .multilineTextAlignment(.leading)
                        }
                        .padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color.secondary.opacity(0.08))
                        .clipShape(RoundedRectangle(cornerRadius: 6))
                    }
                    .buttonStyle(.plain)
                }

                // Action row
                HStack(spacing: 8) {
                    actionButton(manager.state.phase == "listening" ? "STOP" : "RECORD", primary: true) {
                        manager.runCLI(["toggle"])
                    }
                    let previewAction: ThemePickerCommands.PreviewAction = isPreview ? .stop : .start
                    actionButton(isDevPreview ? "DEV PREVIEW" : (previewAction == .stop ? "STOP PREVIEW" : "PREVIEW"), primary: isPreview) {
                        manager.preview(previewAction)
                    }
                    .disabled(isDevPreview)
                    .help(isDevPreview ? "Use Ctrl-C in the dev terminal to stop this preview." : "Toggle live preview")
                    actionButton("CONFIG", primary: false) {
                        manager.openConfigFile()
                    }
                }
            }

            HStack {
                Button("Setup", action: openSetup)
                    .font(.caption)
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
                Spacer()
                Button("Quit Cantrip") {
                    NSApp.terminate(nil)
                }
                .font(.caption)
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
            }
        }
        .padding(14)
        .frame(width: 368)
    }

    private var customThemes: some View {
        LazyVStack(spacing: 6) {
            ForEach(catalog.customStyles) { theme in
                themeButton(theme.id) { current in
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(theme.name).lineLimit(1).truncationMode(.middle)
                            Text(theme.id).font(.system(.caption2, design: .monospaced)).foregroundStyle(.secondary)
                        }
                        Spacer()
                        if theme.status == "error" {
                            Image(systemName: "exclamationmark.triangle").foregroundStyle(.orange)
                                .accessibilityLabel("Theme check failed")
                        }
                        if current {
                            Image(systemName: "checkmark").foregroundStyle(Color.accentColor).accessibilityHidden(true)
                        }
                    }
                    .padding(.horizontal, 8)
                }
                .help(theme.error ?? "\(theme.name) (\(theme.id))")
            }
        }
    }

    private func themeButton<Label: View>(_ id: String, @ViewBuilder label: (Bool) -> Label) -> some View {
        let current = manager.state.glow_style == id
        return Button {
            manager.selectFlavor(id)
        } label: {
            label(current)
                .font(.system(.caption, design: .monospaced).weight(current ? .bold : .regular))
                .frame(maxWidth: .infinity, minHeight: 24)
                .padding(.vertical, 2)
                .background(current ? Color.accentColor.opacity(0.20) : Color.secondary.opacity(0.08))
                .overlay(
                    RoundedRectangle(cornerRadius: 6)
                        .stroke(current ? Color.accentColor : Color.secondary.opacity(0.22), lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: 6))
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(current ? .isSelected : [])
    }

    private func themeDiagnostic(_ message: String) -> some View {
        Text(message)
            .font(.system(.caption, design: .monospaced))
            .foregroundStyle(.orange)
            .lineLimit(3)
            .padding(8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.orange.opacity(0.10))
            .clipShape(RoundedRectangle(cornerRadius: 6))
            .help(message)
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
                .buttonStyle(.plain)
        } else {
            row
        }
    }

    private func actionButton(_ title: String, primary: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.system(.caption, design: .monospaced).weight(primary ? .bold : .regular))
                .frame(maxWidth: .infinity)
                .padding(.vertical, 7)
                .background(primary ? Color.accentColor.opacity(0.18) : Color.secondary.opacity(0.08))
                .overlay(
                    RoundedRectangle(cornerRadius: 6)
                        .stroke(primary ? Color.accentColor : Color.secondary.opacity(0.25), lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: 6))
        }
        .buttonStyle(.plain)
    }
}
