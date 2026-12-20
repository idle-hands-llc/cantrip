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
            let library: MTLLibrary
            do {
                library = try device.makeLibrary(source: translatedMSL, options: nil)
            } catch {
                throw CustomThemeMetalError(stage: "Metal compilation (translated MSL)", detail: error.localizedDescription)
            }
            guard let fragment = library.makeFunction(name: "cantrip_fragment") else {
                throw CustomThemeMetalError(stage: "translated MSL", detail: "missing cantrip_fragment")
            }
            do {
                return try device.makeRenderPipelineState(descriptor: descriptor(vertex: vertex, fragment: fragment))
            } catch {
                throw CustomThemeMetalError(stage: "Metal pipeline", detail: error.localizedDescription)
            }
        }.value
        try Task.checkCancellation()
        return pipeline
    }
}

private struct CustomThemeMetalError: LocalizedError {
    let stage: String
    let detail: String

    var errorDescription: String? {
        let maxBytes = 8 << 10
        let bounded = String(decoding: detail.utf8.prefix(maxBytes), as: UTF8.self)
        return "\(stage): \(bounded)" + (detail.utf8.count > maxBytes ? "\n(diagnostics truncated)" : "")
    }
}
