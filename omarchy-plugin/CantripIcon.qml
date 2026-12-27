import QtQuick
import QtQuick.Shapes
import qs.Commons
import qs.Commons as Commons

// The app icon's rune between two bars, matching the Mac menu bar. While Cantrip listens, the rune
// becomes other runes; while it transcribes they race; when the text lands it flares and settles.
// The light spreads past the icon's own size.
Item {
  id: root

  property real iconSize: Style.font.icon
  property color color: Commons.Color.foreground
  property color accent: Commons.Color.accent
  property string phase: "idle"
  property int landings: 0 // Increases each time dictated text reaches its destination.

  readonly property bool speaking: phase === "listening" || phase === "preview"
  readonly property bool working: phase === "transcribing" || phase === "pasting"
  readonly property bool active: speaking || working
  // Older Omarchy versions have no reduceMotion.
  readonly property bool still: Style.reduceMotion === true

  width: iconSize
  height: iconSize
  implicitWidth: iconSize
  implicitHeight: iconSize
  opacity: phase === "stopped" ? 0.38 : 1.0

  // Drawn on a 16 by 16 grid.
  readonly property real unit: iconSize / 16

  // Four strokes each, so any rune can become any other. Cantrip's own Ansuz is first, then Raido,
  // Kenaz, Mannaz, Wunjo, Gebo and Dagaz. Check a rune's modern use before adding it: hate groups
  // have taken up several, including Othala, Sowilo, Tiwaz, Algiz, Eihwaz and Hagalaz.
  readonly property var runes: [
    [[5.6, 14.3, 5.6, 1.7], [5.6, 1.7, 11.1, 5.2], [5.6, 5.7, 11.1, 9.3], [5.6, 5.7, 11.1, 9.3]],
    [[5.2, 14.3, 5.2, 1.7], [5.2, 1.7, 10.8, 4.8], [10.8, 4.8, 5.2, 8], [5.2, 8, 11.2, 14.3]],
    [[10.8, 2.6, 5.4, 8], [10.8, 2.6, 5.4, 8], [5.4, 8, 10.8, 13.4], [5.4, 8, 10.8, 13.4]],
    [[4.3, 14, 4.3, 2], [4.3, 2, 11.7, 8], [11.7, 2, 4.3, 8], [11.7, 2, 11.7, 14]],
    [[5.6, 14.3, 5.6, 1.7], [5.6, 1.7, 11, 4.9], [11, 4.9, 5.6, 8.1], [11, 4.9, 5.6, 8.1]],
    [[4.5, 2.2, 11.5, 13.8], [4.5, 2.2, 11.5, 13.8], [11.5, 2.2, 4.5, 13.8], [11.5, 2.2, 4.5, 13.8]],
    [[4.3, 13.5, 4.3, 2.5], [4.3, 2.5, 11.7, 13.5], [11.7, 2.5, 4.3, 13.5], [11.7, 2.5, 11.7, 13.5]]
  ]
  property int rune: 0
  property var from: runes[0]
  property real beat: 1      // Seconds since the rune last began to change.
  property real clock: 1     // Seconds since the phase last changed.
  property real landed: 1    // Seconds since text last landed.
  property real power: 0     // How lit the icon is, 0 to 1.
  readonly property real morphTime: working ? 0.12 : speaking ? 0.3 : 0.18
  readonly property real beatTime: working ? 0.17 : 0.74

  readonly property var strokes: {
    var k = ease(beat / morphTime), to = runes[rune]
    return from.map((line, i) => line.map((v, j) => v + (to[i][j] - v) * k))
  }
  readonly property var paths: strokes.map(s => [Qt.point(s[0], s[1]), Qt.point(s[2], s[3])])

  readonly property real pulse: active ? Math.max(0, 1 - Math.abs(beat - morphTime / 2) / (morphTime * 0.9)) : 0
  readonly property real charge: working ? clamp(clock / 1.4) : 0
  readonly property real flare: Math.pow(1 - clamp(landed / 0.8), 3)

  readonly property bool onDark: color.hslLightness > 0.5
  readonly property color bright: onDark ? Qt.lighter(accent, 1.5) : accent
  readonly property color violet: onDark ? "#b9a6ff" : "#6a4fd0"

  function clamp(x) { return Math.min(1, Math.max(0, x)) }
  function ease(x) { x = clamp(x); return x * x * (3 - 2 * x) }
  function mix(a, b, k) {
    k = clamp(k)
    return Qt.rgba(a.r + (b.r - a.r) * k, a.g + (b.g - a.g) * k, a.b + (b.b - a.b) * k, 1)
  }
  function scatter(n) { var x = Math.sin(n * 127.1 + 11.7) * 43758.5453; return x - Math.floor(x) }

  function change(next) {
    from = strokes
    rune = next
    beat = 0
  }

  function restart() {
    if (still) {
      from = runes[0]
      rune = 0
      power = active ? 1 : 0
      return
    }
    clock = 0
    if (active && rune === 0) change(1)
    else if (!active && rune !== 0) change(0)
  }

  onActiveChanged: restart()
  onWorkingChanged: clock = 0
  onStillChanged: restart()
  onLandingsChanged: {
    if (still) return
    landed = 0
    power = 0
  }
  Component.onCompleted: {
    landed = 1 // Earlier landings are not news.
    if (active) restart()
  }

  FrameAnimation {
    running: !root.still && (root.active || root.clock < 1 || root.landed < 1)
    onTriggered: {
      var dt = Math.min(frameTime, 0.05)
      root.clock += dt
      root.landed += dt
      root.beat += dt
      root.power = root.clamp(root.power + (root.active ? dt / 0.3 : -dt / 0.4))
      if (root.active && root.beat >= root.beatTime) root.change((root.rune + 1) % root.runes.length)
    }
  }

  component Halo: Shape {
    id: halo
    property color tint
    readonly property real radius: 17 * root.unit
    x: root.width / 2 - radius
    y: root.height / 2 - radius
    width: 2 * radius
    height: 2 * radius
    visible: opacity > 0
    ShapePath {
      strokeWidth: -1
      fillGradient: RadialGradient {
        centerX: halo.radius; centerY: halo.radius; centerRadius: halo.radius
        focalX: centerX; focalY: centerY
        GradientStop { position: 0; color: halo.tint }
        GradientStop { position: 0.45; color: Qt.alpha(halo.tint, 0.35) }
        GradientStop { position: 1; color: Qt.alpha(halo.tint, 0) }
      }
      PathAngleArc {
        centerX: halo.radius; centerY: halo.radius; radiusX: halo.radius; radiusY: halo.radius
        startAngle: 0; sweepAngle: 360
      }
    }
  }

  component Lines: Shape {
    id: lines
    property var paths
    property real thickness: 1.9
    property color tint
    anchors.fill: parent
    preferredRendererType: Shape.CurveRenderer
    visible: opacity > 0
    ShapePath {
      strokeColor: lines.tint
      strokeWidth: lines.thickness * root.unit
      fillColor: "transparent"
      capStyle: ShapePath.RoundCap
      joinStyle: ShapePath.RoundJoin
      scale: Qt.size(root.unit, root.unit)
      PathMultiline { paths: lines.paths }
    }
  }

  Halo { tint: root.accent; opacity: root.power * (0.32 + 0.25 * root.charge) * (1 - root.pulse) }
  Halo { tint: root.violet; opacity: root.power * 0.7 * root.pulse }
  Halo { tint: root.bright; opacity: 0.75 * root.flare }

  Repeater {
    model: 5
    Rectangle {
      required property int index
      readonly property real life: root.clamp(root.beat / 0.6)
      readonly property real angle: root.scatter(root.rune * 7 + index) * 2 * Math.PI
      readonly property real reach: (5 + 6 * (1 - Math.pow(1 - life, 3))) * root.unit
      visible: root.speaking && !root.still && life < 1
      width: 1.6 * (1 - life) * root.unit
      height: width
      radius: width / 2
      x: root.width / 2 + reach * Math.cos(angle) - radius
      y: root.height / 2 + reach * Math.sin(angle) - radius
      color: root.violet
      opacity: 1 - life
    }
  }

  readonly property real glow: Math.max(root.power * (0.5 + 0.5 * Math.max(root.pulse, root.charge)), root.flare)
  readonly property color glowTint: mix(accent, violet, pulse)
  Lines { paths: root.paths; thickness: 5.4; tint: root.glowTint; opacity: 0.22 * root.glow }
  Lines { paths: root.paths; thickness: 3.6; tint: root.glowTint; opacity: 0.4 * root.glow }
  Lines {
    readonly property real reach: 1.5 + 2.5 * root.flare
    paths: [1, 15].map(x => [Qt.point(x, 8 - reach), Qt.point(x, 8 + reach)])
    tint: root.mix(root.color, root.bright, root.power)
    opacity: 1 - 0.45 * root.power
  }
  Lines {
    paths: root.paths
    tint: root.mix(root.color, root.mix(root.bright, root.color, root.pulse + root.charge * 0.5), root.power)
  }
}
