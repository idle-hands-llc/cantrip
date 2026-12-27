import AppKit
import Combine
import SwiftUI

/// What the icon acts out.
struct SpellState: Equatable {
    enum Act { case stopped, idle, speaking, working }
    var act = Act.stopped
    /// The daemon's count of dictations that reached their destination. It restarts with the daemon.
    var deliveries = 0
}

/// The rune in a voice wave, as an incantation. While Cantrip listens, the bars become wisps that circle the
/// rune, and each one that passes in front leaves a new rune behind. While Cantrip transcribes, the wisps spin
/// inward and the runes race. When the text lands they merge in a flash. `CantripIcon.qml` is the same spell.
///
/// Core Animation plays the loops outside this process. Animating the icon here saturates the main
/// thread, which starves the hotkey event tap and the overlay.
@MainActor
final class RuneSpellView: NSView {
    static let size = NSSize(width: 20, height: 16)

    // Four strokes each, so any rune can become any other. Cantrip's own Ansuz is first, then Raido, Kenaz,
    // Mannaz, Wunjo, Gebo and Dagaz. Check a rune's modern use before adding it: hate groups have taken up
    // several, including Othala, Sowilo, Tiwaz, Algiz, Eihwaz and Hagalaz.
    private static let strokes: [[[CGFloat]]] = [
        [[7.6, 14.3, 7.6, 1.7], [7.6, 1.7, 13.1, 5.2], [7.6, 5.7, 13.1, 9.3], [7.6, 5.7, 13.1, 9.3]],
        [[7.2, 14.3, 7.2, 1.7], [7.2, 1.7, 12.8, 4.8], [12.8, 4.8, 7.2, 8], [7.2, 8, 13.2, 14.3]],
        [[12.8, 2.6, 7.4, 8], [12.8, 2.6, 7.4, 8], [7.4, 8, 12.8, 13.4], [7.4, 8, 12.8, 13.4]],
        [[6.3, 14, 6.3, 2], [6.3, 2, 13.7, 8], [13.7, 2, 6.3, 8], [13.7, 2, 13.7, 14]],
        [[7.6, 14.3, 7.6, 1.7], [7.6, 1.7, 13, 4.9], [13, 4.9, 7.6, 8.1], [13, 4.9, 7.6, 8.1]],
        [[6.5, 2.2, 13.5, 13.8], [6.5, 2.2, 13.5, 13.8], [13.5, 2.2, 6.5, 13.8], [13.5, 2.2, 6.5, 13.8]],
        [[6.3, 13.5, 6.3, 2.5], [6.3, 2.5, 13.7, 13.5], [13.7, 2.5, 6.3, 13.5], [13.7, 2.5, 13.7, 13.5]],
    ]
    private static let runes = strokes.map { lines($0) }

    /// Seconds between runes while listening: half a wisp's orbit.
    private static let tempo = 0.74

    private struct Wisp {
        let right: Bool
        let body = CALayer(), trail = CAReplicatorLayer(), tail = CALayer(), head = CALayer()
        var home: CGPoint { CGPoint(x: right ? 17 : 3, y: 8) }
    }

    /// The 20 by 16 grid, with y pointing down.
    let stage = CALayer()
    private let accentHalo = CAGradientLayer(), violetHalo = CAGradientLayer(), flare = CAGradientLayer()
    private let wisps = [Wisp(right: false), Wisp(right: true)]
    private let bars = CAShapeLayer()
    private let rune = CAShapeLayer() // Carries the glow, under one layer of flowing color per stroke.
    private let hues = (0..<4).map { _ in CAShapeLayer() }
    private let wash = CAShapeLayer() // Whitens the rune as it changes.
    private let ring = CAShapeLayer(), glint = CAShapeLayer()
    private let ringReach: CGFloat
    private var state: SpellState?
    private var began = 0.0 // When dictation began, in Core Animation's time.
    private var workedAt = Double.infinity // When transcribing began, in seconds after that.

    init(haloRadius: CGFloat) {
        ringReach = min(15, haloRadius)
        super.init(frame: NSRect(origin: .zero, size: Self.size))
        wantsLayer = true
        stage.bounds = CGRect(origin: .zero, size: Self.size)
        for halo in [accentHalo, violetHalo, flare] {
            halo.type = .radial
            halo.startPoint = CGPoint(x: 0.5, y: 0.5)
            halo.endPoint = CGPoint(x: 1, y: 1)
            halo.locations = [0, 0.45, 1]
            halo.bounds = CGRect(x: 0, y: 0, width: 2 * haloRadius, height: 2 * haloRadius)
            halo.position = CGPoint(x: 10, y: 8)
            halo.zPosition = -2
            halo.opacity = 0
            stage.addSublayer(halo)
        }
        for wisp in wisps {
            wisp.body.frame = stage.bounds
            wisp.body.opacity = 0
            wisp.trail.frame = stage.bounds
            wisp.trail.instanceCount = 9
            wisp.trail.instanceDelay = 0.026
            wisp.trail.instanceAlphaOffset = -0.11
            wisp.tail.opacity = 0.4
            for dot in [wisp.tail, wisp.head] {
                dot.bounds = CGRect(x: 0, y: 0, width: 2.2, height: 2.2)
                dot.cornerRadius = 1.1
                dot.position = wisp.home
            }
            wisp.head.shadowOffset = .zero
            wisp.head.shadowRadius = 1.5
            wisp.head.shadowOpacity = 1
            wisp.trail.addSublayer(wisp.tail)
            wisp.body.addSublayer(wisp.trail)
            wisp.body.addSublayer(wisp.head)
            stage.addSublayer(wisp.body)
        }
        for shape in [bars, rune] + hues + [wash, ring] {
            shape.frame = stage.bounds
            shape.fillColor = nil
            shape.lineWidth = 1.9
            shape.lineCap = .round
            shape.lineJoin = .round
            stage.addSublayer(shape)
        }
        for layer in hues + [wash, ring, glint] { layer.opacity = 0 }
        rune.shadowOffset = .zero
        rune.shadowRadius = 0
        rune.shadowOpacity = 1
        ring.lineWidth = 1.1
        glint.path = Self.star(5)
        glint.position = CGPoint(x: 13.1, y: 5.2)
        glint.zPosition = 2
        stage.addSublayer(glint)
        layer?.addSublayer(stage)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override var intrinsicContentSize: NSSize { Self.size }
    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func layout() {
        super.layout()
        guard let layer else { return }
        withoutActions {
            // A flipped superview has already turned the layers over.
            stage.isGeometryFlipped = !layer.contentsAreFlipped()
            stage.position = CGPoint(x: bounds.midX, y: bounds.midY)
        }
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        needsLayout = true
        if window != nil { perform() }
    }

    override func viewDidChangeBackingProperties() {
        super.viewDidChangeBackingProperties()
        guard let scale = window?.backingScaleFactor else { return }
        let shapes: [CALayer] = [bars, rune, wash, ring, glint] + hues
        withoutActions { for layer in shapes + wisps.flatMap({ [$0.head, $0.tail] }) { layer.contentsScale = scale } }
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        perform()
    }

    func show(_ next: SpellState) {
        guard next != state else { return }
        let last = state, now = CACurrentMediaTime()
        state = next
        if next.act == .working, last?.act == .speaking {
            workedAt = now - began
        } else if next.act != last?.act {
            began = now
            workedAt = next.act == .working ? 0 : .infinity
        }
        // A count that rose unseen belongs to an earlier dictation, so a new one never starts with the flash.
        perform(landed: next.act != .speaking && last.map { next.deliveries > $0.deliveries } ?? false)
    }

    private func perform(landed: Bool = false) {
        guard let state else { return }
        let colors = Colors(effectiveAppearance)
        let working = state.act == .working, active = working || state.act == .speaking
        let still = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        let lit = active && !still
        let fade = landed || still ? 0 : 0.35
        withoutActions {
            for (halo, tint) in [(accentHalo, colors.accent), (violetHalo, colors.violet), (flare, colors.bright)] {
                halo.colors = [tint, tint.copy(alpha: 0.35)!, tint.copy(alpha: 0)!]
            }
            for shape in [bars, wash] { shape.strokeColor = colors.base }
            rune.strokeColor = active && still ? colors.bright : colors.base
            rune.shadowColor = colors.accent
            ring.strokeColor = colors.bright
            glint.fillColor = colors.base
            stage.opacity = state.act == .stopped ? 0.35 : 1

            let change = still || (active && !working) ? 0 : working ? 0.12 : 0.18
            for shape in [rune, wash] { settle(shape, "path", Self.runes[0], over: change) }
            for (index, shape) in hues.enumerated() {
                settle(shape, "path", Self.lines([Self.strokes[0][index]]), over: change)
                settle(shape, "strokeColor", colors.base, over: 0)
                settle(shape, "opacity", lit ? 1 : 0, over: fade)
            }
            settle(wash, "opacity", 0, over: 0)
            settle(rune, "shadowColor", colors.accent, over: 0)
            settle(rune, "shadowRadius", active ? 2.5 : 0, over: fade)
            settle(accentHalo, "opacity", active ? (working ? 0.57 : 0.32) : 0, over: working && !still ? 1.4 : fade)
            settle(violetHalo, "opacity", 0, over: fade)
            // The bars shrink into the wisps, which fly home if nothing landed.
            settle(bars, "path", Self.bars(lit ? 0 : active ? 4.5 : 1.5), over: lit ? 0.2 : fade)
            settle(bars, "opacity", lit ? 0 : 1, over: lit ? 0.2 : fade)
            for wisp in wisps {
                let tint = wisp.right ? colors.bright : colors.violet
                wisp.tail.backgroundColor = tint
                wisp.head.backgroundColor = colors.mix(tint, colors.base, 0.8)
                wisp.head.shadowColor = tint
                for dot in [wisp.tail, wisp.head] { settle(dot, "position", NSValue(point: wisp.home), over: lit ? 0 : fade) }
                settle(wisp.body, "zPosition", 1, over: 0)
                settle(wisp.body, "opacity", lit ? 1 : 0, over: fade)
            }
            if lit { chant(colors, working: working) }
            if landed, !still { release() }
        }
    }

    private func chant(_ colors: Colors, working: Bool) {
        let beat = working ? 0.17 : Self.tempo, change = working ? 0.12 : 0.3
        let start = working ? began + workedAt + 0.12 : began // Racing starts from the first rune.
        let count = Self.runes.count, total = beat * Double(count)
        var order = [0], times = [0.0]
        for index in 1...count {
            order += [index % count, index % count]
            times += [(Double(index - 1) * beat + change) / total, Double(index) * beat / total]
        }
        for shape in [rune, wash] { loop(shape, "path", order.map { Self.runes[$0] }, times, every: total, from: start) }

        // Color flows from stroke to stroke, faster while transcribing.
        let rate = working ? 0.9 : 0.42, flowing = working ? began + workedAt : began
        let palette = [colors.bright, colors.base, colors.violet, colors.blue, colors.bright]
        for (index, shape) in hues.enumerated() {
            loop(shape, "path", order.map { Self.lines([Self.strokes[$0][index]]) }, times, every: total, from: start)
            let turned = (working ? workedAt * 0.42 : 0) + 1 - Double(index) * 0.16
            loop(shape, "strokeColor", palette, [0, 0.25, 0.5, 0.75, 1], every: 1 / rate, from: flowing - turned / rate)
        }

        let pulse = [0, change / 2 / beat, min(0.99, 1.4 * change / beat), 1]
        loop(wash, "opacity", [0, 1, 0, 0], pulse, every: beat, from: start)
        loop(rune, "shadowColor", [colors.accent, colors.violet, colors.accent, colors.accent], pulse, every: beat, from: start)
        loop(rune, "shadowRadius", [2.5, 5, 2.5, 2.5], pulse, every: beat, from: start)
        loop(violetHalo, "opacity", [0, 0.7, 0, 0], pulse, every: beat, from: start)

        for wisp in wisps {
            if working {
                fly(wisp, from: workedAt, for: 1.4, forever: false)
                fly(wisp, from: workedAt + 1.4, for: 1 / (1 / (2 * Self.tempo) + 3.08), forever: true)
            } else {
                fly(wisp, from: 0, for: 0.45, forever: false)
                fly(wisp, from: 0.45, for: 2 * Self.tempo, forever: true)
            }
        }
    }

    /// The wisps merge in a flash, a ring spreads, the bars spring back out and the rune's upper arm glints.
    private func release() {
        settle(flare, "opacity", 0, from: 0.75, over: 0.8)
        settle(rune, "shadowRadius", 0, from: 9, over: 0.8)
        settle(ring, "path", Self.circle(ringReach), from: Self.circle(3), over: 0.8)
        settle(ring, "opacity", 0, from: 0.7, over: 0.8)

        let spring = CAKeyframeAnimation(keyPath: "path")
        spring.values = [Self.bars(0, spread: 0), Self.bars(3.4), Self.bars(1.5)]
        spring.keyTimes = [0, 0.5, 1]
        spring.duration = 0.8
        bars.add(spring, forKey: "path")

        let grow = CAKeyframeAnimation(keyPath: "transform.scale"), turn = CABasicAnimation(keyPath: "transform.rotation.z")
        let appear = CABasicAnimation(keyPath: "opacity"), group = CAAnimationGroup()
        grow.values = [0, 1, 0]
        turn.fromValue = 0
        turn.toValue = 0.45
        appear.fromValue = 1
        appear.toValue = 1
        group.animations = [grow, turn, appear]
        group.duration = 0.55
        group.beginTime = glint.convertTime(CACurrentMediaTime(), from: nil) + 0.1
        glint.add(group, forKey: "glint")
    }

    /// Where a wisp is, in seconds after dictation began. It leaves its bar, then crosses in front of the rune
    /// in the middle of every other change.
    private func orbit(_ wisp: Wisp, at time: Double) -> (point: CGPoint, inFront: Bool) {
        let worked = max(0, time - workedAt), rush = min(worked, 1.4)
        let turn: Double = (time - 0.15) / (2 * Self.tempo) + 1.1 * rush * rush + 3.08 * (worked - rush)
        let angle: Double = 2 * Double.pi * turn + (wisp.right ? 0.5 : 1.5) * Double.pi
        let reach: Double = 1 - 0.8 * pow(rush / 1.4, 3), tilt: Double = wisp.right ? -0.45 : 0.45
        let x: Double = 10 * reach * cos(angle), y: Double = 3.6 * reach * sin(angle)
        let left = min(1, max(0, time / 0.45)), away: Double = left * left * (3 - 2 * left)
        let home = Double(wisp.home.x)
        let across: Double = 10 + x * cos(tilt) - y * sin(tilt), down: Double = x * sin(tilt) + y * cos(tilt)
        return (CGPoint(x: home + (across - home) * away, y: 8 + down * away), sin(angle) >= 0)
    }

    /// Plays a stretch of the orbit at the time it belongs to. The trail runs late, so a stretch that ends also
    /// covers the moments around it; the endless one is added after it and wins where they overlap.
    private func fly(_ wisp: Wisp, from: Double, for length: Double, forever: Bool) {
        let lag = forever ? 0 : 0.26, start = from - lag, duration = length + 2 * lag
        let count = Int((duration * 60).rounded(.up))
        let stops = (0...count).map { Double($0) / Double(count) }
        let samples = stops.map { orbit(wisp, at: start + duration * $0) }
        let depth = CAKeyframeAnimation(keyPath: "zPosition")
        depth.values = samples.dropLast().map { $0.inFront ? 1 : -1 }
        depth.keyTimes = stops.map { NSNumber(value: $0) }
        depth.calculationMode = .discrete
        var moves: [(CALayer, CAKeyframeAnimation)] = [(wisp.body, depth)]
        for dot in [wisp.tail, wisp.head] {
            let place = CAKeyframeAnimation(keyPath: "position")
            place.values = samples.map { NSValue(point: $0.point) }
            moves.append((dot, place))
        }
        for (layer, animation) in moves {
            animation.duration = duration
            animation.repeatCount = forever ? .infinity : 1
            animation.beginTime = layer.convertTime(began + start, from: nil)
            layer.add(animation, forKey: (forever ? "loop " : "once ") + (animation.keyPath ?? ""))
        }
    }

    /// Ends a loop and moves to a resting value from wherever the layer is on screen.
    private func settle(_ layer: CALayer, _ key: String, _ value: Any, from: Any? = nil, over duration: Double) {
        let current = from ?? layer.presentation()?.value(forKeyPath: key) ?? layer.value(forKeyPath: key)
        for prefix in ["loop ", "once ", ""] { layer.removeAnimation(forKey: prefix + key) }
        layer.setValue(value, forKeyPath: key)
        guard duration > 0 else { return }
        let animation = CABasicAnimation(keyPath: key)
        animation.fromValue = current
        animation.toValue = value
        animation.duration = duration
        animation.timingFunction = CAMediaTimingFunction(name: .easeOut)
        layer.add(animation, forKey: key)
    }

    private func loop(_ layer: CALayer, _ key: String, _ values: [Any], _ times: [Double], every duration: Double, from start: Double) {
        let animation = CAKeyframeAnimation(keyPath: key)
        animation.values = values
        animation.keyTimes = times.map { NSNumber(value: $0) }
        animation.timingFunctions = (1..<values.count).map { _ in CAMediaTimingFunction(name: .easeInEaseOut) }
        animation.duration = duration
        animation.repeatCount = .infinity
        animation.beginTime = layer.convertTime(start, from: nil)
        layer.add(animation, forKey: "loop " + key)
    }

    private func withoutActions(_ body: () -> Void) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        body()
        CATransaction.commit()
    }

    private static func lines(_ lines: [[CGFloat]]) -> CGPath {
        let path = CGMutablePath()
        for line in lines {
            path.move(to: CGPoint(x: line[0], y: line[1]))
            path.addLine(to: CGPoint(x: line[2], y: line[3]))
        }
        return path
    }

    private static func bars(_ reach: CGFloat, spread: CGFloat = 1) -> CGPath {
        lines([10 - 7 * spread, 10 + 7 * spread].map { [$0, 8 - reach, $0, 8 + reach] })
    }

    private static func circle(_ reach: CGFloat) -> CGPath {
        CGPath(ellipseIn: CGRect(x: 10 - reach, y: 8 - reach, width: 2 * reach, height: 2 * reach), transform: nil)
    }

    private static func star(_ reach: CGFloat) -> CGPath {
        let path = CGMutablePath()
        path.addLines(between: (0..<8).map { index in
            let length = index % 2 == 0 ? reach : reach * 0.17, angle = CGFloat(index) * .pi / 4
            return CGPoint(x: length * cos(angle), y: length * sin(angle))
        })
        path.closeSubpath()
        return path
    }

    private struct Colors {
        let base, accent, bright, violet, blue: CGColor

        init(_ appearance: NSAppearance) {
            let dark = appearance.bestMatch(from: [.aqua, .darkAqua, .vibrantLight, .vibrantDark]).map { $0 == .darkAqua || $0 == .vibrantDark } ?? false
            var tint = NSColor.systemPurple
            appearance.performAsCurrentDrawingAppearance {
                tint = NSColor.controlAccentColor.usingColorSpace(.sRGB) ?? tint
            }
            base = CGColor(srgbRed: dark ? 1 : 0, green: dark ? 1 : 0, blue: dark ? 1 : 0, alpha: 1)
            accent = tint.cgColor
            bright = dark ? tint.blended(withFraction: 0.45, of: .white)?.cgColor ?? tint.cgColor : tint.cgColor
            violet = dark ? CGColor(srgbRed: 0.73, green: 0.65, blue: 1, alpha: 1) : CGColor(srgbRed: 0.42, green: 0.31, blue: 0.82, alpha: 1)
            blue = dark ? CGColor(srgbRed: 0.47, green: 0.67, blue: 1, alpha: 1) : CGColor(srgbRed: 0.18, green: 0.38, blue: 0.79, alpha: 1)
        }

        func mix(_ a: CGColor, _ b: CGColor, _ fraction: CGFloat) -> CGColor {
            guard let a = NSColor(cgColor: a), let b = NSColor(cgColor: b) else { return b }
            return a.blended(withFraction: fraction, of: b)?.cgColor ?? b.cgColor
        }
    }
}

/// `RuneSpellView` for the panel header.
struct RuneSpellIcon: NSViewRepresentable {
    let state: SpellState

    func makeNSView(context: Context) -> RuneSpellView { RuneSpellView(haloRadius: 17) }
    func updateNSView(_ view: RuneSpellView, context: Context) { view.show(state) }
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: RuneSpellView, context: Context) -> CGSize? { RuneSpellView.size }
}

/// Plays the spell over the menu bar icon. `MenuBarExtra` can only show a still image, so the label goes
/// blank while a `RuneSpellView` on the same button takes its place.
@MainActor
final class MenuBarSpell: ObservableObject {
    @Published private(set) var isPlaying = false
    private var view: RuneSpellView?
    private var state = SpellState()
    private var changes: AnyCancellable?
    private var ending: Task<Void, Never>?

    func bind(_ manager: DaemonManager) {
        guard changes == nil else { return }
        // The publisher fires before a change; the main queue delivers it after.
        changes = manager.objectWillChange.receive(on: DispatchQueue.main).sink { [weak self, weak manager] _ in
            guard let self, let manager else { return }
            self.show(manager.spell)
        }
    }

    private func show(_ next: SpellState) {
        guard next != state else { return }
        let last = state
        state = next
        let active = next.act == .speaking || next.act == .working
        // A quick retry can start and land between two polls, so a landing starts the spell too.
        if active || next.deliveries > last.deliveries, !isPlaying { begin(from: last) }
        guard isPlaying, let view else { return }
        view.show(next)
        ending?.cancel()
        if active { return }
        ending = Task { [weak self] in
            try? await Task.sleep(for: .seconds(next.act == .stopped ? 0 : 0.9))
            guard !Task.isCancelled, let self else { return }
            self.isPlaying = false
            view.isHidden = true
        }
    }

    private func begin(from last: SpellState) {
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion, let button = Self.statusButton() else { return }
        if view?.superview !== button {
            view?.removeFromSuperview()
            let view = RuneSpellView(haloRadius: button.bounds.height / 2) // The menu bar cuts off anything taller.
            view.show(last) // So it can tell when the count goes up.
            view.setAccessibilityElement(false)
            view.translatesAutoresizingMaskIntoConstraints = false
            button.addSubview(view)
            NSLayoutConstraint.activate([
                view.centerXAnchor.constraint(equalTo: button.centerXAnchor),
                view.centerYAnchor.constraint(equalTo: button.centerYAnchor),
            ])
            self.view = view
        }
        view?.isHidden = false
        isPlaying = true
    }

    /// `MenuBarExtra` keeps its status item private, so look for the button in the app's windows.
    private static func statusButton() -> NSStatusBarButton? {
        var views = NSApp.windows.compactMap(\.contentView)
        while let view = views.popLast() {
            if let button = view as? NSStatusBarButton { return button }
            views += view.subviews
        }
        return nil
    }
}
