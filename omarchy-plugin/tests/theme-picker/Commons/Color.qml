pragma Singleton
import QtQuick
QtObject {
  property bool light: false
  readonly property color background: light ? "#fffdf7" : "#22241f"
  readonly property color foreground: light ? "#242720" : "#eeeedd"
  readonly property color accent: light ? "#375d2d" : "#b0d0a0"
  readonly property color urgent: light ? "#8c2525" : "#ff7575"
}
