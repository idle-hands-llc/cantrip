import Foundation
import Metal

// Metal buffer(0): 272 bytes matching internal/themes/v1-uniforms.glsl,
// without the Qt matrix. Keep the scalar padding before resolution.
struct GlowUniforms {
    static let fragmentBufferIndex = 0

    var opacity: Float
    var time: Float
    var level: Float
    var radius: Float
    var style: Float
    var pad0: Float
    var resolution: SIMD2<Float>
    var rect: SIMD4<Float>
    var accent: SIMD4<Float>
    var secondary: SIMD4<Float>
    var highlight: SIMD4<Float>
    var warm: SIMD4<Float>
    var bands: SIMD4<Float>
    var extra: SIMD4<Float> // x=hold, y=light, z=onset, w=flow
    var w0: SIMD4<Float>    // 32-sample zero-crossing-triggered real mic waveform [-1..1]
    var w1: SIMD4<Float>
    var w2: SIMD4<Float>
    var w3: SIMD4<Float>
    var w4: SIMD4<Float>
    var w5: SIMD4<Float>
    var w6: SIMD4<Float>
    var w7: SIMD4<Float>
}

enum GlowPipeline {
    struct MissingShaderResources: LocalizedError {
        let detail: String
        var errorDescription: String? { "Metal shader: \(detail)" }
    }

    struct RejectedShader: LocalizedError {
        let stage: String
        let detail: String
        var errorDescription: String? { GlowMetalError(stage: stage, detail: detail).errorDescription }
    }

    static func bundledFunctions(device: MTLDevice) throws -> (vertex: MTLFunction, fragment: MTLFunction) {
        let name = "CantripApp_CantripApp.bundle"
        let candidates = [Bundle.main.resourceURL, Bundle.main.bundleURL].compactMap { $0 }
        guard let shader = candidates.lazy.compactMap({ Bundle(url: $0.appendingPathComponent(name)) })
            .first?.url(forResource: "EdgeGlow", withExtension: "metal"),
              let source = try? String(contentsOf: shader, encoding: .utf8) else {
            throw MissingShaderResources(detail: "packaged EdgeGlow.metal is missing or unreadable")
        }
        let library: MTLLibrary
        do {
            library = try makeLibrary(device: device, source: source, stage: "Metal compilation (packaged EdgeGlow.metal)")
        } catch let error as RejectedShader {
            // Our own shader failed, so this says nothing about a custom theme.
            throw MissingShaderResources(detail: "packaged EdgeGlow.metal did not compile: \(error.detail)")
        }
        guard let vertex = library.makeFunction(name: "vertex_fullscreen"),
              let fragment = library.makeFunction(name: "fragment_edge_glow") else {
            throw MissingShaderResources(detail: "packaged EdgeGlow.metal is missing built-in shader functions")
        }
        return (vertex, fragment)
    }

    static func descriptor(vertex: MTLFunction, fragment: MTLFunction) -> MTLRenderPipelineDescriptor {
        let desc = MTLRenderPipelineDescriptor()
        desc.vertexFunction = vertex
        desc.fragmentFunction = fragment
        desc.colorAttachments[0].pixelFormat = .bgra8Unorm
        desc.colorAttachments[0].isBlendingEnabled = true
        desc.colorAttachments[0].rgbBlendOperation = .add
        desc.colorAttachments[0].alphaBlendOperation = .add
        desc.colorAttachments[0].sourceRGBBlendFactor = .one
        desc.colorAttachments[0].destinationRGBBlendFactor = .oneMinusSourceAlpha
        desc.colorAttachments[0].sourceAlphaBlendFactor = .one
        desc.colorAttachments[0].destinationAlphaBlendFactor = .oneMinusSourceAlpha
        return desc
    }

    /// Link a translated v1 fragment against EdgeGlow.metal's vertex_fullscreen.
    static func makeCustom(device: MTLDevice, vertex: MTLFunction, translatedMSL: String) async throws -> MTLRenderPipelineState {
        try Task.checkCancellation()
        let pipeline = try await Task.detached(priority: .userInitiated) {
            let library = try makeLibrary(device: device, source: translatedMSL, stage: "Metal compilation (translated MSL)")
            guard let fragment = library.makeFunction(name: "cantrip_fragment") else {
                throw RejectedShader(stage: "translated MSL", detail: "missing cantrip_fragment")
            }
            do {
                return try device.makeRenderPipelineState(descriptor: descriptor(vertex: vertex, fragment: fragment))
            } catch {
                throw RejectedShader(stage: "Metal pipeline", detail: error.localizedDescription)
            }
        }.value
        try Task.checkCancellation()
        return pipeline
    }

    private static func makeLibrary(device: MTLDevice, source: String, stage: String) throws -> MTLLibrary {
        do {
            return try device.makeLibrary(source: source, options: nil)
        } catch let error as MTLLibraryError where error.code == .compileFailure {
            throw RejectedShader(stage: stage, detail: error.localizedDescription)
        } catch {
            throw GlowMetalError(stage: stage, detail: error.localizedDescription)
        }
    }
}

// Metal readback is premultiplied BGRA, top row first.
enum GlowReadback {
    static func draw(queue: MTLCommandQueue, pipeline: MTLRenderPipelineState, width: Int, height: Int,
                     frames: [GlowUniforms], clear: MTLClearColor) throws -> Data {
        let stripWidth = width * frames.count
        let frameDesc = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .bgra8Unorm, width: width,
                                                                height: height, mipmapped: false)
        frameDesc.usage = .renderTarget
        frameDesc.storageMode = .private
        let stripDesc = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .bgra8Unorm, width: stripWidth,
                                                                height: height, mipmapped: false)
        stripDesc.storageMode = .shared
        guard let frame = queue.device.makeTexture(descriptor: frameDesc),
              let strip = queue.device.makeTexture(descriptor: stripDesc), let commands = queue.makeCommandBuffer() else {
            throw GlowMetalError(stage: "Metal readback", detail: "could not allocate Metal render target")
        }
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = frame
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = clear
        let frameSize = MTLSize(width: width, height: height, depth: 1)
        for (i, var uniforms) in frames.enumerated() {
            // Use the frame-sized viewport at zero origin so gl_FragCoord is local, not strip-relative.
            guard let encoder = commands.makeRenderCommandEncoder(descriptor: pass) else {
                throw GlowMetalError(stage: "Metal readback", detail: "could not encode Metal render pass")
            }
            encoder.setRenderPipelineState(pipeline)
            encoder.setFragmentBytes(&uniforms, length: MemoryLayout<GlowUniforms>.stride, index: GlowUniforms.fragmentBufferIndex)
            encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4)
            encoder.endEncoding()
            guard let blit = commands.makeBlitCommandEncoder() else {
                throw GlowMetalError(stage: "Metal readback", detail: "could not encode Metal strip copy")
            }
            blit.copy(from: frame, sourceSlice: 0, sourceLevel: 0, sourceOrigin: MTLOrigin(x: 0, y: 0, z: 0),
                      sourceSize: frameSize, to: strip, destinationSlice: 0, destinationLevel: 0,
                      destinationOrigin: MTLOrigin(x: i * width, y: 0, z: 0))
            blit.endEncoding()
        }
        commands.commit()
        commands.waitUntilCompleted()
        guard commands.status == .completed else {
            throw GlowMetalError(stage: "Metal draw failed", detail: commands.error?.localizedDescription ?? "incomplete command buffer")
        }
        let stride = stripWidth * 4
        var bytes = Data(count: stride * height)
        bytes.withUnsafeMutableBytes { ptr in
            strip.getBytes(ptr.baseAddress!, bytesPerRow: stride, from: MTLRegionMake2D(0, 0, stripWidth, height), mipmapLevel: 0)
        }
        return bytes
    }
}

private struct GlowMetalError: LocalizedError {
    let stage: String
    let detail: String

    var errorDescription: String? {
        let maxBytes = 8 << 10
        let bounded = String(decoding: detail.utf8.prefix(maxBytes), as: UTF8.self)
        return "\(stage): \(bounded)" + (detail.utf8.count > maxBytes ? "\n(diagnostics truncated)" : "")
    }
}
