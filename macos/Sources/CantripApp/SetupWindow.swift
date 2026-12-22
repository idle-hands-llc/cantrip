import AppKit
import Combine
import SwiftUI

@MainActor
final class SetupWindow: NSObject, NSWindowDelegate {
    private let setup: SetupLaunch
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 510, height: 565),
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
        window.setContentSize(NSSize(width: 510, height: 565))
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
            VStack(alignment: .leading, spacing: 4) {
                Text("Dictation checklist").font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(setup.isReady ? "Ready to dictate" : "Check or repair what Cantrip needs to dictate.")
            }
            .padding([.horizontal, .top], 24)
            .padding(.bottom, 14)

            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    entryStatus
                    ForEach(SetupLaunch.Step.allCases, id: \.self) { row($0) }
                }
                .padding(.horizontal, 24)
                .padding(.vertical, 14)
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
                Button("Close") { setup.dismiss() }
                    .keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 12)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    @ViewBuilder private var entryStatus: some View {
        if let problem = setup.problem {
            VStack(alignment: .leading, spacing: 6) {
                Text("Setup unavailable").font(.headline).accessibilityAddTraits(.isHeader)
                diagnostic(problem)
                Button("Retry Setup") { Task { await setup.retrySetup() } }
                    .keyboardShortcut(.defaultAction).disabled(setup.isWorking)
            }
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
        return VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: ready ? "checkmark.circle" : "circle")
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text(title(for: step)).font(.headline).accessibilityAddTraits(.isHeader)
            }
            rowBody(step, status: status).padding(.leading, 23)
        }
    }

    @ViewBuilder
    private func rowBody(_ step: SetupLaunch.Step, status: String) -> some View {
        let details = rowDetails(step, status: status)
        if setup.notice == nil, setup.problem == nil, let action = action(for: step) {
            let button = Button(action) { Task { await setup.perform(step) } }.disabled(!setup.canAct)
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    details.frame(minWidth: 180, maxWidth: .infinity, alignment: .leading)
                    button.fixedSize()
                }
                VStack(alignment: .leading, spacing: 5) { details; button }
            }
        } else {
            VStack(alignment: .leading, spacing: 5) {
                details
                if step == .hotkey, setup.notice == nil, setup.problem == nil { hotkeyEditor }
            }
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
                Text(status).fixedSize(horizontal: false, vertical: true)
            }
            if let problem = setup.rowProblems[step] { diagnostic(problem) }
            if setup.activeStep == step, step != .model || setup.model == .idle || setup.model == .ready {
                Text("Working…").font(.caption)
            }
        }
    }

    private var hotkeyEditor: some View {
        ViewThatFits(in: .horizontal) {
            HStack { hotkeyField; saveHotkey }
            VStack(alignment: .leading, spacing: 6) { hotkeyField; saveHotkey }
        }
        .disabled(!setup.canAct)
    }

    private var hotkeyField: some View {
        TextField("Dictation hotkey", text: $setup.hotkey, prompt: Text("CTRL + SPACE"))
            .onSubmit { Task { await setup.perform(.hotkey) } }
    }

    private var saveHotkey: some View {
        Button("Save Hotkey") { Task { await setup.perform(.hotkey) } }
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
            case .needsConfirmation: return ("Choose a shortcut to start and stop dictation, then save it.", false)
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
