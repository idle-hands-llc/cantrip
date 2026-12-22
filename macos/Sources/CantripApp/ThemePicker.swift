import Combine
import Foundation

struct ThemeThumbnail: Decodable {
    struct Reference: Decodable, Hashable {
        let id: String
        let revision: String

        var isCustom: Bool { id.hasPrefix("custom/") }
        var isFingerprint: Bool {
            revision.utf8.count == 64 && revision.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
        }
    }

    enum Status: String, Decodable {
        case unchecked, pending, ready, obsolete
        case failedCheck = "failed_check"
        case unavailableRenderer = "unavailable_renderer"
    }

    let version: Int
    let reference: Reference
    let status: Status
    let path: String?
    let diagnostic: String?

    var imageURL: URL? {
        guard status == .ready, let path, path.hasPrefix("/") else { return nil }
        return URL(fileURLWithPath: path)
    }

    init(reference: Reference, status: Status, diagnostic: String? = nil) {
        self.version = 1
        self.reference = reference
        self.status = status
        self.path = nil
        self.diagnostic = diagnostic
    }

    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        version = try fields.decode(Int.self, forKey: .version)
        reference = try Reference(from: decoder)
        status = try fields.decode(Status.self, forKey: .status)
        path = try fields.decodeIfPresent(String.self, forKey: .path)
        diagnostic = try fields.decodeIfPresent(String.self, forKey: .diagnostic)
    }

    private enum CodingKeys: String, CodingKey { case version, status, path, diagnostic }
}

struct ThemeCatalog: Decodable {
    struct Row: Decodable, Identifiable {
        struct RunningSession: Decodable {
            let status: String
            let error: String?
        }

        let id: String
        let name: String
        let thumbnail: ThemeThumbnail?
        let runningSession: RunningSession?

        init(id: String) {
            self.id = id
            self.name = id.capitalized
            self.thumbnail = nil
            self.runningSession = nil
        }

        init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            id = try fields.decode(String.self, forKey: .id)
            name = try fields.decode(String.self, forKey: .name)
            let result = try? fields.decode(ThemeThumbnail.self, forKey: .thumbnail)
            thumbnail = result?.version == 1 && result?.reference.id == id ? result : nil
            if let session = try fields.decodeIfPresent(RunningSession.self, forKey: .runningSession) {
                runningSession = session
            } else if let error = try fields.decodeIfPresent(String.self, forKey: .error), !error.isEmpty {
                let status = try fields.decodeIfPresent(String.self, forKey: .status) ?? ""
                runningSession = RunningSession(status: status, error: error)
            } else {
                runningSession = nil
            }
        }

        private enum CodingKeys: String, CodingKey {
            case id, name, thumbnail, status, error
            case runningSession = "running_session"
        }
    }

    static let noGlow = "none"

    let builtinStyles: [Row]
    let customStyles: [Row]
    let shortList: [String]?
    let configuredStyle: String?
    let missingConfiguredStyle: String?
    let configurationError: String?
    let discoveryError: String?

    var rows: [Row] { builtinStyles + customStyles }

    func missingFlavor(legacyCurrent: String?) -> String? {
        if let missingConfiguredStyle { return missingConfiguredStyle }
        guard configuredStyle == nil, discoveryError == nil,
              let legacyCurrent, legacyCurrent.hasPrefix("custom/"),
              !customStyles.contains(where: { $0.id == legacyCurrent }) else { return nil }
        return legacyCurrent
    }

    func shortRows(legacyCurrent: String?) -> [Row] {
        let rows = self.rows
        if let shortList {
            return shortList.compactMap { id in rows.first { $0.id == id } }
        }
        // A legacy CLI cannot supply MRU order. Retain its built-in order and any known current row.
        let current = rows.first { $0.id == legacyCurrent }
        return Array(((current.map { [$0] } ?? []) + builtinStyles.filter { $0.id != current?.id }).prefix(7))
    }

    private enum CodingKeys: String, CodingKey {
        case builtinStyles = "builtin_styles"
        case customStyles = "custom_styles"
        case shortList = "short_list"
        case configuredStyle = "configured_style"
        case missingConfiguredStyle = "missing_configured_style"
        case configurationError = "configuration_error"
        case discoveryError = "discovery_error"
    }

    static let fallback = ThemeCatalog(builtinStyles: [
        "horizon", "orbit", "prism", "opal", "notch", "scope", "lissajous", "orb",
        "spectra", "sparks", "northern", "tide", "halftone", "tesla", "tally", "viewfinder", "console"
    ].map(Row.init(id:)), customStyles: [], shortList: nil, configuredStyle: nil,
       missingConfiguredStyle: nil, configurationError: nil, discoveryError: nil)
}

enum ThemePickerSurface: Hashable { case panel, window, gallery }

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
    enum PreviewAction { case start, stop }

    private struct Selection {
        let id: String
        let versioned: Bool
    }

    private struct SaveReply: Decodable {
        let saved: Bool
        let reloaded: Bool
        let error: String?
        let thumbnail_request: ThemeThumbnail.Reference?
    }

    private struct PreviewReply: Decodable {
        struct Session: Decodable {
            let daemon_id: String
            let session: UInt64
            let acquired: Bool

            var stopArguments: [String] { ["preview", "stop", "--if-session", daemon_id, String(session)] }
        }
        let preview_session: Session?
    }

    private let run: ([String]) async -> CantripCLI.Result
    private let usesVersionedSelection: () -> Bool
    private let liveID: () -> String?
    private let canPreview: () -> Bool
    private let selectionSaved: (ThemeThumbnail.Reference?) -> Void
    private let reportSaving: (String?) -> Void
    private let reportSelection: (String?) -> Void
    private let reportWarning: (String?) -> Void
    private let reportPreview: (String?) -> Void
    private var surfaces: Set<ThemePickerSurface> = []
    private var pendingSelection: Selection?
    private var savingID: String?
    private var previewIntent: UInt64 = 0
    private var selectionPreviewIntent: UInt64?
    private var pendingStart: (intent: UInt64, savedID: String?)?
    private var manualStopQueued = false
    private var closeStopQueued = false
    private var previewRunning = false
    private var acquiredSession: PreviewReply.Session?

    init(run: @escaping ([String]) async -> CantripCLI.Result, usesVersionedSelection: @escaping () -> Bool,
         liveID: @escaping () -> String?, canPreview: @escaping () -> Bool,
         selectionSaved: @escaping (ThemeThumbnail.Reference?) -> Void, reportSaving: @escaping (String?) -> Void = { _ in },
         reportSelection: @escaping (String?) -> Void, reportWarning: @escaping (String?) -> Void = { _ in },
         reportPreview: @escaping (String?) -> Void) {
        self.run = run
        self.usesVersionedSelection = usesVersionedSelection
        self.liveID = liveID
        self.canPreview = canPreview
        self.selectionSaved = selectionSaved
        self.reportSaving = reportSaving
        self.reportSelection = reportSelection
        self.reportWarning = reportWarning
        self.reportPreview = reportPreview
    }

    func open(_ surface: ThemePickerSurface) { surfaces.insert(surface) }

    func close(_ surface: ThemePickerSurface) {
        // Closing the gallery ends its preview even if the panel window stays open behind it.
        guard surfaces.remove(surface) != nil, surfaces.isEmpty || surface == .gallery else { return }
        previewIntent &+= 1
        selectionPreviewIntent = nil
        pendingStart = nil
        closeStopQueued = true
        runPreviewCommands()
    }

    func select(_ id: String) {
        guard !surfaces.isEmpty else { return }
        let coalesced = id == (pendingSelection?.id ?? savingID)
        // Renew invalidated preview intent without repeating the save.
        guard !coalesced || selectionPreviewIntent != previewIntent else { return }
        previewIntent &+= 1
        selectionPreviewIntent = previewIntent
        pendingStart = nil
        if id == ThemeCatalog.noGlow {
            closeStopQueued = true
            runPreviewCommands()
        }
        guard !coalesced else { return }
        pendingSelection = Selection(id: id, versioned: usesVersionedSelection())
        reportSelection(nil)
        reportWarning(nil)
        reportPreview(nil)
        reportSaving(id)
        runSaves()
    }

    func preview(_ action: PreviewAction) {
        guard !surfaces.isEmpty else { return }
        previewIntent &+= 1
        switch action {
        case .start: pendingStart = (previewIntent, nil)
        case .stop:
            pendingStart = nil
            manualStopQueued = true
        }
        runPreviewCommands()
    }

    private func runSaves() {
        guard savingID == nil, let selection = pendingSelection else { return }
        pendingSelection = nil
        savingID = selection.id
        Task {
            await save(selection)
            savingID = nil
            if pendingSelection == nil {
                reportSaving(nil)
                runPreviewCommands()
            } else {
                runSaves()
            }
        }
    }

    private func runPreviewCommands() {
        guard !previewRunning else { return }
        previewRunning = true
        Task {
            while true {
                if manualStopQueued {
                    manualStopQueued = false
                    await stopPreview(["preview", "stop"])
                } else if closeStopQueued {
                    closeStopQueued = false
                    if let session = acquiredSession { await stopPreview(session.stopArguments) }
                } else if savingID == nil, pendingSelection == nil, let start = pendingStart {
                    pendingStart = nil
                    guard !surfaces.isEmpty, canPreview(), start.intent == previewIntent else { continue }
                    await startPreview(intent: start.intent, savedID: start.savedID)
                } else {
                    break
                }
            }
            previewRunning = false
        }
    }

    private func save(_ selection: Selection) async {
        let id = selection.id
        let versioned = selection.versioned
        let result = await run(["config", "set", "glow_style", id] + (versioned ? ["--json"] : []))
        let reply = versioned ? try? JSONDecoder().decode(SaveReply.self, from: result.output) : nil
        let saved = reply?.saved ?? (!versioned && result.error == nil)
        if saved {
            let reference = reply?.thumbnail_request
            selectionSaved(reference?.id == id && reference?.isCustom == true ? reference : nil)
        }
        guard pendingSelection == nil else { return }
        let error = reply?.error ?? result.error
        guard saved else {
            reportSelection(error.map { "Could not save \(id): \($0)" }
                ?? "Cantrip did not confirm saving \(id). Refresh the catalog and try again.")
            return
        }
        guard reply?.reloaded != false else {
            if let error { reportSelection("Saved \(id), but Cantrip could not reload it: \(error)") }
            else { reportPreview("Saved \(id). Start Cantrip to preview it live.") }
            return
        }
        reportWarning(error)
        if !surfaces.isEmpty, let intent = selectionPreviewIntent, intent == previewIntent {
            pendingStart = (intent, id)
        }
    }

    private func startPreview(intent: UInt64, savedID: String?) async {
        if let savedID {
            guard let live = liveID() else {
                reportPreview("Saved \(savedID), but the daemon has not confirmed the live flavor. Refresh or restart Cantrip.")
                return
            }
            guard live == savedID else {
                reportSelection("Saved \(savedID), but the daemon is using \(live). Check CANTRIP_GLOW_STYLE or restart Cantrip.")
                return
            }
            guard savedID != ThemeCatalog.noGlow else { return }
        }
        let result = await run(["preview", "start"])
        // A superseded refresh may return no session while our old capture is still active.
        if result.error == nil, let reply = try? JSONDecoder().decode(PreviewReply.self, from: result.output),
           let session = reply.preview_session, session.acquired, !session.daemon_id.isEmpty, session.session != 0 {
            acquiredSession = session
        }
        guard !surfaces.isEmpty, intent == previewIntent else { return }
        reportPreview(result.error.map { detail in
            if let savedID { return "Saved \(savedID); preview unavailable: \(detail)" }
            return "Preview: \(detail)"
        })
    }

    private func stopPreview(_ arguments: [String]) async {
        let result = await run(arguments)
        if result.error == nil { acquiredSession = nil }
        reportPreview(result.error.map { "Could not stop preview: \($0)" })
    }
}

@MainActor
final class ThemePickerCatalog: ObservableObject {
    private struct Job {
        let reference: ThemeThumbnail.Reference
        let retry: Bool
        let fromSave: Bool
    }

    @Published private(set) var catalog: ThemeCatalog?
    @Published private(set) var isLoading = false
    @Published private(set) var error: String?
    @Published private var results: [ThemeThumbnail.Reference: (thumbnail: ThemeThumbnail, completion: UInt64)] = [:]
    @Published private var pending: Set<ThemeThumbnail.Reference> = []
    private let run: ([String]) async -> CantripCLI.Result
    private var surfaces: Set<ThemePickerSurface> = []
    private var generation: UInt64 = 0
    private var completion: UInt64 = 0
    private var listRunning = false
    private var listQueued = false
    private var scheduleBuiltinsAfterList = false
    private var pendingCustomRefresh: Task<Void, Never>?
    private var jobs: [Job] = []
    private var drawing = false
    private var missingImages: [ThemeThumbnail.Reference: URL] = [:]

    init(run: @escaping ([String]) async -> CantripCLI.Result) { self.run = run }

    func open(_ surface: ThemePickerSurface) {
        surfaces.insert(surface)
        refresh()
        scheduleBuiltins()
    }

    func close(_ surface: ThemePickerSurface) {
        guard surfaces.remove(surface) != nil, surfaces.isEmpty else { return }
        generation &+= 1
        listQueued = false
        scheduleBuiltinsAfterList = false
        isLoading = false
        error = nil
        catalog = nil
        results.removeAll()
        missingImages.removeAll()
        schedulePendingCustomRefresh()
    }

    func refresh(afterChange: Bool = false) { refresh(afterChange: afterChange, passive: false) }

    private func refresh(afterChange: Bool = false, passive: Bool) {
        guard !surfaces.isEmpty else { return }
        if !passive { scheduleBuiltinsAfterList = true }
        if listRunning {
            if afterChange || !isLoading { listQueued = true }
            isLoading = true
            return
        }
        listRunning = true
        isLoading = true
        Task {
            repeat {
                listQueued = false
                guard !surfaces.isEmpty else { break }
                let generation = self.generation
                let completionAtRequest = completion
                let result = await run(["theme", "list", "--json"])
                guard generation == self.generation, !listQueued else { continue }
                let listed = result.error == nil ? try? JSONDecoder().decode(ThemeCatalog.self, from: result.output) : nil
                let references = Set(listed?.rows.compactMap { $0.thumbnail?.reference } ?? [])
                results = results.filter { references.contains($0.key) && $0.value.completion > completionAtRequest }
                missingImages = missingImages.filter { references.contains($0.key) }
                catalog = listed
                error = listed == nil ? (result.error ?? "Invalid theme catalog. Check that the Cantrip app and CLI match.") : nil
            } while listQueued && !surfaces.isEmpty
            listRunning = false
            isLoading = false
            if scheduleBuiltinsAfterList { scheduleBuiltins() }
            scheduleBuiltinsAfterList = false
            schedulePendingCustomRefresh()
        }
    }

    private func schedulePendingCustomRefresh() {
        guard !surfaces.isEmpty,
              catalog?.customStyles.contains(where: { $0.thumbnail?.status == .pending }) == true else {
            pendingCustomRefresh?.cancel()
            pendingCustomRefresh = nil
            return
        }
        guard pendingCustomRefresh == nil else { return }
        pendingCustomRefresh = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(2)) } catch { return }
            guard let self else { return }
            pendingCustomRefresh = nil
            refresh(passive: true)
        }
    }

    func thumbnail(for row: ThemeCatalog.Row) -> ThemeThumbnail? {
        guard let listed = row.thumbnail else { return nil }
        let key = listed.reference
        if pending.contains(key), listed.status != .ready {
            return ThemeThumbnail(reference: key, status: .pending)
        }
        return listed.status == .ready ? listed : results[key]?.thumbnail ?? listed
    }

    var customRenderRequests: [ThemeThumbnail.Reference] {
        (catalog?.customStyles ?? []).compactMap { row in
            guard let thumbnail = thumbnail(for: row), thumbnail.reference.isCustom, thumbnail.reference.isFingerprint,
                  [.unchecked, .failedCheck, .unavailableRenderer].contains(thumbnail.status) else { return nil }
            return thumbnail.reference
        }
    }

    func renderCustom(_ displayed: [ThemeThumbnail.Reference]) {
        guard surfaces.contains(.gallery) else { return }
        let eligible = Set(customRenderRequests)
        enqueue(displayed.filter { eligible.contains($0) }.map { Job(reference: $0, retry: true, fromSave: false) })
    }

    func selectionSaved(_ reference: ThemeThumbnail.Reference?) {
        refresh(afterChange: true)
        guard let reference, reference.isCustom, reference.isFingerprint else { return }
        if let row = row(for: reference), thumbnail(for: row)?.status == .ready { return }
        enqueue([Job(reference: reference, retry: false, fromSave: true)])
    }

    var canRetryBuiltins: Bool {
        visibleBuiltins.contains { row in
            guard let status = thumbnail(for: row)?.status else { return false }
            return status == .failedCheck || status == .unavailableRenderer
        }
    }

    func retryBuiltins() { scheduleBuiltins(retry: true) }

    func imageMissing(reference: ThemeThumbnail.Reference, url: URL) {
        guard let row = row(for: reference), thumbnail(for: row)?.imageURL == url, missingImages[reference] != url else { return }
        missingImages[reference] = url
        refresh(afterChange: true)
    }

    private func row(for reference: ThemeThumbnail.Reference) -> ThemeCatalog.Row? {
        catalog?.rows.first { $0.thumbnail?.reference == reference }
    }

    private var visibleBuiltins: [ThemeCatalog.Row] {
        guard let catalog else { return [] }
        if surfaces.contains(.gallery) { return catalog.builtinStyles }
        return catalog.shortRows(legacyCurrent: nil).filter { !$0.id.hasPrefix("custom/") }
    }

    private func scheduleBuiltins(retry: Bool = false) {
        enqueue(visibleBuiltins.compactMap { row in
            guard let thumbnail = thumbnail(for: row), thumbnail.reference.isFingerprint, !thumbnail.reference.isCustom else { return nil }
            switch thumbnail.status {
            case .unchecked, .pending: break
            case .failedCheck, .unavailableRenderer: guard retry else { return nil }
            default: return nil
            }
            return Job(reference: thumbnail.reference, retry: retry, fromSave: false)
        })
    }

    private func enqueue(_ newJobs: [Job]) {
        for job in newJobs where pending.insert(job.reference).inserted { jobs.append(job) }
        guard !drawing, !jobs.isEmpty else { return }
        drawing = true
        Task(priority: .utility) {
            while !jobs.isEmpty {
                let job = jobs.removeFirst()
                let key = job.reference
                let stillWanted = key.isCustom ? row(for: key) != nil : visibleBuiltins.contains { $0.thumbnail?.reference == key }
                guard job.fromSave || stillWanted else { pending.remove(key); continue }
                var arguments = ["theme", "thumbnail", key.id, "--revision", key.revision]
                if key.isCustom { arguments.append("--allow-custom") }
                if job.retry { arguments.append("--retry") }
                let result = await run(arguments)
                pending.remove(key)
                guard row(for: key) != nil else { continue }
                let thumbnail = try? JSONDecoder().decode(ThemeThumbnail.self, from: result.output)
                if let thumbnail, thumbnail.version == 1, thumbnail.reference != key { continue }
                let finished: ThemeThumbnail
                if result.error == nil, let thumbnail, thumbnail.version == 1,
                   thumbnail.status != .ready || thumbnail.imageURL != nil {
                    if thumbnail.status == .obsolete { refresh(afterChange: true); continue }
                    finished = thumbnail
                } else {
                    finished = ThemeThumbnail(reference: key, status: .unavailableRenderer,
                        diagnostic: result.error ?? "No matching thumbnail result. Refresh the catalog and retry.")
                }
                completion &+= 1
                results[key] = (finished, completion)
            }
            drawing = false
        }
    }
}
