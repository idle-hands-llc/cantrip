import CoreGraphics
import Darwin
import Foundation
import ImageIO
import Metal
import UniformTypeIdentifiers

// Private renderer-only entry point; see internal/themes/render-protocol.md.
enum ThemeRender {
    private struct BackendUnavailable: LocalizedError {
        var errorDescription: String? { "Metal backend unavailable: no device or command queue" }
    }

    static func run() async -> Never {
        do {
            guard CommandLine.arguments.count == 2 else { throw ThemeLoadError("unexpected renderer arguments") }
            let request = try readRequest()
            try await FileHandle.standardOutput.write(contentsOf: render(request))
            exit(EXIT_SUCCESS)
        } catch {
            var text = Data(error.localizedDescription.utf8.prefix(8191))
            text.append(0x0a)
            try? FileHandle.standardError.write(contentsOf: text)
            if error is BackendUnavailable || error is GlowPipeline.MissingShaderResources { exit(2) }
            if error is GlowPipeline.RejectedShader { exit(3) }
            exit(EXIT_FAILURE)
        }
    }

    private static func readRequest() throws -> Request {
        let limit = 8 << 10
        var input = Data()
        while let chunk = try FileHandle.standardInput.read(upToCount: limit + 1 - input.count), !chunk.isEmpty {
            input.append(chunk)
            guard input.count <= limit else { throw ThemeLoadError("renderer request exceeds 8192 bytes") }
        }
        let decoder = JSONDecoder()
        guard try decoder.decode(Header.self, from: input).schema == 1 else {
            throw ThemeLoadError("unsupported renderer schema")
        }
        let request = try decoder.decode(Request.self, from: input)
        try request.validate()
        return request
    }

    private static func render(_ request: Request) async throws -> Data {
        guard let device = MTLCreateSystemDefaultDevice(), let queue = device.makeCommandQueue() else {
            throw BackendUnavailable()
        }
        let shader = try GlowPipeline.bundledFunctions(device: device)
        let pipeline: MTLRenderPipelineState
        if let custom = request.custom {
            let source = try ThemeCache.readArtifact(path: custom.cacheRoot, leaf: custom.leaf)
            pipeline = try await GlowPipeline.makeCustom(device: device, vertex: shader.vertex, translatedMSL: source)
        } else {
            do {
                pipeline = try await device.makeRenderPipelineState(descriptor: GlowPipeline.descriptor(vertex: shader.vertex, fragment: shader.fragment))
            } catch {
                throw GlowPipeline.RejectedShader(stage: "Metal pipeline", detail: error.localizedDescription)
            }
        }
        let pixels = try GlowReadback.draw(queue: queue, pipeline: pipeline, width: request.width, height: request.height,
                                          frames: request.frames.map(request.glowUniforms), clear: MTLClearColorMake(0, 0, 0, 0))
        return try encodePNG(pixels, width: request.width * request.frames.count, height: request.height)
    }

    private static func encodePNG(_ bgra: Data, width: Int, height: Int) throws -> Data {
        let format = CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedFirst.rawValue).union(.byteOrder32Little)
        guard let colors = CGColorSpace(name: CGColorSpace.sRGB), let provider = CGDataProvider(data: bgra as CFData),
              let image = CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32,
                                  bytesPerRow: width * 4, space: colors, bitmapInfo: format,
                                  provider: provider, decode: nil, shouldInterpolate: false, intent: .defaultIntent),
              let output = CFDataCreateMutable(nil, 0),
              let destination = CGImageDestinationCreateWithData(output, UTType.png.identifier as CFString, 1, nil) else {
            throw ThemeLoadError("could not create PNG encoder")
        }
        CGImageDestinationAddImage(destination, image, nil)
        guard CGImageDestinationFinalize(destination) else { throw ThemeLoadError("could not encode renderer PNG") }
        return output as Data
    }

    private struct Header: Decodable { let schema: Int }

    private struct Request: Decodable {
        struct Artifact: Decodable {
            let cacheRoot: String
            let leaf: String

            enum CodingKeys: String, CodingKey { case cacheRoot = "cache_root", leaf }
        }

        struct Uniforms: Decodable {
            let opacity, time, radius: Float
            let rect, accent, secondary, highlight, warm: [Float]
        }

        struct Frame: Decodable {
            let level: Float
            let bands, extra, wave: [Float]
        }

        let width, height: Int
        let builtinIndex: Int?
        let custom: Artifact?
        let uniforms: Uniforms
        let frames: [Frame]

        enum CodingKeys: String, CodingKey {
            case width, height, custom, uniforms, frames
            case builtinIndex = "builtin_index"
        }

        func validate() throws {
            guard width == 480, height == 270, frames.count == 3 else {
                throw ThemeLoadError("invalid renderer strip geometry")
            }
            guard (builtinIndex.map { (0...16).contains($0) } == true && custom == nil)
                    || (builtinIndex == nil && custom != nil) else {
                throw ThemeLoadError("expected one valid built-in index or custom artifact")
            }
            guard [uniforms.opacity, uniforms.time, uniforms.radius].allSatisfy(\.isFinite),
                  [uniforms.rect, uniforms.accent, uniforms.secondary, uniforms.highlight, uniforms.warm].allSatisfy(Self.isVector),
                  frames.allSatisfy({ $0.level.isFinite && Self.isVector($0.bands) && Self.isVector($0.extra)
                      && $0.wave.count == 32 && $0.wave.allSatisfy(\.isFinite) }) else {
                throw ThemeLoadError("invalid renderer uniforms")
            }
        }

        private static func isVector(_ value: [Float]) -> Bool { value.count == 4 && value.allSatisfy(\.isFinite) }

        func glowUniforms(_ frame: Frame) -> GlowUniforms {
            func vec(_ v: [Float], _ start: Int = 0) -> SIMD4<Float> {
                SIMD4(v[start], v[start + 1], v[start + 2], v[start + 3])
            }
            let w = frame.wave
            return GlowUniforms(opacity: uniforms.opacity, time: uniforms.time, level: frame.level, radius: uniforms.radius,
                                style: Float(builtinIndex ?? 0), pad0: 0, resolution: SIMD2(Float(width), Float(height)),
                                rect: vec(uniforms.rect), accent: vec(uniforms.accent), secondary: vec(uniforms.secondary),
                                highlight: vec(uniforms.highlight), warm: vec(uniforms.warm), bands: vec(frame.bands), extra: vec(frame.extra),
                                w0: vec(w), w1: vec(w, 4), w2: vec(w, 8), w3: vec(w, 12),
                                w4: vec(w, 16), w5: vec(w, 20), w6: vec(w, 24), w7: vec(w, 28))
        }
    }
}
