import Foundation

struct ThemeCatalog: Decodable {
    struct Row: Decodable, Identifiable {
        let id: String
        let name: String
        let status: String
        let error: String?
    }

    let builtinStyles: [Row]
    let customStyles: [Row]

    private enum CodingKeys: String, CodingKey {
        case builtinStyles = "builtin_styles"
        case customStyles = "custom_styles"
    }

    static let fallback = ThemeCatalog(builtinStyles: [
        "horizon", "orbit", "prism", "opal", "notch", "scope", "lissajous", "orb",
        "spectra", "sparks", "northern", "tide", "halftone", "tesla", "tally", "viewfinder", "console"
    ].map { Row(id: $0, name: $0, status: "builtin", error: nil) }, customStyles: [])
}

enum CantripCLI {
    struct Result {
        let output: Data
        let error: String?
        let diagnostic: String
    }

    static func run(binary: String, environment: [String: String], args: [String], captureOutput: Bool = false) async -> Result {
        await withCheckedContinuation { done in
            DispatchQueue.global(qos: .userInitiated).async {
                let process = Process()
                process.executableURL = URL(fileURLWithPath: binary)
                process.arguments = args
                process.environment = environment
                let output = captureOutput ? Pipe() : nil
                let errors = Pipe()
                process.standardOutput = output ?? FileHandle.nullDevice as Any
                process.standardError = errors
                do {
                    try process.run()
                } catch {
                    done.resume(returning: Result(output: Data(), error: "CLI failed: \(error.localizedDescription)", diagnostic: ""))
                    return
                }
                // Drain stdout and stderr concurrently so a large catalog cannot block the process.
                let data = Task { await readOutput(output) }
                let diagnostic = String(decoding: errors.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                process.waitUntilExit()
                let error = process.terminationStatus == 0 ? nil
                    : (diagnostic.isEmpty ? "command failed (exit \(process.terminationStatus))" : diagnostic)
                Task { done.resume(returning: Result(output: await data.value, error: error, diagnostic: diagnostic)) }
            }
        }
    }

    private static func readOutput(_ pipe: Pipe?) async -> Data {
        guard let pipe else { return Data() }
        return await withCheckedContinuation { done in
            DispatchQueue.global(qos: .userInitiated).async {
                done.resume(returning: pipe.fileHandleForReading.readDataToEndOfFile())
            }
        }
    }
}

@MainActor
final class ThemePickerCommands {
    enum PreviewAction: String { case start, stop }

    private struct Selection {
        let id: String
        let intent: UInt64
    }

    private let run: ([String]) async -> String?
    private let configuredID: () -> String
    private let canPreview: () -> Bool
    private let reportSelection: (String?) -> Void
    private let reportPreview: (String?) -> Void
    private var pendingSelection: Selection?
    private var selectionRunning = false
    private var latestSelection: UInt64 = 0
    private var previewIntent: UInt64 = 0
    private var pendingPreview: (action: PreviewAction, intent: UInt64, savedID: String?)?
    private var previewRunning = false
    private var stopQueued = false
    private(set) var panelOpen = false

    init(run: @escaping ([String]) async -> String?, configuredID: @escaping () -> String,
         canPreview: @escaping () -> Bool, reportSelection: @escaping (String?) -> Void,
         reportPreview: @escaping (String?) -> Void) {
        self.run = run
        self.configuredID = configuredID
        self.canPreview = canPreview
        self.reportSelection = reportSelection
        self.reportPreview = reportPreview
    }

    func open() { panelOpen = true }

    func close(pickerPreviewActive: Bool) {
        panelOpen = false
        previewIntent &+= 1
        pendingPreview = nil
        if pickerPreviewActive || previewRunning {
            stopQueued = true
            runPreviews()
        }
    }

    func select(_ id: String) {
        previewIntent &+= 1
        pendingPreview = nil
        latestSelection = previewIntent
        reportSelection(nil)
        pendingSelection = Selection(id: id, intent: previewIntent)
        guard !selectionRunning else { return }
        selectionRunning = true
        Task {
            // Only one CLI can prepare and commit at a time. Keep only the latest waiting intent.
            while let selection = pendingSelection {
                pendingSelection = nil
                let error = await run(["config", "set", "glow_style", selection.id])
                guard selection.intent == latestSelection else { continue }
                if let error {
                    reportSelection("\(selection.id): \(error)")
                } else if configuredID() != selection.id {
                    reportSelection("Saved \(selection.id), but the daemon is using \(configuredID()). Check CANTRIP_GLOW_STYLE or restart Cantrip.")
                } else if panelOpen && selection.intent == previewIntent {
                    pendingPreview = (.start, selection.intent, selection.id)
                    runPreviews()
                }
            }
            selectionRunning = false
        }
    }

    func preview(_ action: PreviewAction) {
        guard panelOpen else { return }
        previewIntent &+= 1
        pendingPreview = (action, previewIntent, nil)
        runPreviews()
    }

    private func runPreviews() {
        guard !previewRunning else { return }
        previewRunning = true
        Task {
            // A close-stop must follow any already dispatched start, even if the panel reopens.
            while stopQueued || pendingPreview != nil {
                if stopQueued {
                    stopQueued = false
                    _ = await run(["preview", "stop"])
                } else if let next = pendingPreview {
                    pendingPreview = nil
                    guard panelOpen, canPreview(), next.intent == previewIntent else { continue }
                    let error = await run(["preview", next.action.rawValue])
                    guard panelOpen, next.intent == previewIntent else { continue }
                    reportPreview(error.map { detail in
                        if let id = next.savedID { return "Saved \(id); preview unavailable: \(detail)" }
                        return "Preview: \(detail)"
                    })
                }
            }
            previewRunning = false
        }
    }
}
