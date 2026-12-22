import Foundation

@main
struct ThemePickerProof {
    @MainActor
    static func main() async throws {
        let args = CommandLine.arguments
        try require(args.count == 3, "usage: picker-proof <fixture CLI> <paths.json>")
        let environment = ProcessInfo.processInfo.environment
        let paths = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: URL(fileURLWithPath: args[2])))
        let sources = URL(fileURLWithPath: paths["themes_dir"]!)
        let settings = URL(fileURLWithPath: paths["config_path"]!)
        func run(_ arguments: [String]) async -> CantripCLI.Result {
            await CantripCLI.run(binary: args[1], environment: environment, args: arguments, captureOutput: true)
        }
        func copyTheme(_ name: String) throws {
            try FileManager.default.copyItem(at: sources.appendingPathComponent("portable-pixels.frag"),
                                             to: sources.appendingPathComponent(name + ".frag"))
        }
        func onDisk(_ id: String) throws -> Bool {
            try String(contentsOf: settings, encoding: .utf8).contains("glow_style = \"\(id)\"")
        }
        func reply(_ json: String = "{}", error: String? = nil) -> CantripCLI.Result {
            .init(output: Data(json.utf8), error: error, diagnostic: "")
        }
        try copyTheme("slow")
        try copyTheme("unreloaded")
        try "not valid GLSL;\n".write(to: sources.appendingPathComponent("broken.frag"), atomically: true, encoding: .utf8)
        let warmed = await run(["config", "set", "glow_style", "horizon", "--json"])
        try require(try warmed.error == nil && onDisk("horizon"), "fixture did not start at horizon")

        var selectionError: String?
        var previewError: String?
        var slow: CheckedContinuation<Void, Never>?
        var heldStart: CheckedContinuation<Void, Never>?
        var holdStart = false
        var previewAllowed = true
        var startError: String?
        var requests: [[String]] = []
        var saved: [String] = []
        var authorizations: [ThemeThumbnail.Reference] = []
        var session: UInt64? = 70 // A CLI session predates both picker surfaces.
        var nextSession: UInt64 = 70
        var oldPeer = false
        var activeID = "horizon"
        let picker = ThemePickerCommands(run: { args in
            if args[0] == "config" {
                let id = args[3]
                if id == "custom/slow" { await withCheckedContinuation { slow = $0 } }
                let result = await run(args)
                guard result.error == nil else { return result }
                saved.append(id)
                if id == "custom/unreloaded" {
                    return reply(#"{"saved":true,"reloaded":false,"error":"daemon did not reload"}"#, error: "reload failed")
                }
                activeID = id
                let json = String(decoding: result.output, as: UTF8.self).replacingOccurrences(of: "\"reloaded\": false", with: "\"reloaded\": true")
                return reply(json)
            }
            requests.append(args)
            if args[1] == "start" {
                if let startError { return reply(error: startError) }
                let acquired = session == nil
                if acquired { nextSession += 1; session = nextSession }
                let token = session!
                if holdStart { await withCheckedContinuation { heldStart = $0 } }
                if oldPeer { return reply() }
                return reply("{\"preview_session\":{\"daemon_id\":\"fixture\",\"session\":\(token),\"acquired\":\(acquired)}}")
            }
            if args.count == 2 || args.last == session.map(String.init) { session = nil }
            return reply()
        }, usesVersionedSelection: { true }, liveID: { activeID }, canPreview: { previewAllowed },
           selectionSaved: { if let reference = $0 { authorizations.append(reference) } },
           reportSelection: { selectionError = $0 }, reportPreview: { previewError = $0 })

        picker.open(.panel)
        picker.preview(.start)
        try await eventually { requests.count == 1 }
        picker.close(.panel)
        picker.open(.gallery)
        picker.preview(.stop)
        try await eventually { session == nil }
        try require(requests == [["preview", "start"], ["preview", "stop"]], "adopted an external session or lost manual stop")
        picker.open(.panel)
        picker.select("custom/slow")
        try await eventually { slow != nil }
        picker.select("prism")
        picker.select("orbit")
        picker.close(.panel)
        slow?.resume()
        try await eventually { requests.count == 3 }
        try require(try saved == ["custom/slow", "orbit"] && onDisk("orbit") && session == 71,
                    "closing panel interrupted the gallery, or queued saves ran out of order")
        try require(authorizations.map(\.id) == ["custom/slow"] && authorizations[0].revision.count == 64, "save did not authorize exactly its prepared revision")

        picker.select("custom/broken")
        try await eventually { selectionError?.contains("custom/broken") == true }
        try require(try onDisk("orbit"), "failed preparation changed selection")
        picker.select("custom/unreloaded")
        try await eventually { selectionError?.contains("did not reload") == true }
        try require(try onDisk("custom/unreloaded") && requests.count == 3, "failed reload was treated as live")

        slow = nil
        picker.select("custom/slow")
        try await eventually { slow != nil }
        picker.close(.gallery)
        picker.open(.panel)
        try await eventually { session == nil }
        try require(requests.last == ["preview", "stop", "--if-session", "fixture", "71"], "last close was not conditional")
        slow?.resume()
        try await eventually { authorizations.count == 2 }
        try require(requests.count == 4, "reopening previewed a choice from the old picker")

        holdStart = true
        picker.preview(.start)
        try await eventually { heldStart != nil }
        picker.close(.panel)
        picker.open(.gallery)
        session = 80 // Replacement (or dictation preemption) before the delayed close can stop it.
        holdStart = false
        heldStart?.resume()
        try await eventually { requests.count == 6 }
        try require(requests.last?.last == "72" && session == 80, "late close stopped a replacement")
        picker.preview(.stop)
        try await eventually { session == nil }
        oldPeer = true
        picker.preview(.start)
        try await eventually { session != nil }
        picker.close(.gallery)
        picker.open(.panel)
        try require(requests.count == 8, "old peer close issued stop")
        previewAllowed = false
        picker.select("notch")
        try await eventually { saved.last == "notch" }
        picker.close(.panel)
        picker.open(.gallery)
        previewAllowed = true
        startError = "dictating"
        picker.preview(.start)
        try await eventually { previewError?.contains("dictating") == true }
        try require(requests.suffix(2) == [["preview", "start"], ["preview", "start"]], "dev or dictation work was interrupted")

        try await proveThumbnails(run: run, sources: sources, copyTheme: copyTheme, hasRenderer: paths["app_bundle"] != nil)
        print("Picker proof: serialized saves, shared surfaces, conditional stop, old peers, revision-bound thumbnails and recovery")
    }

    @MainActor
    static func proveThumbnails(run: @escaping ([String]) async -> CantripCLI.Result, sources: URL,
                                copyTheme: (String) throws -> Void, hasRenderer: Bool) async throws {
        var customRequests: [[String]] = []
        var drawCount = 0
        var waiting: CheckedContinuation<Void, Never>?
        var holdFirst = true
        let picker = ThemePickerCatalog(run: { args in
            if args[1] == "thumbnail" { drawCount += 1 }
            if args.contains("--allow-custom") {
                customRequests.append(args)
                if holdFirst {
                    holdFirst = false
                    await withCheckedContinuation { waiting = $0 }
                }
            }
            return await run(args)
        })
        picker.open(.gallery)
        try await eventually { picker.catalog != nil }
        try require(customRequests.isEmpty, "opening executed a custom shader")
        let listed = try JSONSerialization.jsonObject(with: await run(["theme", "list", "--json"]).output) as? [String: Any]
        try require(picker.catalog!.shortRows(legacyCurrent: nil).map(\.id) == listed?["short_list"] as? [String],
                    "picker reordered the CLI short list")
        let rows = picker.catalog!.customStyles
        let broken = rows.first { $0.id == "custom/broken" }!
        let removed = rows.first { $0.id == "custom/slow" }!
        try require(picker.thumbnail(for: broken)?.status == .unchecked, "unchecked revision was not passive")
        picker.renderCustom([broken, removed].compactMap { picker.thumbnail(for: $0)?.reference })
        try await eventually { waiting != nil }
        try FileManager.default.removeItem(at: sources.appendingPathComponent("slow.frag"))
        try copyTheme("new-drop")
        picker.refresh()
        try await eventually { picker.catalog?.customStyles.contains { $0.id == "custom/new-drop" } == true }
        waiting?.resume()
        try await eventually { picker.thumbnail(for: broken)?.status == (hasRenderer ? .failedCheck : .unavailableRenderer) }
        try require(customRequests.map { $0[2] } == ["custom/broken"], "consent included a removed or newly added source")
        try FileManager.default.removeItem(at: sources.appendingPathComponent("broken.frag"))
        try copyTheme("broken")
        picker.refresh()
        try await eventually {
            guard let current = picker.catalog?.customStyles.first(where: { $0.id == broken.id })?.thumbnail?.reference else { return false }
            return current != broken.thumbnail?.reference
        }
        let fixed = picker.catalog!.customStyles.first { $0.id == broken.id }!
        try require(picker.thumbnail(for: fixed)?.status == .unchecked, "old failure leaked into the fixed revision")
        picker.renderCustom([broken.thumbnail!.reference])
        try require(customRequests.count == 1, "obsolete consent was reused for an edit")
        if hasRenderer {
            picker.renderCustom([fixed.thumbnail!.reference])
            try await eventually { picker.thumbnail(for: fixed)?.imageURL != nil }
            let newURL = picker.thumbnail(for: fixed)!.imageURL!
            try require(FileManager.default.fileExists(atPath: newURL.path), "ready thumbnail was not published")
            try require(customRequests.count == 2, "custom render was not isolated to the new consent")
        }
        let previousDraws = drawCount
        picker.close(.gallery)
        try require(picker.catalog == nil, "old selection and thumbnail catalog left visible after close")
        picker.open(.gallery)
        try await eventually { picker.catalog != nil && !picker.isLoading }
        if hasRenderer {
            let warm = picker.catalog!.customStyles.first { $0.id == fixed.id }!
            try require(drawCount == previousDraws && picker.thumbnail(for: warm)?.imageURL != nil, "warm open redrew cached art")
            let orbit = picker.catalog!.builtinStyles.first { $0.id == "orbit" }!
            let url = try requireImage(picker.thumbnail(for: orbit)?.imageURL)
            try FileManager.default.removeItem(at: url)
            picker.imageMissing(reference: orbit.thumbnail!.reference, url: url)
            try await eventually { drawCount > previousDraws && FileManager.default.fileExists(atPath: url.path) }
        }
    }

    static func requireImage(_ url: URL?) throws -> URL {
        guard let url else { throw Failure(message: "expected a cached built-in thumbnail") }
        return url
    }

    @MainActor
    static func eventually(_ condition: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(45)
        while !condition() && Date() < deadline { try await Task.sleep(for: .milliseconds(10)) }
        try require(condition(), "timed out waiting for picker")
    }

    static func require(_ condition: Bool, _ message: String) throws {
        if !condition { throw Failure(message: message) }
    }

    struct Failure: LocalizedError { let message: String; var errorDescription: String? { message } }
}
