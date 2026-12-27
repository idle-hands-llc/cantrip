import AppKit
import Combine
import SwiftUI

@MainActor
final class SetupWindow: NSObject, NSWindowDelegate {
    private let setup: SetupLaunch
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 500, height: 590),
                                  styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
    private weak var previousKeyWindow: NSWindow?
    private var hasShown = false
    private var observers: Set<AnyCancellable> = []

    init(setup: SetupLaunch) {
        self.setup = setup
        super.init()
        window.title = "Cantrip Setup"
        window.isReleasedWhenClosed = false
        window.animationBehavior = .none
        let host = NSHostingController(rootView: SetupView(setup: setup))
        host.sizingOptions = []
        window.contentViewController = host
        window.contentMinSize = NSSize(width: 340, height: 390)
        window.setContentSize(NSSize(width: 500, height: 590))
        window.delegate = self
        setup.$isVisible.removeDuplicates().sink { [weak self] visible in
            guard let self else { return }
            if visible {
                self.show()
            } else if self.window.isVisible {
                self.window.orderOut(nil)
                if let previous = self.previousKeyWindow, previous.isVisible { previous.makeKey() }
                NSWindow.leaveDockAfterLastWindow()
            }
        }.store(in: &observers)
        // System Settings covers Setup while someone grants access there, so come back once it is granted.
        setup.$accessibilityGranted.removeDuplicates().scan((false, false)) { ($0.1, $1 == false) }
            .sink { [weak self] wasOff, isOff in
                guard wasOff, !isOff, let self, self.window.isVisible else { return }
                self.window.bringToFront()
            }.store(in: &observers)
        NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification).sink { [weak setup] _ in
            Task { await setup?.refresh() }
        }.store(in: &observers)
    }

    func show() {
        if !window.isVisible {
            previousKeyWindow = NSApp.keyWindow
            if !hasShown {
                window.center()
                hasShown = true
            }
        }
        window.bringToFront()
    }

    func windowDidBecomeKey(_ notification: Notification) {
        Task { await setup.refresh() }
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        setup.dismiss()
        return false
    }
}

private struct SetupView: View {
    @ObservedObject var setup: SetupLaunch
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    SetupHero(progress: progress, title: headline, detail: summary, hotkey: setup.isReady ? activeHotkey : nil)
                        .animation(reduceMotion ? nil : .smooth(duration: 0.5), value: progress)
                    entryStatus
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(SetupLaunch.Step.allCases, id: \.self) { step in
                            if step != SetupLaunch.Step.allCases.first { Divider().padding(.leading, 54) }
                            row(step)
                        }
                    }
                    .setupCard()
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .scrollIndicators(.visible)
            .scrollIndicatorsFlash(onAppear: true)
            .accessibilityLabel("Setup checks")
            Divider()

            HStack {
                if setup.canContinue {
                    Button("Save Setup Progress") { Task { await setup.continueSetup() } }
                        .keyboardShortcut(.defaultAction)
                }
                Spacer()
                Button(setup.isReady ? "Done" : "Close") { setup.dismiss() }
                    .keyboardShortcut(.cancelAction)
            }
            .controlSize(.large)
            .padding(.horizontal, 20)
            .padding(.vertical, 12)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .tint(SetupStyle.violet)
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didResignKeyNotification)) { _ in setup.stopRecordingHotkey() }
    }

    private var readyCount: Int { SetupLaunch.Step.allCases.count { state(for: $0).1 } }

    /// The glow only closes once everything is ready, even if every row passes on its own.
    private var progress: Double {
        setup.isReady ? 1 : min(0.92, Double(readyCount) / Double(SetupLaunch.Step.allCases.count))
    }

    private var headline: String {
        if setup.isReady { return "Ready to dictate" }
        if setup.problem != nil { return "Setup hit a problem" }
        return setup.notice == nil ? "Set up Cantrip" : "Setup has changed"
    }

    private var summary: String {
        if setup.isReady { return "Press to start, then again to insert the text." }
        return "\(readyCount) of \(SetupLaunch.Step.allCases.count) checks ready"
    }

    private var activeHotkey: String? {
        if case .active(let binding) = setup.hotkeyState { return binding }
        return nil
    }

    @ViewBuilder private var entryStatus: some View {
        if let problem = setup.problem {
            VStack(alignment: .leading, spacing: 6) {
                Text("Setup unavailable").font(.headline).accessibilityAddTraits(.isHeader)
                diagnostic(problem)
                Button("Retry Setup") { Task { await setup.retrySetup() } }
                    .keyboardShortcut(.defaultAction).disabled(setup.isWorking)
            }
            .padding(14)
            .setupCard()
        } else if let notice = setup.notice {
            VStack(alignment: .leading, spacing: 6) {
                switch notice {
                case .upgrade(let message): upgrade("Setup changes available", message: message)
                case .requiredUpgrade(let message): upgrade("Setup required before dictation", message: message)
                case .readOnly(let message):
                    Text("Setup is read-only").font(.headline).accessibilityAddTraits(.isHeader)
                    diagnostic(message)
                }
            }
            .padding(14)
            .setupCard()
        } else if setup.isWorking, setup.activeStep == nil {
            Text("Checking setup…")
        }
    }

    private func upgrade(_ title: String, message: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.headline).accessibilityAddTraits(.isHeader)
            diagnostic(message)
            Button("Apply Setup Changes") { Task { await setup.applyUpgrade() } }
                .keyboardShortcut(.defaultAction).disabled(setup.isWorking)
        }
    }

    private func row(_ step: SetupLaunch.Step) -> some View {
        let (status, ready) = state(for: step)
        return HStack(alignment: .top, spacing: 12) {
            Image(systemName: symbol(for: step))
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(ready ? AnyShapeStyle(.white) : AnyShapeStyle(.secondary))
                .frame(width: 30, height: 30)
                .background(ready ? AnyShapeStyle(SetupStyle.violet.gradient) : AnyShapeStyle(.quaternary), in: RoundedRectangle(cornerRadius: 8))
                .accessibilityHidden(true)
            rowBody(step, status: status, ready: ready)
        }
        .padding(12)
    }

    @ViewBuilder
    private func rowBody(_ step: SetupLaunch.Step, status: String, ready: Bool) -> some View {
        let details = VStack(alignment: .leading, spacing: 2) {
            Text(title(for: step)).font(.headline).accessibilityAddTraits(.isHeader)
            rowDetails(step, status: status)
        }
        let canRepair = setup.notice == nil && setup.problem == nil
        if canRepair, let action = action(for: step) {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 12) {
                    details.frame(minWidth: 180, idealWidth: 180, maxWidth: .infinity, alignment: .leading)
                    actionButton(action, step).fixedSize()
                }
                VStack(alignment: .leading, spacing: 8) { details; actionButton(action, step) }
            }
        } else {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 10) {
                    details.frame(maxWidth: .infinity, alignment: .leading)
                    if step == .hotkey, canRepair {
                        if setup.isRecordingHotkey || setup.rowProblems[.hotkey] != nil {
                            Button("Cancel") { setup.cancelHotkeyChange() }
                                .accessibilityLabel("Cancel hotkey change").disabled(!setup.canAct)
                        } else if activeHotkey != nil {
                            Button("Change") { setup.startRecordingHotkey() }
                                .accessibilityLabel("Change hotkey").disabled(!setup.canAct)
                        }
                    }
                    if ready {
                        Image(systemName: "checkmark.circle.fill")
                            .font(.title3)
                            .foregroundStyle(.white, .green)
                            .accessibilityHidden(true)
                    }
                }
                .frame(minHeight: 30)
                if step == .hotkey, canRepair, setup.isRecordingHotkey || !ready { hotkeyEditor }
            }
        }
    }

    /// Only the next unfinished step stands out.
    @ViewBuilder
    private func actionButton(_ label: String, _ step: SetupLaunch.Step) -> some View {
        let button = Button(label) { Task { await setup.perform(step) } }.disabled(!setup.canAct)
        if step == SetupLaunch.Step.allCases.first(where: { !state(for: $0).1 }) {
            button.buttonStyle(.borderedProminent)
        } else {
            button
        }
    }

    private func symbol(for step: SetupLaunch.Step) -> String {
        switch step {
        case .microphone: return "mic.fill"
        case .accessibility: return "accessibility"
        case .hotkey: return "keyboard.fill"
        case .model: return "waveform"
        case .loginItem: return "power"
        }
    }

    private func rowDetails(_ step: SetupLaunch.Step, status: String) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            if step == .model, case .downloading(let fraction) = setup.model {
                if reduceMotion {
                    Text("Downloading model… \(fraction.formatted(.percent.precision(.fractionLength(0))))")
                        .monospacedDigit()
                } else {
                    ProgressView("Downloading model…", value: fraction).controlSize(.small)
                }
            } else if step == .model && modelFailed {
                diagnostic(status)
            } else if step == .hotkey, case .inactive = setup.hotkeyState {
                diagnostic(status)
            } else {
                Text(status).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            if let problem = setup.rowProblems[step] { diagnostic(problem) }
            if setup.activeStep == step, step != .model || setup.model == .idle || setup.model == .ready {
                Text("Working…").font(.caption)
            }
        }
    }

    private var hotkeyEditor: some View {
        VStack(alignment: .leading, spacing: 6) {
            ViewThatFits(in: .horizontal) {
                HStack { hotkeyRecorder; useHotkey }
                VStack(alignment: .leading, spacing: 6) { hotkeyRecorder; useHotkey }
            }
            if setup.isRecordingHotkey {
                Text(setup.recordingProblem ?? "Press Esc to cancel.").font(.callout).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .disabled(!setup.canAct)
    }

    private var hotkeyRecorder: some View {
        let symbols = setup.isRecordingHotkey ? setup.heldModifiers : HostBridge.hotkeySymbols(setup.hotkey)
        let caps = symbols.isEmpty ? nil : HotkeyCaps(symbols: symbols)
        let hint = Text(setup.isRecordingHotkey ? (symbols.isEmpty ? "Press your shortcut…" : "…") : "Click to change")
            .foregroundStyle(.secondary)
        return Button { setup.startRecordingHotkey() } label: {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) { caps; hint.fixedSize() }
                caps // A long shortcut leaves no room for the hint in a narrow window.
            }
            .padding(.horizontal, 10)
            .frame(minWidth: 190, minHeight: 40, alignment: .leading)
            .background(.background, in: RoundedRectangle(cornerRadius: 9))
            .overlay {
                RoundedRectangle(cornerRadius: 9)
                    .strokeBorder(setup.isRecordingHotkey ? AnyShapeStyle(SetupStyle.violet) : AnyShapeStyle(.tertiary),
                                  lineWidth: setup.isRecordingHotkey ? 2 : 1)
            }
            .contentShape(RoundedRectangle(cornerRadius: 9))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(setup.isRecordingHotkey ? "Recording. Press your shortcut, or Escape to cancel."
            : "Dictation hotkey, \(HostBridge.hotkeySymbols(setup.hotkey)). Press to change.")
    }

    @ViewBuilder private var useHotkey: some View {
        if !setup.isRecordingHotkey {
            actionButton("Use \(HostBridge.hotkeySymbols(setup.hotkey))", .hotkey).fixedSize()
        }
    }

    private func diagnostic(_ value: String) -> some View {
        Text(value).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
    }

    private func title(for step: SetupLaunch.Step) -> String {
        switch step {
        case .microphone: return "Microphone"
        case .accessibility: return "Accessibility"
        case .hotkey: return "Hotkey"
        case .model: return "Model"
        case .loginItem: return "Login Item"
        }
    }

    private var modelFailed: Bool {
        if case .failed = setup.model { return true }
        return false
    }

    private func state(for step: SetupLaunch.Step) -> (String, Bool) {
        switch step {
        case .microphone:
            switch setup.microphone {
            case .authorized: return ("Access allowed", true)
            case .notDetermined: return ("Allow Cantrip to listen when you dictate.", false)
            case .denied: return ("Access is off. Allow Cantrip in System Settings.", false)
            case .restricted: return ("macOS restricts microphone access on this Mac.", false)
            case nil: return ("Checking microphone access…", false)
            }
        case .accessibility:
            switch setup.accessibilityGranted {
            case true?: return ("Access allowed", true)
            case false?: return ("Allow Cantrip to listen for your hotkey and paste transcripts.", false)
            case nil: return ("Checking Accessibility…", false)
            }
        case .hotkey:
            switch setup.hotkeyState {
            case .checking: return ("Checking the hotkey…", false)
            case .needsConfirmation: return ("Choose the shortcut that starts and stops dictation.", false)
            case .waiting: return ("Saved, waiting for Cantrip to start", false)
            case .inactive(let reason): return (reason, false)
            case .active(let binding): return ("Listening for \(HostBridge.hotkeySymbols(binding))", true)
            }
        case .model:
            switch setup.model {
            case .idle: return ("Parakeet runs on this Mac. The first download requires internet access.", false)
            case .downloading: return ("Downloading model…", false)
            case .loading: return ("Loading model…", false)
            case .ready: return ("Speech model loaded", true)
            case .failed(let reason): return ("Could not load the speech model. Check internet access and free disk space, then retry. \(reason)", false)
            case nil: return ("Checking the speech model…", false)
            }
        case .loginItem:
            switch setup.loginStatus {
            case .enabled: return ("Start at login enabled", true)
            case .requiresApproval: return ("Approval required. Allow Cantrip in Login Items.", false)
            case .notRegistered: return ("Start Cantrip when you log in so your hotkey is available.", false)
            case nil: return ("Checking the login item…", false)
            }
        }
    }

    private func action(for step: SetupLaunch.Step) -> String? {
        switch step {
        case .microphone:
            switch setup.microphone {
            case .notDetermined: return "Request Microphone Access"
            case .denied, .restricted: return "Open Microphone Settings"
            default: return nil
            }
        case .accessibility: return setup.accessibilityGranted == false ? "Enable Accessibility" : nil
        case .hotkey: return nil
        case .model:
            if setup.model == .idle { return "Download Model" }
            if modelFailed { return "Retry Model Load" }
            return nil
        case .loginItem:
            switch setup.loginStatus {
            case .requiresApproval: return "Open Login Items"
            case .notRegistered: return "Enable Start at Login"
            default: return nil
            }
        }
    }
}

private enum SetupStyle {
    static let violet = Color(red: 0.45, green: 0.33, blue: 0.95)
    static let glow = [Color(red: 0.45, green: 0.66, blue: 1), Color(red: 0.73, green: 0.65, blue: 1), Color(red: 0.95, green: 0.93, blue: 1)]
}

private extension View {
    func setupCard() -> some View {
        frame(maxWidth: .infinity, alignment: .leading)
            .background(.quinary, in: RoundedRectangle(cornerRadius: 12))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(.quaternary))
    }
}

/// A small screen whose edge lights up as checks pass, like the glow around the real one while dictating.
private struct SetupHero: View {
    let progress: Double
    let title: String
    let detail: String
    let hotkey: String?

    var body: some View {
        VStack(spacing: 10) {
            CantripMark(bars: CantripMark.iconBars)
                .stroke(.white.opacity(progress == 1 ? 1 : 0.7), style: StrokeStyle(lineWidth: 5.4, lineCap: .round, lineJoin: .round))
                .frame(width: 65, height: 52)
                .shadow(color: SetupStyle.glow[1].opacity(progress), radius: 12)
                .accessibilityHidden(true)
            Text(title).font(.title2.bold()).accessibilityAddTraits(.isHeader)
            if let hotkey { HotkeyCaps(symbols: HostBridge.hotkeySymbols(hotkey), ink: .white) }
            Text(detail).foregroundStyle(.white.opacity(0.72))
        }
        .multilineTextAlignment(.center)
        .foregroundStyle(.white)
        .padding(.vertical, 26)
        .padding(.horizontal, 24)
        .frame(maxWidth: .infinity)
        .background {
            ZStack {
                RoundedRectangle(cornerRadius: 16)
                    .fill(LinearGradient(colors: [Color(red: 0.14, green: 0.14, blue: 0.19), Color(red: 0.05, green: 0.05, blue: 0.08)],
                                         startPoint: .top, endPoint: .bottom))
                RoundedRectangle(cornerRadius: 10).stroke(.white.opacity(0.10), lineWidth: 2).padding(8)
                edge(10).blur(radius: 9).opacity(0.7)
                edge(2.5)
            }
            .clipShape(RoundedRectangle(cornerRadius: 16))
        }
    }

    private func edge(_ width: CGFloat) -> some View {
        RoundedRectangle(cornerRadius: 10)
            .trim(from: 0, to: progress)
            .stroke(LinearGradient(colors: SetupStyle.glow, startPoint: .bottomLeading, endPoint: .topTrailing),
                    style: StrokeStyle(lineWidth: width, lineCap: .round))
            .padding(8)
    }
}

private struct HotkeyCaps: View {
    let symbols: String
    var ink = Color.primary

    var body: some View {
        let modifiers = symbols.prefix { "⌃⌥⇧⌘".contains($0) }
        let caps = modifiers.map(String.init) + [String(symbols.dropFirst(modifiers.count))].filter { !$0.isEmpty }
        HStack(spacing: 5) {
            ForEach(caps, id: \.self) { cap in
                Text(cap)
                    .font(.system(.body, design: .rounded).weight(.semibold))
                    .padding(.horizontal, 9)
                    .frame(minWidth: 30, minHeight: 28)
                    .background(ink.opacity(0.13), in: RoundedRectangle(cornerRadius: 7))
                    .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(ink.opacity(0.22)))
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(symbols)
    }
}
