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

/// The rune in a voice wave, as an incantation. While Cantrip listens, the rune becomes other runes; while
/// it transcribes they race; when the text lands it flares and settles.
///
/// Core Animation plays the loops outside this process. Animating the icon here saturates the main
/// thread, which starves the hotkey event tap and the overlay.
@MainActor
final class RuneSpellView: NSView {
    static let size = NSSize(width: 20, height: 16)

    // Four strokes each, so any rune can become any other: the same runes as `CantripIcon.qml`. Cantrip's own
    // Ansuz is first, then Raido, Kenaz, Mannaz, Wunjo, Gebo and Dagaz. Check a rune's modern use before adding
    // it: hate groups have taken up several, including Othala, Sowilo, Tiwaz, Algiz, Eihwaz and Hagalaz.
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

    /// The 20 by 16 grid, with y pointing down.
    let stage = CALayer()
    private let accentHalo = CAGradientLayer()
    private let violetHalo = CAGradientLayer()
    private let flare = CAGradientLayer()
    private let sparks = CAReplicatorLayer()
    private let spark = CALayer()
    private let bars = CAShapeLayer()
    private let rune = CAShapeLayer()
    private var state: SpellState?

    init(haloRadius: CGFloat) {
        super.init(frame: NSRect(origin: .zero, size: Self.size))
        wantsLayer = true
        stage.bounds = CGRect(origin: .zero, size: Self.size)
        let center = CGPoint(x: 10, y: 8)
        for halo in [accentHalo, violetHalo, flare] {
            halo.type = .radial
            halo.startPoint = CGPoint(x: 0.5, y: 0.5)
            halo.endPoint = CGPoint(x: 1, y: 1)
            halo.locations = [0, 0.45, 1]
            halo.bounds = CGRect(x: 0, y: 0, width: 2 * haloRadius, height: 2 * haloRadius)
            halo.position = center
            halo.opacity = 0
            stage.addSublayer(halo)
        }
        sparks.frame = stage.bounds
        sparks.instanceCount = 5
        sparks.instanceTransform = CATransform3DMakeRotation(2 * .pi / 5, 0, 0, 1)
        spark.bounds = CGRect(x: 0, y: 0, width: 1.6, height: 1.6)
        spark.cornerRadius = 0.8
        spark.position = center
        spark.opacity = 0
        sparks.addSublayer(spark)
        stage.addSublayer(sparks)
        for shape in [bars, rune] {
            shape.frame = stage.bounds
            shape.fillColor = nil
            shape.lineWidth = 1.9
            shape.lineCap = .round
            shape.lineJoin = .round
            stage.addSublayer(shape)
        }
        rune.path = Self.runes[0]
        rune.shadowOffset = .zero
        rune.shadowRadius = 0
        bars.path = Self.barPath(1.5)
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
        withoutActions { for layer in [bars, rune, spark] { layer.contentsScale = scale } }
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        perform()
    }

    func show(_ next: SpellState) {
        guard next != state else { return }
        let landed = state.map { next.deliveries > $0.deliveries } ?? false
        state = next
        perform(landed: landed)
    }

    private func perform(landed: Bool = false) {
        guard let state else { return }
        let colors = Colors(effectiveAppearance)
        let active = state.act == .speaking || state.act == .working
        let still = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        withoutActions {
            for (halo, tint) in [(accentHalo, colors.accent), (violetHalo, colors.violet), (flare, colors.bright)] {
                halo.colors = [tint, tint.copy(alpha: 0.35)!, tint.copy(alpha: 0)!]
            }
            spark.backgroundColor = colors.violet
            rune.shadowOpacity = 1
            rune.shadowColor = colors.accent
            stage.opacity = state.act == .stopped ? 0.35 : 1

            let fade = landed || still ? 0 : 0.35
            let working = state.act == .working
            let lit = active ? (working ? colors.mix(colors.bright, colors.base, 0.5) : colors.bright) : colors.base
            settle(rune, "path", Self.runes[0], over: still ? 0 : working ? 0.12 : 0.18)
            settle(rune, "strokeColor", lit, over: fade)
            settle(rune, "shadowRadius", active ? 2.5 : 0, over: fade)
            settle(bars, "strokeColor", active ? colors.bright : colors.base, over: fade)
            settle(bars, "opacity", active && !still ? 0.55 : 1, over: fade)
            settle(bars, "path", Self.barPath(active && still ? 4.5 : 1.5), over: 0)
            settle(accentHalo, "opacity", active ? (working ? 0.57 : 0.32) : 0, over: working ? 1.4 : fade)
            settle(violetHalo, "opacity", 0, over: fade)
            sparks.removeAllAnimations()
            spark.removeAllAnimations()
            if still { return }
            if active { chant(colors, lit: lit, working: working) }
            if landed {
                settle(flare, "opacity", 0, from: 0.75, over: 0.8)
                settle(rune, "shadowRadius", 0, from: 9, over: 0.8)
                settle(bars, "path", Self.barPath(1.5), from: Self.barPath(4), over: 0.8)
            }
        }
    }

    /// Each beat turns one rune into the next, with a pulse of violet light at the change.
    private func chant(_ colors: Colors, lit: CGColor, working: Bool) {
        let beat = working ? 0.17 : 0.74, change = working ? 0.12 : 0.3, start = working ? 0.12 : 0
        let count = Self.runes.count, total = beat * Double(count)
        var paths = [Self.runes[0]], times = [0.0]
        for index in 1...count {
            let next = Self.runes[index % count], began = Double(index - 1) * beat
            paths += [next, next]
            times += [(began + change) / total, Double(index) * beat / total]
        }
        loop(rune, "path", paths, times, every: total, after: start)

        let pulse = [0, change / 2 / beat, min(0.99, 1.4 * change / beat), 1]
        loop(rune, "strokeColor", [lit, colors.base, lit, lit], pulse, every: beat, after: start)
        loop(rune, "shadowColor", [colors.accent, colors.violet, colors.accent, colors.accent], pulse, every: beat, after: start)
        loop(rune, "shadowRadius", [2.5, 5, 2.5, 2.5], pulse, every: beat, after: start)
        loop(violetHalo, "opacity", [0, 0.7, 0, 0], pulse, every: beat, after: start)
        if working { return }

        let flight = [0, 0.6 / beat, 1]
        loop(spark, "opacity", [1, 0, 0], flight, every: beat, after: start)
        loop(spark, "transform.scale", [1, 0.1, 0.1], flight, every: beat, after: start)
        loop(spark, "position.x", [15, 21, 21], flight, every: beat, after: start)
        let turns = CAKeyframeAnimation(keyPath: "transform.rotation.z") // The sparks leave at new angles each beat.
        turns.values = (0..<count).map { Double($0) * 2.4 }
        turns.keyTimes = (0...count).map { NSNumber(value: Double($0) / Double(count)) }
        turns.calculationMode = .discrete
        turns.duration = total
        turns.repeatCount = .infinity
        sparks.add(turns, forKey: "turns")
    }

    /// Ends a loop and moves to a resting value from wherever the layer is on screen.
    private func settle(_ layer: CALayer, _ key: String, _ value: Any, from: Any? = nil, over duration: Double) {
        let current = from ?? layer.presentation()?.value(forKeyPath: key) ?? layer.value(forKeyPath: key)
        layer.removeAnimation(forKey: "loop " + key)
        layer.removeAnimation(forKey: key)
        layer.setValue(value, forKeyPath: key)
        guard duration > 0 else { return }
        let animation = CABasicAnimation(keyPath: key)
        animation.fromValue = current
        animation.toValue = value
        animation.duration = duration
        animation.timingFunction = CAMediaTimingFunction(name: .easeOut)
        layer.add(animation, forKey: key)
    }

    private func loop(_ layer: CALayer, _ key: String, _ values: [Any], _ times: [Double], every duration: Double, after delay: Double) {
        let animation = CAKeyframeAnimation(keyPath: key)
        animation.values = values
        animation.keyTimes = times.map { NSNumber(value: $0) }
        animation.timingFunctions = (1..<values.count).map { _ in CAMediaTimingFunction(name: .easeInEaseOut) }
        animation.duration = duration
        animation.repeatCount = .infinity
        animation.beginTime = layer.convertTime(CACurrentMediaTime(), from: nil) + delay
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

    private static func barPath(_ reach: CGFloat) -> CGPath {
        lines([3, 17].map { [$0, 8 - reach, $0, 8 + reach] })
    }

    private struct Colors {
        let base, accent, bright, violet: CGColor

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
        state = next
        let active = next.act == .speaking || next.act == .working
        if active, !isPlaying { begin() }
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

    private func begin() {
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion, let button = Self.statusButton() else { return }
        if view?.superview !== button {
            view?.removeFromSuperview()
            let view = RuneSpellView(haloRadius: button.bounds.height / 2) // The menu bar cuts off anything taller.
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
