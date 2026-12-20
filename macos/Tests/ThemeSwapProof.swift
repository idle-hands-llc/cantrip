import Foundation
import Metal

extension PortableFragmentProof {
    @MainActor
    static func proveThemeSwap(_ device: MTLDevice, _ vertex: MTLFunction, _ horizon: MTLRenderPipelineState,
                               _ translated: String, _ expectedPixels: [UInt8]) async throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false,
                                                attributes: [.posixPermissions: 0o700])
        defer { try? FileManager.default.removeItem(at: folder) }
        let cache = ThemeCache(path: folder.path, identity: String(repeating: "f", count: 64))
        func leaf(_ digit: String) -> String { "probe.\(String(repeating: digit, count: 64)).msl" }
        func write(_ digit: String, _ source: String) throws {
            try require(FileManager.default.createFile(atPath: folder.appendingPathComponent(leaf(digit)).path,
                                                       contents: Data(source.utf8), attributes: [.posixPermissions: 0o600]),
                        "could not write artifact")
        }
        let green = """
            #include <metal_stdlib>
            using namespace metal;
            fragment float4 cantrip_fragment() { return float4(0, 0.25, 0, 0.5); }
            """
        try write("1", translated)
        try write("2", "not valid Metal;")
        try write("3", green)
        try write("4", translated)
        try FileManager.default.createSymbolicLink(at: folder.appendingPathComponent(leaf("5")),
                                                   withDestinationURL: folder.appendingPathComponent(leaf("3")))
        let late = LatePipeline()
        var loads = 0
        var diagnostics: [String] = []
        let themes = OverlayThemes(load: { request in
            loads += 1
            let source = try await Task.detached { try cache.read(request) }.value
            let pipeline = try await GlowPipeline.makeCustom(device: device, vertex: vertex, translatedMSL: source)
            if request.leaf == leaf("4") { await late.hold() }
            return pipeline
        }, diagnose: { diagnostics.append("\($0): \($1)") })
        func frame(_ digit: String? = nil, style: String = "custom/probe", state: String = "listening",
                   session: UInt64? = 1, preview: String? = "dev", client: UInt64 = 1,
                   identity: String? = nil, shader: String? = nil) throws -> Bool {
            var json: [String: Any] = ["state": state, "style": style]
            json["session"] = session
            json["preview"] = preview
            json["shader"] = shader ?? digit.map(leaf)
            json["shader_cache"] = identity ?? cache.identity
            let message = try JSONDecoder().decode(OverlayMessage.self, from: JSONSerialization.data(withJSONObject: json))
            return themes.apply(message, client: client)
        }
        func pixels() throws -> [UInt8] {
            try render(device, pipeline: themes.pipeline ?? horizon, clear: MTLClearColorMake(0, 0, 0, 0))
        }
        let horizonPixels = try pixels()
        try require(try frame("1"), "initial frame not accepted")
        try await eventually { themes.pipeline != nil }
        try require(try pixels() == expectedPixels, "custom swap did not draw translated pixels")
        try FileManager.default.removeItem(at: folder.appendingPathComponent(leaf("1")))
        for _ in 0..<15 { _ = try frame("2") }
        try await eventually { diagnostics.count == 1 }
        try require(loads == 2 && diagnostics[0].contains("custom/probe") && diagnostics[0].contains("Metal compilation"), "failed swap was retried or not diagnosed")
        try require(try pixels() == expectedPixels, "failed hot edit or pruning lost the loaded preview")
        _ = try frame("3")
        try await eventually { (try? pixels()).map { rgba($0, x: 19, y: 27)[1] == 64 } == true }
        try compare(rgba(pixels(), x: 19, y: 27), expected: [0, 64, 0, 128])

        _ = try frame("4")
        try await eventually { late.release != nil }
        // A successful native pipeline completes late, after idle and an old-sender built-in on a new connection.
        try require(try frame(style: "horizon", state: "idle"), "idle not accepted")
        try require(try !frame("3"), "idle generation was resurrected")
        try require(try frame(style: "notch", session: nil, preview: nil, client: 2), "old sender on reconnect was not accepted")
        try require(try !frame("1", session: 5), "superseded connection was accepted")
        late.release?()
        _ = try frame("5", session: 1, preview: nil, client: 2)
        try await eventually { diagnostics.count == 2 }
        try require(try pixels() == horizonPixels, "late success or symlink escaped fallback")
        _ = try frame("3", session: 2, preview: nil, client: 2, identity: String(repeating: "0", count: 64))
        try await eventually { diagnostics.count == 3 }
        try require(try pixels() == horizonPixels, "mismatched cache switched the pipeline")
        _ = try frame(session: 3, preview: nil, client: 2, shader: "../\(leaf("3"))")
        try await eventually { diagnostics.count == 4 }
        try require(try pixels() == horizonPixels, "invalid leaf switched the pipeline")
        _ = try frame("3", session: 4, preview: nil, client: 2)
        try await eventually { themes.pipeline != nil }
        _ = try frame(style: "custom/probe", session: 4, preview: nil, client: 2, shader: "")
        try require(try pixels() == horizonPixels, "empty shader did not clear custom state")
        _ = try frame("2", session: 5, preview: nil, client: 2)
        try await eventually { diagnostics.count == 5 }
        try require(try pixels() == horizonPixels, "ordinary invalid shader failed to draw horizon")
        let daemon: UInt64 = 3
        let demo: UInt64 = 4
        try require(try frame("3", session: 30, preview: nil, client: daemon), "daemon did not take ownership")
        try await eventually { themes.pipeline != nil }
        let daemonPixels = try pixels()
        try require(try frame(style: "notch", session: nil, preview: nil, client: demo), "standalone demo was rejected")
        try require(try pixels() == horizonPixels, "built-in demo retained the daemon's custom pipeline")
        try require(try !frame("3", session: 31, preview: nil, client: daemon), "daemon displaced the running demo")
        try require(try frame(style: "notch", state: "idle", session: nil, preview: nil, client: demo), "demo idle was rejected")
        try require(themes.disconnect(client: demo), "demo disconnect did not clear ownership")
        try require(try frame("3", session: 31, preview: nil, client: daemon), "original daemon connection could not resume")
        try await eventually { themes.pipeline != nil }
        try require(try pixels() == daemonPixels, "resumed daemon did not render its theme")
        print("Metal hot swap: translated and recovered pixels, pruning and stale completion, unsafe paths, daemon resumption after demo disconnect")
    }

    @MainActor
    private static func eventually(_ condition: () -> Bool) async throws {
        let deadline = Date().addingTimeInterval(5)
        while !condition() && Date() < deadline { try await Task.sleep(for: .milliseconds(10)) }
        try require(condition(), "timed out waiting for theme swap")
    }

    @MainActor
    private final class LatePipeline {
        var release: (() -> Void)?
        func hold() async {
            await withCheckedContinuation { done in release = { done.resume() } }
        }
    }
}
