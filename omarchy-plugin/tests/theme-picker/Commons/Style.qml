pragma Singleton
import QtQuick
QtObject {
  readonly property int cornerRadius: 5
  readonly property var font: ({ family: "sans-serif", icon: 16, body: 14, bodySmall: 12, caption: 10 })
  function space(value) { return value }
}
