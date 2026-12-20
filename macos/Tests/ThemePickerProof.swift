import Foundation

@main
struct ThemePickerProof {
    @MainActor
    static func main() async throws {
        let args = CommandLine.arguments
        try require(args.count == 3, "usage: picker-proof <fixture CLI> <paths.json>")
        let environment = ProcessInfo.processInfo.environment
        let paths = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: URL(fileURLWithPath: args[2])))
        let settings = URL(fileURLWithPath: try path("config_path"))
        let sources = URL(fileURLWithPath: try path("themes_dir"))
        func path(_ key: String) throws -> String {
            guard let value = paths[key] else { throw Failure(message: "missing \(key) from paths --json") }
            return value
        }
        func run(_ arguments: [String], capture: Bool = false) async -> CantripCLI.Result {
            await CantripCLI.run(binary: args[1], environment: environment, args: arguments, captureOutput: capture)
        }
        func catalog() async throws -> ThemeCatalog {
            let list = await run(["theme", "list", "--json"], capture: true)
            try require(list.error == nil, "theme list failed: \(list.error ?? "")")
            return try JSONDecoder().decode(ThemeCatalog.self, from: list.output)
        }
        func copyTheme(_ id: String) throws {
            try FileManager.default.copyItem(at: sources.appendingPathComponent("portable-pixels.frag"),
                                             to: sources.appendingPathComponent(id + ".frag"))
        }
        func onDisk(_ id: String) throws -> Bool {
            try String(contentsOf: settings, encoding: .utf8).contains("glow_style = \"\(id)\"")
        }
        try copyTheme("slow")
        try copyTheme("unreloaded")
        let initial = await run(["config", "set", "glow_style", "horizon"])
        try require(try initial.error == nil && onDisk("horizon"), "fixture did not start at horizon")
        var confirmed = "horizon"
        var visible = "horizon"
        var devPreview = false
        var selectionError: String?
        var previewError: String?
        var previewFailure: String?
        var slow: CheckedContinuation<Void, Never>?
        var slowPreview: CheckedContinuation<Void, Never>?
        var previewRequests: [String] = []
        let picker = ThemePickerCommands(run: { args in
            if args[0] == "config" {
                let id = args[3]
                if id == "custom/slow" { await withCheckedContinuation { slow = $0 } }
                if let failure = await run(args).error { return failure }
                if id == "custom/unreloaded" { return "cantrip: saved glow_style, but the running daemon did not reload" }
                confirmed = id
            } else {
                previewRequests.append(args[1])
                if let previewFailure, args[1] == "start" { return previewFailure }
                if args[1] == "start", confirmed == "opal", slowPreview == nil {
                    await withCheckedContinuation { slowPreview = $0 }
                }
                let stop = args[1] == "stop" || (args[1] == "toggle" && visible != "horizon")
                visible = stop ? "horizon" : confirmed
            }
            return nil
        }, configuredID: { confirmed }, canPreview: { !devPreview },
           reportSelection: { selectionError = $0 }, reportPreview: { previewError = $0 })

        picker.open()
        picker.select("custom/slow")
        try await eventually { slow != nil }
        picker.select("prism")
        picker.select("orbit")
        try require(confirmed == "horizon" && visible == "horizon", "highlighted an unconfirmed selection")
        slow?.resume()
        try await eventually { visible == "orbit" }
        try require(try onDisk("orbit") && confirmed == "orbit" && previewRequests == ["start"],
                    "slow A beat B or previewed out of order")

        picker.select("custom/broken")
        try await eventually { selectionError?.contains("theme check custom/broken") == true }
        try require(try onDisk("orbit") && confirmed == "orbit", "failed preparation changed the confirmed ID")
        picker.select("custom/unreloaded")
        try await eventually { selectionError?.contains("did not reload") == true }
        try require(try onDisk("custom/unreloaded") && confirmed == "orbit" && visible == "orbit",
                    "saved-but-reload-failed was treated as active")

        slow = nil
        picker.select("custom/slow")
        try await eventually { slow != nil }
        picker.close(pickerPreviewActive: true)
        picker.open()
        try await eventually { visible == "horizon" }
        slow?.resume()
        try await eventually { confirmed == "custom/slow" }
        try require(try onDisk("custom/slow") && visible == "horizon" && previewRequests == ["start", "stop"],
                    "reopening previewed a choice from the old panel")
        picker.select("opal")
        try await eventually { slowPreview != nil }
        picker.close(pickerPreviewActive: false)
        picker.open()
        picker.select("tally")
        slowPreview?.resume()
        try await eventually { visible == "tally" }
        try require(previewRequests.suffix(3) == ["start", "stop", "start"], "in-flight close stop raced a new preview")

        devPreview = true
        picker.select("notch")
        try await eventually { confirmed == "notch" }
        picker.close(pickerPreviewActive: false)
        picker.open()
        try require(visible == "tally", "picker interrupted a development preview")
        devPreview = false

        slowPreview = nil
        picker.select("opal")
        try await eventually { slowPreview != nil }
        try require(visible == "tally", "existing preview disappeared before refresh completed")
        picker.close(pickerPreviewActive: true)
        picker.open()
        let previousRequests = previewRequests.count
        picker.preview(.stop) // The reopened panel still shows STOP PREVIEW.
        slowPreview?.resume()
        try await eventually { previewRequests.count == previousRequests + 2 }
        try require(previewRequests.suffix(2) == ["stop", "stop"] && visible == "horizon",
                    "STOP PREVIEW restarted capture after the close-stop")

        picker.select("custom/unreloaded")
        try await eventually { selectionError?.contains("did not reload") == true }
        let saveFailure = selectionError
        previewFailure = "dictating"
        picker.preview(.start)
        try await eventually { previewError?.contains("dictating") == true }
        previewFailure = nil
        picker.preview(.start)
        try await eventually { visible == "opal" && previewError == nil }
        try require(selectionError == saveFailure, "retry cleared a save failure")

        let before = try await catalog()
        try require(before.customStyles.contains { $0.id == "custom/slow" }, "catalog omitted an existing source")
        try FileManager.default.removeItem(at: sources.appendingPathComponent("slow.frag"))
        try copyTheme("new-drop")
        let after = try await catalog()
        try require(!after.customStyles.contains { $0.id == "custom/slow" } && after.customStyles.contains { $0.id == "custom/new-drop" },
                    "fresh catalog missed a removed or dropped source")

        let sameNames = try JSONDecoder().decode(ThemeCatalog.self, from: Data("""
            {"builtin_styles":[{"id":"horizon","name":"Horizon","status":"builtin"}],"custom_styles":[
            {"id":"custom/long-name-0123456789-0123456789","name":"Same","status":"unchecked"},
            {"id":"custom/same","name":"Same","status":"error","error":"Run theme check"}]}
            """.utf8))
        try require(sameNames.customStyles.count == 2 && Set(sameNames.customStyles.map(\.id)).count == 2,
                    "catalog lost same-name IDs")
        try require(ThemeCatalog.fallback.builtinStyles.count == 17 && ThemeCatalog.fallback.customStyles.isEmpty,
                    "built-in fallback changed")
        print("Picker fixture: ordered saves, confirmed highlight, close/reopen stop without capture restart, fresh catalog, preview-only error recovery")
    }

    @MainActor
    static func eventually(_ condition: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(5)
        while !condition() && Date() < deadline { try await Task.sleep(for: .milliseconds(10)) }
        try require(condition(), "timed out waiting for picker")
    }

    static func require(_ condition: Bool, _ message: String) throws {
        if !condition { throw Failure(message: message) }
    }

    struct Failure: LocalizedError { let message: String; var errorDescription: String? { message } }
}
