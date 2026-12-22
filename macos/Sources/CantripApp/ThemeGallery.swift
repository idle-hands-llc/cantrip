import Accessibility
import AppKit
import ImageIO
import SwiftUI

@MainActor
final class ThemeGalleryWindow: NSObject, NSWindowDelegate {
    private let manager: DaemonManager
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 620, height: 580),
                                  styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
    private weak var previousKeyWindow: NSWindow?
    private var hasShown = false

    init(manager: DaemonManager) {
        self.manager = manager
        super.init()
        window.title = "Glow Flavor Gallery"
        window.isReleasedWhenClosed = false
        window.animationBehavior = .none
        let host = NSHostingController(rootView: ThemeGalleryView(manager: manager, picker: manager.pickerCatalog,
                                                                 close: { [weak self] in self?.window.close() }))
        host.sizingOptions = []
        window.contentViewController = host
        window.contentMinSize = NSSize(width: 320, height: 360)
        window.setContentSize(NSSize(width: 620, height: 580))
        window.delegate = self
    }

    func show() {
        if !window.isVisible {
            previousKeyWindow = NSApp.keyWindow
            // Register before the menu closes, so preview ownership survives the transfer.
            manager.openPicker(.gallery)
            if !hasShown { window.center(); hasShown = true }
        }
        window.bringToFront()
    }

    func windowDidBecomeKey(_ notification: Notification) { manager.pickerCatalog.refresh() }

    func windowWillClose(_ notification: Notification) {
        manager.closePicker(.gallery)
        if let previous = previousKeyWindow, previous.isVisible { previous.makeKey() }
        NSWindow.leaveDockAfterLastWindow()
    }
}

struct ThemeGalleryView: View {
    @ObservedObject var manager: DaemonManager
    @ObservedObject var picker: ThemePickerCatalog
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Glow flavors").font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text("Select a flavor to save it and preview it live when Cantrip is running.")
            }
            .padding([.horizontal, .top], 20)
            .padding(.bottom, 12)
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    ThemePickerStatus(manager: manager, picker: picker)
                    if let catalog = picker.catalog ?? (picker.error == nil ? nil : .fallback) {
                        VStack(alignment: .leading, spacing: 8) {
                            heading("Built-in")
                            if catalog.builtinStyles.isEmpty {
                                Text("No built-in themes found. Refresh the catalog or check the Cantrip installation.")
                            }
                            grid(catalog.builtinStyles)
                            if picker.canRetryBuiltins {
                                Button("Retry built-in thumbnails") { picker.retryBuiltins() }
                            }
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            heading("Custom")
                            if catalog.customStyles.isEmpty {
                                if picker.error != nil || catalog.discoveryError != nil {
                                    Text("Custom themes could not be listed. Refresh the catalog to try again.")
                                } else {
                                    Text("No custom themes found. Run cantrip theme path to find the themes folder.")
                                }
                            } else {
                                let requests = picker.customRenderRequests
                                if !requests.isEmpty {
                                    Text("Custom shaders run as local GPU code, without a sandbox. Render only themes you trust. This action does not select them and applies only to the revisions listed now.")
                                        .font(.callout)
                                    Button("Render custom thumbnails (\(requests.count))") { picker.renderCustom(requests) }
                                }
                                grid(catalog.customStyles)
                            }
                        }
                    }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .scrollIndicators(.visible)
            .scrollIndicatorsFlash(onAppear: !reduceMotion)
            .accessibilityLabel("Glow flavor catalog")
            Divider()
            VStack(alignment: .leading, spacing: 8) {
                ThemePickerFeedback(manager: manager, inGallery: true)
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) {
                        refreshButton
                        Spacer(minLength: 4)
                        ThemePreviewButton(manager: manager).fixedSize()
                        closeButton
                    }
                    VStack(alignment: .trailing, spacing: 8) {
                        HStack {
                            refreshButton
                            Spacer()
                            closeButton
                        }
                        ThemePreviewButton(manager: manager)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
        }
    }

    private var refreshButton: some View {
        Button("Refresh") { picker.refresh() }
            .accessibilityLabel("Refresh catalog")
            .fixedSize()
            .disabled(picker.isLoading)
    }

    private var closeButton: some View {
        Button("Close", action: close).keyboardShortcut(.cancelAction).fixedSize()
    }

    private func heading(_ title: String) -> some View {
        Text(title).font(.headline).accessibilityAddTraits(.isHeader)
    }

    private func grid(_ rows: [ThemeCatalog.Row]) -> some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 148), spacing: 10, alignment: .top)], spacing: 12) {
            ForEach(rows) { row in
                ThemeFlavorTile(row: row, manager: manager, picker: picker, compact: false)
            }
        }
        .transaction { $0.animation = nil; $0.disablesAnimations = true }
    }
}

struct ThemeShortPicker: View {
    @ObservedObject var manager: DaemonManager
    @ObservedObject var picker: ThemePickerCatalog
    let openGallery: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("GLOW FLAVOR").font(.system(.caption, design: .monospaced)).accessibilityAddTraits(.isHeader)
                Spacer()
                ThemePreviewButton(manager: manager)
                Button("More…", action: openGallery)
                    .accessibilityLabel("More glow flavors")
                    .keyboardShortcut(.defaultAction)
            }
            ThemePickerStatus(manager: manager, picker: picker)
            if let catalog = picker.catalog ?? (picker.error == nil ? nil : .fallback) {
                let rows = catalog.shortRows(legacyCurrent: manager.liveFlavorID)
                if rows.isEmpty { Text("No flavors listed. Open More to refresh the catalog.").font(.caption) }
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 6, alignment: .top), count: 4), spacing: 6) {
                    ForEach(rows) { row in
                        ThemeFlavorTile(row: row, manager: manager, picker: picker, compact: true)
                    }
                }
                .transaction { $0.animation = nil; $0.disablesAnimations = true }
                if rows.contains(where: { picker.thumbnail(for: $0)?.diagnostic != nil || $0.runningSession?.error != nil }) {
                    Text("Open More for full thumbnail diagnostics and retry.").font(.caption)
                }
            }
            // Below the tiles, so a save does not move them.
            ThemePickerFeedback(manager: manager, inGallery: false)
        }
    }
}

private struct ThemePickerStatus: View {
    @ObservedObject var manager: DaemonManager
    @ObservedObject var picker: ThemePickerCatalog

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            if picker.isLoading, picker.catalog == nil { Text("Loading theme catalog…") }
            if let error = picker.error { Text("Theme catalog unavailable. Refresh to try again. \(error)") }
            if let catalog = picker.catalog {
                if let missing = catalog.missingFlavor(legacyCurrent: manager.liveFlavorID) {
                    Text("Configured flavor is missing: \(missing). Restore its source or select another flavor.")
                } else if catalog.configuredStyle == "" {
                    Text("No configured flavor. Check the configuration or select a flavor.")
                }
                if let error = catalog.configurationError { Text(error) }
                if let error = catalog.discoveryError { Text(error) }
            }
            if let detail = manager.state.theme_error, !detail.isEmpty, manager.liveFlavorID != nil {
                Text("Running session: \(detail)")
            }
        }
        .font(.caption)
        .fixedSize(horizontal: false, vertical: true)
        .textSelection(.enabled)
    }
}

private struct ThemePickerFeedback: View {
    @ObservedObject var manager: DaemonManager
    let inGallery: Bool

    private var messages: [String] {
        [manager.savingFlavor.map { "Saving \($0)…" }, manager.themeSelectionError,
         manager.themeSelectionWarning, manager.themePreviewError].compactMap { $0 }
    }

    var body: some View {
        Group {
            if !messages.isEmpty {
                let feedback = Text(messages.joined(separator: "\n")).textSelection(.enabled)
                if inGallery {
                    ViewThatFits(in: .vertical) {
                        feedback.fixedSize(horizontal: false, vertical: true)
                        ScrollView { feedback }.scrollIndicators(.visible)
                    }
                    .frame(maxHeight: 54, alignment: .topLeading)
                } else {
                    feedback.fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .font(.caption)
        .onChange(of: messages) { old, new in
            let added = new.filter { !old.contains($0) }
            if inGallery, !added.isEmpty { AccessibilityNotification.Announcement(added.joined(separator: "\n")).post() }
        }
    }
}

private struct ThemeFlavorTile: View {
    let row: ThemeCatalog.Row
    @ObservedObject var manager: DaemonManager
    @ObservedObject var picker: ThemePickerCatalog
    let compact: Bool

    private var isOff: Bool { row.id == ThemeCatalog.noGlow }

    private var isCurrent: Bool {
        if let configured = picker.catalog?.configuredStyle {
            return configured == row.id && picker.catalog?.missingConfiguredStyle != row.id
        }
        return manager.liveFlavorID == row.id
    }

    var body: some View {
        let thumbnail = picker.thumbnail(for: row)
        let hasStill = thumbnail?.imageURL != nil
        let status = statusText(thumbnail?.status == .ready && !hasStill ? nil : thumbnail?.status)
        VStack(alignment: .leading, spacing: 4) {
            Button { manager.selectFlavor(row.id) } label: {
                VStack(alignment: .leading, spacing: 4) {
                    ThemeStill(thumbnail: thumbnail, picker: picker, height: compact ? 35 : 66, placeholder: isOff ? "circle.slash" : "photo")
                        .overlay(alignment: .topLeading) {
                            if compact, row.id.hasPrefix("custom/") { stillBadge(Text("Custom")) }
                        }
                        .overlay(alignment: .topTrailing) {
                            if isCurrent { stillBadge(Image(systemName: "checkmark").fontWeight(.bold)) }
                        }
                    Text(row.name).font(.callout.weight(.semibold))
                        .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
                    if !compact, row.id.hasPrefix("custom/") {
                        Text(row.id).font(.caption)
                            .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
                    }
                    if !hasStill, !isOff {
                        Text(status).font(.caption)
                            .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.vertical, 5)
            }
            .buttonStyle(.bordered)
            .accessibilityLabel(row.id.hasPrefix("custom/") ? "\(row.name), \(row.id)" : row.name)
            .accessibilityValue(isOff ? (isCurrent ? "Selected" : "") : (isCurrent ? "Selected, \(status)" : status))
            .accessibilityHint(isOff ? "Turns the glow off" : "Saves the flavor and previews it live when available")
            .accessibilityAddTraits(isCurrent ? .isSelected : [])
            .help(isOff ? "No glow while you dictate" : thumbnail?.diagnostic ?? "\(row.name) (\(row.id))")
            if !compact {
                if let diagnostic = thumbnail?.diagnostic { Text(diagnostic).textSelection(.enabled) }
                if let diagnostic = row.runningSession?.error, !diagnostic.isEmpty {
                    Text("Running session: \(diagnostic)").textSelection(.enabled)
                }
            }
        }
        .font(.caption)
        .fixedSize(horizontal: false, vertical: true)
    }

    private func stillBadge(_ label: some View) -> some View {
        label.font(.caption2)
            .padding(.horizontal, 4).padding(.vertical, 2)
            .background(.regularMaterial, in: Capsule())
            .padding(2)
            .accessibilityHidden(true)
    }

    private func statusText(_ status: ThemeThumbnail.Status?) -> String {
        switch status {
        case .ready: return "Still ready"
        case .pending: return "Rendering…"
        case .unchecked: return "Not checked"
        case .failedCheck: return "Check failed"
        case .unavailableRenderer: return "Renderer unavailable"
        case .obsolete: return "Theme changed"
        case nil: return "No thumbnail"
        }
    }
}

private struct ThemeStill: View {
    let thumbnail: ThemeThumbnail?
    let picker: ThemePickerCatalog
    let height: CGFloat
    let placeholder: String
    @State private var loaded: (URL, CGImage)?

    var body: some View {
        let url = thumbnail?.imageURL
        ZStack {
            RoundedRectangle(cornerRadius: 4).fill(.secondary.opacity(0.12))
            if let loaded, loaded.0 == url {
                Image(decorative: loaded.1, scale: 1).resizable().scaledToFit()
            } else {
                Image(systemName: placeholder).foregroundStyle(.secondary)
            }
        }
        .frame(height: height)
        .accessibilityHidden(true)
        .task(id: url) {
            guard let url, let key = thumbnail?.reference else { loaded = nil; return }
            let image = await Task.detached(priority: .utility) {
                CGImageSourceCreateWithURL(url as CFURL, nil).flatMap { CGImageSourceCreateImageAtIndex($0, 0, nil) }
            }.value
            guard !Task.isCancelled else { return }
            loaded = image.map { (url, $0) }
            if image == nil { picker.imageMissing(reference: key, url: url) }
        }
    }
}

struct ThemePreviewButton: View {
    @ObservedObject var manager: DaemonManager

    var body: some View {
        let running = manager.startupSucceeded && manager.daemonRunning
        let isPreview = running && manager.state.phase == "preview"
        let dev = isPreview && manager.state.preview_owner == "dev"
        let action: ThemePickerCommands.PreviewAction = isPreview ? .stop : .start
        let devTitle = manager.state.preview_mode == "synthetic" ? "Simulated dev preview" : "Live dev preview"
        Button(dev ? devTitle : (isPreview ? "Stop preview" : "Live preview")) { manager.preview(action) }
            .disabled(!running || dev || (!isPreview && manager.liveFlavorID == ThemeCatalog.noGlow))
            .help(dev ? "Use Ctrl-C in the dev terminal to stop this preview." : "Test the configured glow with the microphone.")
    }
}
