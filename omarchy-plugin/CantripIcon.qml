import QtQuick
import QtQuick.Shapes
import qs.Commons
import qs.Commons as Commons

// The app icon's rune between two bars, matching the Mac menu bar. The bars wave while active.
Item {
  id: root

  property real iconSize: Style.font.icon
  property color color: Commons.Color.foreground
  property bool active: false
  property bool stopped: false

  property real phase: 0.0

  width: iconSize
  height: iconSize
  implicitWidth: iconSize
  implicitHeight: iconSize

  // Drawn on a 16 by 16 grid.
  readonly property real unit: iconSize / 16
  readonly property var waveSpeeds: [5.4, 7.2]
  readonly property var waveOffsets: [0.0, 1.4]

  FrameAnimation {
    running: root.active
    onTriggered: root.phase += Math.min(frameTime, 0.05)
  }

  // Bars stay shorter than the rune, so the icon keeps its size while they wave.
  function barHeight(index) {
    if (!root.active) return 3
    var wave = 0.5 + 0.5 * Math.sin(root.phase * waveSpeeds[index] + waveOffsets[index])
    return 3 + 8 * wave
  }

  opacity: stopped ? 0.38 : 1.0

  Shape {
    anchors.fill: parent
    preferredRendererType: Shape.CurveRenderer

    ShapePath {
      strokeColor: root.color
      strokeWidth: 1.9 * root.unit
      fillColor: "transparent"
      capStyle: ShapePath.RoundCap
      joinStyle: ShapePath.RoundJoin
      scale: Qt.size(root.unit, root.unit)

      PathPolyline { path: [Qt.point(5.6, 14.3), Qt.point(5.6, 1.7), Qt.point(11.1, 5.2)] }
      PathMove { x: 5.6; y: 5.7 }
      PathLine { x: 11.1; y: 9.3 }
      PathMove { x: 1; y: 8 - root.barHeight(0) / 2 }
      PathLine { x: 1; y: 8 + root.barHeight(0) / 2 }
      PathMove { x: 15; y: 8 - root.barHeight(1) / 2 }
      PathLine { x: 15; y: 8 + root.barHeight(1) / 2 }
    }
  }
}
