import Foundation
import Metal

// Standalone GPU test, also runnable with the Command Line Tools alone.
@main
struct PortableFragmentProof {
    static func main() async {
        do {
            try await run()
        } catch {
            FileHandle.standardError.write(Data("\(error.localizedDescription)\n".utf8))
            exit(1)
        }
    }

    static func run() async throws {
        let args = CommandLine.arguments
        #if THEME_SWAP_PROOF
        let hotSwap = args.count > 5 && args[4] == "--hot-swap"
        try require(hotSwap, "usage: proof <EdgeGlow.metal> <artifact directory> <portable-pixels.tsv> --hot-swap <fork IDs...>")
        #else
        try require(args.count == 4, "usage: proof <EdgeGlow.metal> <artifact directory> <portable-pixels.tsv>")
        #endif
        guard let device = MTLCreateSystemDefaultDevice() else { throw Failure("Metal device unavailable") }
        let builtIn = try await device.makeLibrary(source: String(contentsOfFile: args[1], encoding: .utf8), options: nil)
        guard let vertex = builtIn.makeFunction(name: "vertex_fullscreen"),
              let fragment = builtIn.makeFunction(name: "fragment_edge_glow") else { throw Failure("missing built-in shader functions") }
        let horizon = try await device.makeRenderPipelineState(descriptor: GlowPipeline.descriptor(vertex: vertex, fragment: fragment))

        let guide = try String(contentsOfFile: args[2] + "/portable-guide.frag.msl", encoding: .utf8)
        _ = try await GlowPipeline.makeCustom(device: device, vertex: vertex, translatedMSL: guide)
        let probe = try String(contentsOfFile: args[2] + "/portable-pixels.frag.msl", encoding: .utf8)
        let pipeline = try await GlowPipeline.makeCustom(device: device, vertex: vertex, translatedMSL: probe)
        try await expectNativeFailure(device, vertex, source: "not valid Metal;", stage: "Metal compilation (translated MSL)")
        try await expectNativeFailure(device, vertex, source: "#include <metal_stdlib>\nusing namespace metal;\nfragment float4 other() { return float4(0); }", stage: "missing cantrip_fragment")
        try await expectNativeFailure(device, vertex, source: """
            #include <metal_stdlib>
            using namespace metal;
            struct In { float2 uv [[user(unproduced)]]; };
            fragment float4 cantrip_fragment(In in [[stage_in]]) { return float4(in.uv, 0.0, 1.0); }
            """, stage: "Metal pipeline")

        try checkUniformLayout()
        let transparent = try render(device, pipeline: pipeline, clear: MTLClearColorMake(0, 0, 0, 0))
        let composited = try render(device, pipeline: pipeline, clear: MTLClearColorMake(20.0/255, 46.0/255, 71.0/255, 1))
        let samples = try String(contentsOfFile: args[3], encoding: .utf8).split(whereSeparator: \.isNewline)
        var compared = 0
        for row in samples {
            let fields = row.split(whereSeparator: \.isWhitespace)
            if fields.isEmpty || fields[0].hasPrefix("#") { continue }
            let values = fields.compactMap { Int($0) }
            try require(fields.count == 9 && values.count == 9, "bad pixel fixture: \(row)")
            let x = values[0], y = values[1]
            try require((0..<width).contains(x) && (0..<height).contains(y), "pixel coordinates out of range: (\(x), \(y))")
            let raw = rgba(transparent, x: x, y: y)
            let blended = rgba(composited, x: x, y: y)
            print("Metal (\(x), \(y)): premultiplied \(raw), composited \(blended)")
            try compare(raw, expected: Array(values[2..<6]))
            try compare(blended, expected: Array(values[6...8]) + [255])
            compared += 1
        }
        try require(compared > 0, "pixel fixture contains no samples")
        #if THEME_SWAP_PROOF
        for id in args.dropFirst(5) {
            let source = try String(contentsOfFile: args[2] + "/\(id).frag.msl", encoding: .utf8)
            do {
                _ = try await GlowPipeline.makeCustom(device: device, vertex: vertex, translatedMSL: source)
            } catch {
                throw Failure("Metal pipeline for fork of \(id): \(error.localizedDescription)")
            }
            print("Metal pipeline created for fork of \(id)")
        }
        try await proveThemeSwap(device, vertex, horizon, probe, transparent)
        #else
        _ = horizon
        #endif
    }

    static func checkUniformLayout() throws {
        typealias Layout = MemoryLayout<GlowUniforms>
        let offsets: [PartialKeyPath<GlowUniforms>] = [
            \.opacity, \.time, \.level, \.radius, \.style, \.pad0, \.resolution, \.rect, \.accent,
            \.secondary, \.highlight, \.warm, \.bands, \.extra, \.w0, \.w1, \.w2, \.w3, \.w4, \.w5, \.w6, \.w7,
        ]
        try require(Layout.stride == 272 && GlowUniforms.fragmentBufferIndex == 0, "invalid GlowUniforms size or binding")
        try require(offsets.map { Layout.offset(of: $0) ?? -1 } == Array(stride(from: 0, through: 24, by: 4))
            + Array(stride(from: 32, through: 256, by: 16)), "invalid GlowUniforms offsets")
    }

    static func expectNativeFailure(_ device: MTLDevice, _ vertex: MTLFunction, source: String, stage: String) async throws {
        do {
            _ = try await GlowPipeline.makeCustom(device: device, vertex: vertex, translatedMSL: source)
        } catch {
            print("Expected native error: \(error.localizedDescription)")
            try require(error.localizedDescription.contains(stage), "wrong native error stage: \(error)")
            return
        }
        throw Failure("unexpected native success for \(stage)")
    }

    static let width = 128, height = 96

    static func render(_ device: MTLDevice, pipeline: MTLRenderPipelineState, clear: MTLClearColor) throws -> [UInt8] {
        let desc = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .bgra8Unorm, width: width, height: height, mipmapped: false)
        desc.usage = .renderTarget
        desc.storageMode = .shared
        guard let texture = device.makeTexture(descriptor: desc),
              let commands = device.makeCommandQueue()?.makeCommandBuffer() else { throw Failure("could not allocate render target") }
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = texture
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = clear
        guard let encoder = commands.makeRenderCommandEncoder(descriptor: pass) else { throw Failure("could not encode render pass") }

        func color(_ r: Float, _ g: Float, _ b: Float) -> SIMD4<Float> { SIMD4(r/255, g/255, b/255, 1) }
        var uniforms = GlowUniforms(
            opacity: 0.625, time: 1.75, level: 0.5, radius: 4, style: 0, pad0: 0,
            resolution: SIMD2(64, 48), rect: SIMD4(12, 7, 36, 28),
            accent: color(51, 77, 102), secondary: color(153, 51, 26),
            highlight: color(38, 179, 128), warm: color(230, 115, 77),
            bands: SIMD4(0.1, 0.3, 0.7, 0.9), extra: SIMD4(0.25, 1, 0.375, 1.25),
            w0: SIMD4(-0.8, 0, 0, 0), w1: .zero, w2: .zero, w3: SIMD4(0, 0, 0, -0.4),
            w4: SIMD4(0.8, 0, 0, 0), w5: .zero, w6: .zero, w7: SIMD4(0, 0, 0, 0.6)
        )
        encoder.setRenderPipelineState(pipeline)
        encoder.setFragmentBytes(&uniforms, length: MemoryLayout<GlowUniforms>.stride, index: GlowUniforms.fragmentBufferIndex)
        encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4)
        encoder.endEncoding()
        commands.commit()
        commands.waitUntilCompleted()
        try require(commands.status == .completed, "GPU render failed: \(String(describing: commands.error))")
        var bytes = [UInt8](repeating: 0, count: width * height * 4)
        texture.getBytes(&bytes, bytesPerRow: width * 4, from: MTLRegionMake2D(0, 0, width, height), mipmapLevel: 0)
        return bytes
    }

    static func rgba(_ bytes: [UInt8], x: Int, y: Int) -> [Int] {
        let offset = 4 * (y * width + x)
        return [2, 1, 0, 3].map { Int(bytes[offset + $0]) }
    }

    static func compare(_ actual: [Int], expected: [Int]) throws {
        try require(zip(actual, expected).allSatisfy { abs($0 - $1) <= 3 }, "expected \(expected), got \(actual)")
    }

    static func require(_ condition: Bool, _ message: String) throws {
        if !condition { throw Failure(message) }
    }

    struct Failure: LocalizedError {
        let errorDescription: String?
        init(_ description: String) { errorDescription = description }
    }
}
