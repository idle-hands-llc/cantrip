import QtQuick
import Quickshell
import Quickshell.Wayland

ShellRoot {
  PanelWindow {
    color: "#142e47"
    anchors { top: true; bottom: true; left: true; right: true }
    exclusionMode: ExclusionMode.Ignore
    WlrLayershell.layer: WlrLayer.Overlay
    WlrLayershell.namespace: "cantrip-portable-fragment-proof"

    ShaderEffect {
      anchors.fill: parent
      opacity: 0.625
      property real u_time: 1.75
      property real u_level: 0.5
      property real u_radius: 4
      property real u_style: 0
      property vector2d u_resolution: Qt.vector2d(width, height)
      property vector4d u_rect: Qt.vector4d(12, 7, 36, 28)
      property color u_accent: "#334d66"
      property color u_secondary: "#99331a"
      property color u_highlight: "#26b380"
      property color u_warm: "#e6734d"
      property vector4d u_bands: Qt.vector4d(0.1, 0.3, 0.7, 0.9)
      property vector4d u_extra: Qt.vector4d(0.25, 1, 0.375, 1.25)
      property vector4d u_w0: Qt.vector4d(-0.8, 0, 0, 0)
      property vector4d u_w1: Qt.vector4d(0, 0, 0, 0)
      property vector4d u_w2: Qt.vector4d(0, 0, 0, 0)
      property vector4d u_w3: Qt.vector4d(0, 0, 0, -0.4)
      property vector4d u_w4: Qt.vector4d(0.8, 0, 0, 0)
      property vector4d u_w5: Qt.vector4d(0, 0, 0, 0)
      property vector4d u_w6: Qt.vector4d(0, 0, 0, 0)
      property vector4d u_w7: Qt.vector4d(0, 0, 0, 0.6)
      fragmentShader: Qt.resolvedUrl("portable-pixels.frag.qsb")
      onStatusChanged: console.log("portable ShaderEffect status", status, log)
    }
  }
}
