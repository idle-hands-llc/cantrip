import QtQuick
import qs.Commons
import qs.Commons as Commons

// Four bars use fixed heights when idle and animate while active.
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

  readonly property real barWidth: Math.max(1.6, Math.round(iconSize * 0.14 * 2) / 2)
  readonly property real gap: Math.max(1.2, (iconSize - barWidth * 4) / 3)
  readonly property var restHeights: [0.38, 0.88, 0.62, 0.44]
  readonly property var waveSpeeds: [5.4, 7.2, 6.3, 8.1]
  readonly property var waveOffsets: [0.0, 1.4, 2.8, 4.1]

  FrameAnimation {
    running: root.active
    onTriggered: root.phase += Math.min(frameTime, 0.05)
  }

  function barHeight(index) {
    var base = restHeights[index]
    if (!root.active) return Math.max(2, root.iconSize * base)
    var wave = 0.5 + 0.5 * Math.sin(root.phase * waveSpeeds[index] + waveOffsets[index])
    var frac = 0.24 + 0.72 * wave
    return Math.max(2, root.iconSize * frac)
  }

  opacity: stopped ? 0.38 : 1.0

  Repeater {
    model: 4
    Rectangle {
      required property int index
      width: root.barWidth
      height: root.barHeight(index)
      x: Math.round(index * (root.barWidth + root.gap))
      y: (root.height - height) / 2
      radius: width / 2
      color: root.color
    }
  }
}
