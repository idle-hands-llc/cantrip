import QtQuick
Item {
  property var bar
  property bool active
  property string tooltipText
  property Component iconComponent
  readonly property int iconSize: 16
  signal pressed(int button)
  implicitWidth: iconSize
  implicitHeight: iconSize
}
