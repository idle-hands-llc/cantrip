import QtQuick
Item {
  property Item anchorItem
  property Item owner
  property var bar
  property bool open
  property Item focusTarget
  property int contentWidth
  property int contentHeight
  property Component content
  readonly property Item loadedContent: loader.item
  readonly property int loadedContentHeight: loadedContent ? loadedContent.implicitHeight : 0
  function fittedContentWidth(preferred) { return preferred }
  function fittedContentHeight(preferred) { return preferred }
  Loader {
    id: loader
    active: parent.open
    width: parent.contentWidth
    height: parent.contentHeight
    sourceComponent: parent.content
  }
}
