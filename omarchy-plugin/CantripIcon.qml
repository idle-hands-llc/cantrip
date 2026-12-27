import QtQuick
import QtQuick.Shapes
import qs.Commons
import qs.Commons as Commons

// The app icon's rune between two bars, matching the Mac menu bar. While Cantrip listens, the bars become
// wisps that circle the rune, and each one that passes in front leaves a new rune behind. While Cantrip
// transcribes, the wisps spin inward and the runes race. When the text lands they merge in a flash.
// The light spreads past the icon's own size.
Item {
  id: root

  property real iconSize: Style.font.icon
  property color color: Commons.Color.foreground
  property color accent: Commons.Color.accent
  property string phase: "idle"
  property int landings: 0 // Increases each time dictated text reaches its destination.

  readonly property bool working: phase === "transcribing" || phase === "pasting"
  readonly property bool active: working || phase === "listening" || phase === "preview"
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
  readonly property real tempo: 0.74 // Seconds between runes while listening: half a wisp's orbit.
  readonly property real beatTime: working ? 0.17 : tempo
  readonly property real morphTime: working ? 0.12 : active ? 0.3 : 0.18

  property bool ready: false // The handlers below also fire while the icon is being created.
  property int rune: 0
  property var from: runes[0]
  property real beat: 1      // Seconds since the rune last began to change.
  property real spell: 0     // Seconds since dictation began.
  property real workedAt: Infinity // When transcribing began, on the spell's clock.
  property real ended: 1     // Seconds since dictation ended.
  property real landed: 1    // Seconds since text last landed.
  property real power: 0     // How lit the icon is, 0 to 1.

  readonly property var strokes: {
    var k = ease(beat / morphTime), to = runes[rune]
    return from.map((line, i) => line.map((v, j) => v + (to[i][j] - v) * k))
  }
  readonly property var paths: strokes.map(s => [Qt.point(s[0], s[1]), Qt.point(s[2], s[3])])
  readonly property real pulse: active && !still ? Math.max(0, 1 - Math.abs(beat - morphTime / 2) / (morphTime * 0.9)) : 0
  readonly property real charge: working ? clamp((spell - workedAt) / 1.4) : 0
  readonly property real burst: 1 - Math.pow(1 - clamp(landed / 0.8), 3)

  readonly property bool onDark: color.hslLightness > 0.5
  readonly property color bright: onDark ? Qt.lighter(accent, 1.5) : accent
  readonly property color violet: onDark ? "#b9a6ff" : "#6a4fd0"
  readonly property color blue: onDark ? "#78aaff" : "#2f62c9"
  readonly property var hues: [bright, color, violet, blue, bright]

  function clamp(x) { return Math.min(1, Math.max(0, x)) }
  function ease(x) { x = clamp(x); return x * x * (3 - 2 * x) }
  function mix(a, b, k) {
    k = clamp(k)
    return Qt.rgba(a.r + (b.r - a.r) * k, a.g + (b.g - a.g) * k, a.b + (b.b - a.b) * k, 1)
  }

  // Where a wisp is at a time on the spell's clock. It leaves its bar, then crosses in front of the rune in
  // the middle of every other change.
  function wispAt(fromRight, time) {
    var worked = Math.max(0, time - workedAt), rush = Math.min(worked, 1.4)
    var turn = (time - 0.15) / (2 * tempo) + 1.1 * rush * rush + 3.08 * (worked - rush)
    var angle = 2 * Math.PI * turn + (fromRight ? 1 : 3) * Math.PI / 2
    var reach = 1 - 0.8 * Math.pow(rush / 1.4, 3), tilt = fromRight ? -0.45 : 0.45
    var x = 10 * reach * Math.cos(angle), y = 3.6 * reach * Math.sin(angle)
    var away = ease(time / 0.45) * (active ? 1 : 1 - ease(ended / 0.35)), home = fromRight ? 15 : 1
    return {
      x: home + (8 + x * Math.cos(tilt) - y * Math.sin(tilt) - home) * away,
      y: 8 + (x * Math.sin(tilt) + y * Math.cos(tilt)) * away,
      depth: Math.sin(angle)
    }
  }

  function change(next) {
    from = strokes
    rune = next
    beat = 0
  }

  function restart() {
    if (!ready) return
    if (still) {
      from = runes[0]
      rune = 0
      beat = 1
      ended = 1
      landed = 1
      power = active ? 1 : 0
    } else if (active) {
      spell = 0
      workedAt = working ? 0 : Infinity
      change(1)
    } else {
      ended = 0
      change(0)
    }
  }

  onActiveChanged: restart()
  onStillChanged: restart()
  onWorkingChanged: if (working) workedAt = spell
  onLandingsChanged: {
    if (still) return
    landed = 0
    power = 0
  }
  Component.onCompleted: {
    ready = true
    landed = 1 // Earlier landings are not news.
    if (active) restart()
  }

  FrameAnimation {
    running: !root.still && (root.active || root.ended < 1 || root.landed < 1)
    onTriggered: {
      var dt = Math.min(frameTime, 0.05), late = root.beat + dt - root.beatTime
      root.spell += dt
      root.ended += dt
      root.landed += dt
      root.power = root.clamp(root.power + (root.active ? dt / 0.3 : -dt / 0.4))
      if (root.active && late >= 0) {
        root.change((root.rune + 1) % root.runes.length)
        root.beat = late // Keep time with the wisps.
      } else root.beat += dt
    }
  }

  component Halo: Shape {
    id: halo
    property color tint
    property real reach: 17
    property real cx: 8
    property real cy: 8
    readonly property real radius: reach * root.unit
    x: cx * root.unit - radius
    y: cy * root.unit - radius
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

  component Dot: Rectangle {
    property var at
    property real reach
    width: 2 * reach * root.unit
    height: width
    radius: width / 2
    x: at.x * root.unit - radius
    y: at.y * root.unit - radius
  }

  component Wisp: Item {
    id: wisp
    property bool fromRight: false
    readonly property var at: root.wispAt(fromRight, root.spell)
    readonly property color tint: fromRight ? root.bright : root.violet
    anchors.fill: parent
    z: at.depth >= 0 ? 1 : -1
    visible: root.power > 0 && !root.still
    opacity: root.power * (at.depth >= 0 ? 1 : 0.65)
    Repeater {
      model: wisp.visible ? 9 : 0
      Dot {
        required property int index
        readonly property real age: (index + 1) / 10
        at: root.wispAt(wisp.fromRight, Math.max(0, root.spell - age * 0.26))
        reach: 1.05 * (1 - age)
        color: wisp.tint
        opacity: 0.4 * (1 - age)
      }
    }
    Halo { cx: wisp.at.x; cy: wisp.at.y; reach: 3.8; tint: wisp.tint; opacity: 0.5 }
    Dot { at: wisp.at; reach: 1.1 + 0.2 * wisp.at.depth; color: root.mix(wisp.tint, root.color, 0.8) }
  }

  Halo { z: -2; tint: root.accent; opacity: root.power * (0.32 + 0.25 * root.charge) * (1 - root.pulse) }
  Halo { z: -2; tint: root.violet; opacity: root.power * 0.7 * root.pulse }
  Halo { z: -2; tint: root.bright; opacity: 0.75 * (1 - root.burst) }
  Wisp {}
  Wisp { fromRight: true }

  // The bars shrink into the wisps, and spring back out of the middle when text lands.
  Lines {
    readonly property real out: root.ease(root.landed / 0.4)
    readonly property real reach: root.still ? (root.active ? 4.5 : 1.5)
      : root.active ? 1.5 * (1 - root.ease(root.spell / 0.2))
      : (1.5 + 2.5 * (1 - root.burst)) * out * root.ease((root.ended - (root.landed < 1 ? 0 : 0.2)) / 0.2)
    paths: [1, 15].map(x => 8 + (x - 8) * out).map(x => [Qt.point(x, 8 - reach), Qt.point(x, 8 + reach)])
    tint: root.color
    visible: reach > 0
  }

  readonly property real glow: Math.max(root.power * (0.5 + 0.5 * Math.max(root.pulse, root.charge)), 1 - root.burst)
  readonly property color glowTint: mix(accent, violet, 0.3 + 0.7 * pulse)
  Lines { paths: root.paths; thickness: 5.4; tint: root.glowTint; opacity: 0.22 * root.glow }
  Lines { paths: root.paths; thickness: 3.6; tint: root.glowTint; opacity: 0.4 * root.glow }
  Lines { paths: root.paths; tint: root.color }

  // Color flows from stroke to stroke, and washes out at each change.
  Repeater {
    model: 4
    Lines {
      required property int index
      readonly property real hue: {
        var turn = root.spell * 0.42 + Math.max(0, root.spell - root.workedAt) * 0.48 - index * 0.16
        return (turn - Math.floor(turn)) * 4
      }
      readonly property int step: Math.min(3, Math.floor(hue))
      paths: [root.paths[index]]
      tint: root.mix(root.mix(root.hues[step], root.hues[step + 1], hue - step), root.color, root.pulse)
      opacity: root.power
    }
  }

  Shape {
    anchors.fill: parent
    preferredRendererType: Shape.CurveRenderer
    visible: root.landed < 0.8
    opacity: 0.7 * (1 - root.burst)
    ShapePath {
      strokeColor: root.bright
      strokeWidth: 1.1 * root.unit
      fillColor: "transparent"
      PathAngleArc {
        centerX: 8 * root.unit; centerY: centerX
        radiusX: (3 + 12 * root.burst) * root.unit; radiusY: radiusX
        startAngle: 0; sweepAngle: 360
      }
    }
  }

  // One glint on the rune's upper arm.
  Shape {
    id: glint
    readonly property real reach: 5 * Math.sin(Math.PI * root.clamp((root.landed - 0.1) / 0.55)) * root.unit
    x: 11.1 * root.unit
    y: 5.2 * root.unit
    rotation: root.landed * 46
    transformOrigin: Item.TopLeft
    preferredRendererType: Shape.CurveRenderer
    visible: reach > 0.01
    ShapePath {
      strokeWidth: -1
      fillColor: root.color
      PathPolyline {
        path: [0, 1, 2, 3, 4, 5, 6, 7, 8].map(i => {
          var reach = glint.reach * (i % 2 ? 0.17 : 1), angle = i * Math.PI / 4
          return Qt.point(reach * Math.cos(angle), reach * Math.sin(angle))
        })
      }
    }
  }
}
