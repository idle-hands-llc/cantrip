import QtQuick
Item {
  property string moduleName
  property string ipcTarget
  property bool opened: false
  property var bar: null
  function close() { opened = false }
  function toggle() { opened = !opened }
  function switchPanel(direction) {}
}
