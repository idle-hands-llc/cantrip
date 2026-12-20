import AppKit
import Foundation
import Metal
import MetalKit
import os
import simd

/// Click-through, borderless Metal window rendering the edge glow styles
/// fed by the Go daemon's Unix socket (`cantrip-overlay.sock`).
final class OverlayController: NSObject, MTKViewDelegate {
    private static let notchStyleIndex: Float = 11
    private static let themeLog = Logger(subsystem: "dev.idlehands.cantrip", category: "themes")

    private let sockPath: String
    private let stateLock = NSLock()
    private var running = false
    private var nextClientSeq: UInt64 = 0
    private let loopGroup = DispatchGroup()

    private var window: NSWindow?
    private var mtkView: MTKView?
    private var commandQueue: MTLCommandQueue?
    private var bundledPipeline: MTLRenderPipelineState?
    private var themes: OverlayThemes?
    private var themeCache: Task<ThemeCache, Error>?

    @MainActor
    func setThemeCache(_ cache: Task<ThemeCache, Error>) {
        themeCache = cache
    }

    private var startTime = CACurrentMediaTime()
    private var lastDrawTime = CACurrentMediaTime()
    private var isVisible = false
    private var opacity: Float = 0
    private var targetOpacity: Float = 0
    private var smoothLevel: Float = 0
    private var targetLevel: Float = 0
    private var holdLevel: Float = 0
    private var fastLevel: Float = 0
    private var slowLevel: Float = 0
    private var onsetLevel: Float = 0
    private var flowPhase: Float = 0
    private var smoothBands = SIMD4<Float>(0, 0, 0, 0)
    private var targetBands = SIMD4<Float>(0, 0, 0, 0)
    private var targetWave = [Float](repeating: 0, count: 32)
    private var smoothWave = [Float](repeating: 0, count: 32)
    private var styleIndex: Float = 0
    private var cornerRadius: Float = 12
    private var targetRect = SIMD4<Float>(0, 0, 0, 0)
    private var currentMonitor = "main"

    init(sockPath: String) {
        self.sockPath = sockPath
        super.init()
        DispatchQueue.main.async {
            self.setupMetalWindow()
        }
    }

    func start() throws {
        let fd = try UnixSocket.bindListener(path: sockPath)
        stateLock.lock()
        running = true
        stateLock.unlock()

        loopGroup.enter()
        DispatchQueue.global(qos: .userInteractive).async { [weak self] in
            defer { self?.loopGroup.leave() }
            self?.acceptLoop(listenFD: fd)
        }
    }

    func stop() {
        stateLock.lock()
        let wasRunning = running
        running = false
        stateLock.unlock()
        if wasRunning {
            _ = loopGroup.wait(timeout: .now() + 0.5)
        }
        DispatchQueue.main.async { [weak self] in
            self?.themes?.reset()
            self?.resetRenderStateOnMain()
        }
    }

    @MainActor
    private func resetRenderStateOnMain() {
        targetOpacity = 0.0
        opacity = 0.0
        targetLevel = 0.0
        smoothLevel = 0.0
        holdLevel = 0.0
        fastLevel = 0.0
        slowLevel = 0.0
        onsetLevel = 0.0
        targetBands = SIMD4<Float>(0, 0, 0, 0)
        smoothBands = SIMD4<Float>(0, 0, 0, 0)
        targetWave = [Float](repeating: 0, count: 32)
        smoothWave = [Float](repeating: 0, count: 32)
        isVisible = false
        mtkView?.isPaused = true
        window?.orderOut(nil)
    }

    private func isRunning() -> Bool {
        stateLock.lock()
        let r = running
        stateLock.unlock()
        return r
    }

    private static func resourceBundle() -> Bundle? {
        let bundleName = "CantripApp_CantripApp.bundle"
        let candidates = [Bundle.main.resourceURL, Bundle.main.bundleURL].compactMap { $0 }
        for base in candidates {
            let url = base.appendingPathComponent(bundleName)
            if let bundle = Bundle(url: url) {
                return bundle
            }
        }
        return nil
    }

    @MainActor
    private func setupMetalWindow() {
        guard let dev = MTLCreateSystemDefaultDevice(),
              let queue = dev.makeCommandQueue() else {
            NSLog("[cantrip-mac] Metal device unavailable")
            return
        }
        commandQueue = queue

        guard let shaderURL = Self.resourceBundle()?.url(forResource: "EdgeGlow", withExtension: "metal"),
              let source = try? String(contentsOf: shaderURL, encoding: .utf8),
              let lib = try? dev.makeLibrary(source: source, options: nil),
              let vert = lib.makeFunction(name: "vertex_fullscreen"),
              let frag = lib.makeFunction(name: "fragment_edge_glow") else {
            NSLog("[cantrip-mac] failed to compile EdgeGlow.metal")
            return
        }

        do {
            bundledPipeline = try dev.makeRenderPipelineState(descriptor: GlowPipeline.descriptor(vertex: vert, fragment: frag))
        } catch {
            NSLog("[cantrip-mac] pipeline error: \(error)")
            return
        }

        themes = OverlayThemes(load: { [weak self] request in
            guard let resolution = self?.themeCache else {
                throw ThemeLoadError("local theme cache is unavailable; restart Cantrip with a matching CLI")
            }
            let cache = try await resolution.value
            let source = try await Task.detached(priority: .userInitiated) { try cache.read(request) }.value
            return try await GlowPipeline.makeCustom(device: dev, vertex: vert, translatedMSL: source)
        }, diagnose: { style, detail in
            Self.themeLog.error("\(style, privacy: .public) could not be loaded. Run `cantrip theme check \(style, privacy: .public)` to check translation, not GPU rendering. \(detail, privacy: .public)")
        })

        let frame = NSScreen.main?.frame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        let win = Self.makeWindow(frame: frame)

        let view = MTKView(frame: frame, device: dev)
        view.layer?.isOpaque = false
        view.clearColor = MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0)
        view.colorPixelFormat = .bgra8Unorm
        view.preferredFramesPerSecond = 60
        view.isPaused = true
        view.enableSetNeedsDisplay = false
        view.delegate = self

        win.contentView = view
        self.window = win
        self.mtkView = view
    }

    @MainActor
    static func makeWindow(frame: NSRect) -> NSWindow {
        let win = NSWindow(
            contentRect: frame,
            styleMask: [.borderless],
            backing: .buffered,
            defer: false
        )
        win.backgroundColor = .clear
        win.isOpaque = false
        win.hasShadow = false
        win.ignoresMouseEvents = true
        win.level = .screenSaver
        win.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        // The default ordering animation blocks a thread until the display draws. While it sleeps,
        // each show or hide leaves one stuck, and enough of them stop the audio host from connecting.
        win.animationBehavior = .none
        return win
    }

    private func screenForName(_ name: String) -> NSScreen? {
        if let idx = Int(name), idx >= 0, idx < NSScreen.screens.count {
            return NSScreen.screens[idx]
        }
        return NSScreen.screens.first(where: { $0.localizedName == name }) ?? NSScreen.main ?? NSScreen.screens.first
    }

    @MainActor
    private func applyMessage(_ msg: OverlayMessage, clientSeq: UInt64) {
        guard isRunning(), themes?.apply(msg, client: clientSeq) == true else { return }
        if let s = msg.style {
            switch s {
            case "tally": styleIndex = 1
            case "viewfinder": styleIndex = 2
            case "console": styleIndex = 3
            case "scope": styleIndex = 4
            case "northern": styleIndex = 5
            case "tide": styleIndex = 6
            case "sparks": styleIndex = 7
            case "orbit": styleIndex = 8
            case "prism": styleIndex = 9
            case "opal": styleIndex = 10
            case "notch": styleIndex = Self.notchStyleIndex
            case "lissajous": styleIndex = 12
            case "orb": styleIndex = 13
            case "spectra": styleIndex = 14
            case "halftone": styleIndex = 15
            case "tesla": styleIndex = 16
            default: styleIndex = 0
            }
        }
        if let r = msg.radius {
            cornerRadius = Float(max(0, r))
        }
        if let rect = msg.rect, rect.count == 4 {
            targetRect = SIMD4<Float>(Float(rect[0]), Float(rect[1]), Float(rect[2]), Float(rect[3]))
        } else if msg.rect == nil {
            targetRect = SIMD4<Float>(0, 0, 0, 0)
        }
        if let mon = msg.monitor, !mon.isEmpty, mon != currentMonitor {
            currentMonitor = mon
            if let screen = screenForName(mon) {
                window?.setFrame(screen.frame, display: false)
                mtkView?.frame = NSRect(origin: .zero, size: screen.frame.size)
            }
        }

        if msg.state == "listening" {
            targetLevel = Float(max(0, min(1, msg.level ?? 0.1)))
            if let b = msg.bands, b.count == 4 {
                targetBands = SIMD4<Float>(Float(b[0]), Float(b[1]), Float(b[2]), Float(b[3]))
            }
            if let w = msg.wave, w.count >= 32 {
                for i in 0..<32 {
                    targetWave[i] = max(-1.0, min(1.0, Float(w[i])))
                }
            }
            targetOpacity = 1.0
            if !isVisible {
                isVisible = true
                lastDrawTime = CACurrentMediaTime()
                holdLevel = 0.0
                fastLevel = 0.0
                slowLevel = 0.0
                onsetLevel = 0.0
                smoothWave = [Float](repeating: 0, count: 32)
                if let screen = screenForName(currentMonitor) {
                    window?.setFrame(screen.frame, display: false)
                    mtkView?.frame = NSRect(origin: .zero, size: screen.frame.size)
                }
                window?.orderFrontRegardless()
                mtkView?.isPaused = false
            }
        } else if msg.instant == true {
            resetRenderStateOnMain()
        } else {
            targetOpacity = 0.0
            targetLevel = 0.0
            targetBands = SIMD4<Float>(0, 0, 0, 0)
            targetWave = [Float](repeating: 0, count: 32)
        }
    }

    private func notchRenderRect(on screen: NSScreen?, logicalSize: CGSize) -> SIMD4<Float> {
        guard let screen, screen.safeAreaInsets.top > 0,
              let left = screen.auxiliaryTopLeftArea, let right = screen.auxiliaryTopRightArea else { return targetRect }

        // The auxiliary areas run from the screen edges to the camera housing.
        let cutoutLeft = Float(left.width)
        let cutoutRight = Float(screen.frame.width - right.width)
        let cutoutBottom = Float(screen.safeAreaInsets.top)
        var rect = targetRect
        if rect.z <= 16 || rect.w <= 16 {
            rect = SIMD4<Float>(0, 0, Float(logicalSize.width), Float(logicalSize.height))
        }
        let center = rect.x + rect.z * 0.5
        // Match the Metal Notch body (58 pt half-width plus 7 pt fillets), clipped to its target.
        let halfWidth = min(rect.z * 0.5, 65)
        guard cutoutLeft < cutoutRight, rect.y < cutoutBottom,
              center + halfWidth > cutoutLeft, center - halfWidth < cutoutRight else { return targetRect }
        rect.y = cutoutBottom
        return rect
    }

    private func currentThemePalette() -> (SIMD4<Float>, SIMD4<Float>, SIMD4<Float>, SIMD4<Float>) {
        let accent = NSColor.controlAccentColor.usingColorSpace(.sRGB) ?? NSColor.systemCyan
        var h: CGFloat = 0, s: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 1
        accent.getHue(&h, saturation: &s, brightness: &b, alpha: &a)

        let secondary = NSColor(
            hue: (h + 0.14).truncatingRemainder(dividingBy: 1.0),
            saturation: min(1.0, max(0.55, s)),
            brightness: min(1.0, max(0.75, b)),
            alpha: 1.0
        ).usingColorSpace(.sRGB) ?? NSColor.systemTeal

        let highlight = NSColor(
            hue: (h + 0.04).truncatingRemainder(dividingBy: 1.0),
            saturation: max(0.35, s * 0.72),
            brightness: 1.0,
            alpha: 1.0
        ).usingColorSpace(.sRGB) ?? NSColor.white

        let warm = NSColor.systemOrange.usingColorSpace(.sRGB) ?? NSColor(red: 1, green: 0.45, blue: 0.18, alpha: 1)

        func toVec(_ c: NSColor) -> SIMD4<Float> {
            SIMD4<Float>(Float(c.redComponent), Float(c.greenComponent), Float(c.blueComponent), 1.0)
        }
        return (toVec(accent), toVec(secondary), toVec(highlight), toVec(warm))
    }

    func mtkView(_ view: MTKView, drawableSizeWillChange size: CGSize) {}

    @MainActor
    func draw(in view: MTKView) {
        let now = CACurrentMediaTime()
        let dt = Float(min(max(now - lastDrawTime, 1.0 / 240.0), 0.05))
        lastDrawTime = now

        let opRate: Float = targetOpacity > opacity ? 18.0 : 28.0
        opacity += (targetOpacity - opacity) * min(1.0, dt * opRate)
        let lvRate: Float = targetLevel > smoothLevel ? 24.0 : 10.0
        smoothLevel += (targetLevel - smoothLevel) * min(1.0, dt * lvRate)
        holdLevel += (smoothLevel - holdLevel) * min(1.0, dt * (smoothLevel > holdLevel ? 22.0 : 2.2))

        fastLevel += (targetLevel - fastLevel) * min(1.0, dt * 36.0)
        slowLevel += (targetLevel - slowLevel) * min(1.0, dt * 5.0)
        let rawOnset = min(1.0, max(0.0, (fastLevel - slowLevel) * 2.8))
        onsetLevel += (rawOnset - onsetLevel) * min(1.0, dt * (rawOnset > onsetLevel ? 40.0 : 11.0))
        flowPhase += dt * (0.42 + 2.65 * smoothLevel + 1.4 * onsetLevel)

        for lane in 0..<4 {
            let cur = smoothBands[lane]
            let tgt = targetBands[lane]
            let rate: Float = tgt > cur ? 28.0 : 11.0
            smoothBands[lane] = cur + (tgt - cur) * min(1.0, dt * rate)
        }
        let wk = min(1.0, dt * 34.0)
        for i in 0..<32 {
            smoothWave[i] += (targetWave[i] - smoothWave[i]) * wk
        }

        if opacity < 0.005 && targetOpacity == 0 {
            isVisible = false
            view.isPaused = true
            window?.orderOut(nil)
            return
        }

        let customPipeline = themes?.pipeline
        guard let pipeline = customPipeline ?? bundledPipeline,
              let queue = commandQueue,
              let drawable = view.currentDrawable,
              let pass = view.currentRenderPassDescriptor,
              let cmdBuf = queue.makeCommandBuffer(),
              let enc = cmdBuf.makeRenderCommandEncoder(descriptor: pass) else {
            return
        }

        let (accent, secondary, highlight, warm) = currentThemePalette()
        let logicalSize = view.bounds.size
        let renderRect = customPipeline == nil && styleIndex == Self.notchStyleIndex
            ? notchRenderRect(on: window?.screen, logicalSize: logicalSize) : targetRect
        let isLightAppearance = NSApp.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .aqua
        let sw = smoothWave
        var uniforms = GlowUniforms(
            opacity: opacity,
            time: Float(now - startTime),
            level: smoothLevel,
            radius: cornerRadius,
            style: styleIndex,
            pad0: 0,
            resolution: SIMD2<Float>(Float(max(1, logicalSize.width)), Float(max(1, logicalSize.height))),
            rect: renderRect,
            accent: accent,
            secondary: secondary,
            highlight: highlight,
            warm: warm,
            bands: smoothBands,
            extra: SIMD4<Float>(holdLevel, isLightAppearance ? 1 : 0, onsetLevel, flowPhase),
            w0: SIMD4<Float>(sw[0],  sw[1],  sw[2],  sw[3]),
            w1: SIMD4<Float>(sw[4],  sw[5],  sw[6],  sw[7]),
            w2: SIMD4<Float>(sw[8],  sw[9],  sw[10], sw[11]),
            w3: SIMD4<Float>(sw[12], sw[13], sw[14], sw[15]),
            w4: SIMD4<Float>(sw[16], sw[17], sw[18], sw[19]),
            w5: SIMD4<Float>(sw[20], sw[21], sw[22], sw[23]),
            w6: SIMD4<Float>(sw[24], sw[25], sw[26], sw[27]),
            w7: SIMD4<Float>(sw[28], sw[29], sw[30], sw[31])
        )

        enc.setRenderPipelineState(pipeline)
        enc.setFragmentBytes(&uniforms, length: MemoryLayout<GlowUniforms>.stride, index: GlowUniforms.fragmentBufferIndex)
        enc.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4)
        enc.endEncoding()

        cmdBuf.present(drawable)
        cmdBuf.commit()
    }

    private func acceptLoop(listenFD: Int32) {
        UnixSocket.acceptLoop(listenFD: listenFD, path: sockPath, isRunning: isRunning) { client in
            stateLock.lock()
            nextClientSeq &+= 1
            let clientSeq = nextClientSeq
            stateLock.unlock()
            DispatchQueue.global(qos: .userInteractive).async { [weak self] in
                self?.readClient(fd: client, clientSeq: clientSeq)
            }
        }
    }

    private func readClient(fd: Int32, clientSeq: UInt64) {
        defer {
            close(fd)
            DispatchQueue.main.async { [weak self] in
                guard let self, self.themes?.disconnect(client: clientSeq) == true else { return }
                self.resetRenderStateOnMain()
            }
        }
        var buffer = Data()
        var chunk = [UInt8](repeating: 0, count: 4096)
        let decoder = JSONDecoder()

        while isRunning() {
            let n = read(fd, &chunk, chunk.count)
            if n < 0 && errno == EINTR { continue }
            if n <= 0 { break }
            buffer.append(contentsOf: chunk[0..<n])
            if buffer.count > 256 * 1024 {
                break
            }
            while let nl = buffer.firstIndex(of: 0x0A) {
                let line = buffer.subdata(in: 0..<nl)
                buffer.removeSubrange(0...nl)
                if let msg = try? decoder.decode(OverlayMessage.self, from: line) {
                    DispatchQueue.main.async { [weak self] in
                        self?.applyMessage(msg, clientSeq: clientSeq)
                    }
                }
            }
        }
    }
}
