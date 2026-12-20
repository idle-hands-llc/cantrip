import AppKit
import Combine
import SwiftUI

@MainActor
final class SetupWindow: NSObject, NSWindowDelegate {
    private let setup: SetupLaunch
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 240),
                                  styleMask: [.titled, .closable], backing: .buffered, defer: false)
    private var observer: AnyCancellable?

    init(setup: SetupLaunch) {
        self.setup = setup
        super.init()
        window.title = "Cantrip Setup"
        window.isReleasedWhenClosed = false
        window.contentViewController = NSHostingController(rootView: SetupView(setup: setup))
        window.delegate = self
        observer = setup.$screen.map { $0 != nil }.removeDuplicates().sink { [weak self] visible in
            guard let self else { return }
            if visible { self.show() } else { self.window.orderOut(nil) }
        }
    }

    func show() {
        if !window.isVisible { window.center() }
        NSApp.activate()
        window.makeKeyAndOrderFront(nil)
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        setup.dismiss()
        return false
    }
}

private struct SetupView: View {
    @ObservedObject var setup: SetupLaunch

    var body: some View {
        if let screen = setup.screen {
            VStack(alignment: .leading, spacing: 14) {
                Text(title(screen)).font(.title2.bold())
                content(screen)
                if let problem = setup.problem {
                    Text(problem).foregroundStyle(.red).textSelection(.enabled)
                }
                HStack {
                    if screen != .complete, !isNewer(screen) {
                        Button(cancelLabel(screen)) { setup.dismiss() }.disabled(setup.busy)
                    }
                    Spacer()
                    if setup.busy, setup.screen != .step(.model) {
                        ProgressView().controlSize(.small)
                    }
                    Button(actionLabel(screen)) { Task { await setup.proceed() } }
                        .keyboardShortcut(.defaultAction)
                        .disabled(setup.busy)
                }
            }
            .padding(24)
            .frame(width: 460)
        }
    }

    @ViewBuilder
    private func content(_ screen: SetupLaunch.Screen) -> some View {
        switch screen {
        case .offer(let message), .incompatible(let message), .newer(let message):
            Text(message)
        case .step(.microphone):
            Text("Allow Cantrip to use your microphone when you dictate.")
        case .step(.accessibility):
            Text("Allow Cantrip to listen for your global shortcut and paste the transcript into the app you were using.")
        case .step(.hotkey):
            Text("Press this shortcut to start or stop recording.")
            TextField("Hotkey", text: $setup.hotkey)
            Text("Example: CTRL + SPACE").font(.caption).foregroundStyle(.secondary)
        case .step(.model):
            Text("Parakeet transcribes speech on this Mac. The first download requires internet access.")
            switch setup.model {
            case .downloading(let fraction): ProgressView("Downloading…", value: fraction)
            case .loading: ProgressView("Loading…")
            case .ready: Label("Speech model ready", systemImage: "checkmark.circle")
            case .failed(let reason): Text("Model failed: \(reason)").foregroundStyle(.red).textSelection(.enabled)
            case nil: EmptyView()
            }
        case .step(.loginItem):
            if setup.model == .ready { Label("Speech model ready", systemImage: "checkmark.circle") }
            Text("Start Cantrip automatically when you log in, so your shortcut is ready to use.")
        case .complete:
            Text("Find Cantrip in the menu bar.")
        case .readLaunchStatus, .readSetupStatus, .prepare, .resume:
            EmptyView()
        }
    }

    private func title(_ screen: SetupLaunch.Screen) -> String {
        switch screen {
        case .offer: return "Setup changes available"
        case .incompatible: return "Setup required before dictation"
        case .newer: return "Setup is from a newer Cantrip"
        case .step(.microphone): return "Microphone"
        case .step(.accessibility): return "Accessibility"
        case .step(.hotkey): return "Dictation hotkey"
        case .step(.model): return "Speech model"
        case .step(.loginItem): return "Start at login"
        case .complete: return "Setup complete"
        case .readLaunchStatus, .readSetupStatus, .prepare, .resume: return "Setup unavailable"
        }
    }

    private func actionLabel(_ screen: SetupLaunch.Screen) -> String {
        if setup.problem != nil { return "Retry" }
        switch screen {
        case .offer, .incompatible: return "Apply"
        case .newer, .complete: return "Done"
        case .step(.microphone), .step(.accessibility): return "Request Access"
        case .step(.hotkey): return "Save and Continue"
        case .step(.model):
            if case .failed = setup.model { return "Retry" }
            if setup.model == .ready { return "Continue" }
            return "Download Model"
        case .step(.loginItem): return "Enable Start at Login"
        case .readLaunchStatus, .readSetupStatus, .prepare, .resume: return "Retry"
        }
    }

    private func cancelLabel(_ screen: SetupLaunch.Screen) -> String {
        switch screen {
        case .offer, .incompatible: return "Later"
        default: return "Close"
        }
    }

    private func isNewer(_ screen: SetupLaunch.Screen) -> Bool {
        if case .newer = screen { return true }
        return false
    }
}
