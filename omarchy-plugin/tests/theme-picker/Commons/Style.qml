pragma Singleton
import QtQuick
QtObject {
  readonly property int cornerRadius: 5
  property real textScale: 1
  readonly property var font: ({ family: "sans-serif", icon: 16 * textScale, body: 14 * textScale,
                                 bodySmall: 12 * textScale, caption: 10 * textScale })
  function space(value) { return value }
}
