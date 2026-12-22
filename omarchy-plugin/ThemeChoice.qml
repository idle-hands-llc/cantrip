import QtQuick
import QtQuick.Controls as Controls
import qs.Commons

Controls.Button {
  id: choice
  required property var picker
  required property var modelData
  property bool compact: false
  property bool keyboardSelected: false
  readonly property bool isCurrent: picker.configuredTheme === modelData.id
  readonly property bool isOff: modelData.id === "none"
  readonly property bool isCustom: modelData.id.startsWith("custom/")
  readonly property var thumbnail: picker.thumbnailFor(modelData.id)
  readonly property string runningDiagnostic: picker.runningThemeDiagnostics[modelData.id] || ""
  readonly property string thumbnailStatus: {
    if (isOff) return "No glow"
    switch (thumbnail.status) {
    case "ready": return still.status === Image.Ready ? "" : "Loading still…"
    case "pending": return "Rendering…"
    case "failed_check": return "Check failed"
    case "unavailable_renderer": return choice.compact ? "No renderer" : "Renderer unavailable"
    case "obsolete": return "Theme changed"
    default: return "Not checked"
    }
  }
  readonly property string diagnostic: thumbnail.diagnostic || ""

  enabled: picker.pathsReady
  activeFocusOnTab: !compact
  text: modelData.name
  padding: Style.space(6)
  focusPolicy: compact ? Qt.NoFocus : Qt.StrongFocus
  Accessible.name: modelData.name + " (" + modelData.id + ")" + (isCurrent ? ", current" : "")
  Accessible.description: [thumbnailStatus, diagnostic, runningDiagnostic].filter(line => line).join(". ")
  Controls.ToolTip.visible: compact && (hovered || keyboardSelected)
  Controls.ToolTip.delay: 400
  Controls.ToolTip.text: [Accessible.name, Accessible.description].filter(line => line).join("\n")
  onClicked: picker.selectFlavor(modelData.id)
  Keys.onSpacePressed: function(event) { if (!event.isAutoRepeat) clicked() }
  Keys.onReturnPressed: function(event) { if (!event.isAutoRepeat) clicked() }
  Keys.onEnterPressed: function(event) { if (!event.isAutoRepeat) clicked() }

  background: Rectangle {
    radius: Style.cornerRadius
    color: choice.isCurrent ? Qt.rgba(picker.accent.r, picker.accent.g, picker.accent.b, 0.15)
      : choice.hovered ? picker.hoverFill : picker.subtleFill
    border.color: choice.activeFocus || choice.keyboardSelected ? picker.foreground
      : choice.isCurrent ? picker.accent : picker.subtleBorder
    border.width: choice.activeFocus || choice.keyboardSelected ? 2 : 1
  }

  contentItem: Column {
    spacing: Style.space(4)

    Rectangle {
      width: parent.width
      height: Math.max(Style.font.caption * 3, width * (choice.compact ? 0.37 : 0.5625))
      radius: Style.cornerRadius
      color: picker.subtleFill
      Image {
        id: still
        anchors.fill: parent
        fillMode: Image.PreserveAspectFit
        source: thumbnail.status === "ready" ? "file://" + thumbnail.path.split("/").map(encodeURIComponent).join("/") : ""
        asynchronous: true
        cache: false
        Accessible.ignored: true
        onStatusChanged: if (status === Image.Error) picker.thumbnailImageFailed(choice.thumbnail)
      }
      Text {
        anchors.fill: parent
        anchors.margins: Style.space(2)
        visible: still.status !== Image.Ready
        horizontalAlignment: Text.AlignHCenter
        verticalAlignment: Text.AlignVCenter
        textFormat: Text.PlainText
        wrapMode: Text.Wrap
        text: choice.thumbnailStatus
        font.family: picker.fontFamily
        font.pixelSize: Style.font.caption
        color: picker.foreground
      }
    }

    Text {
      width: parent.width
      text: choice.text
      textFormat: Text.PlainText
      elide: choice.compact ? Text.ElideRight : Text.ElideNone
      wrapMode: choice.compact ? Text.NoWrap : Text.Wrap
      font.family: picker.fontFamily
      font.pixelSize: choice.compact ? Style.font.caption : Style.font.bodySmall
      font.bold: choice.isCurrent
      color: picker.foreground
    }

    Text {
      visible: text !== ""
      width: parent.width
      text: [choice.isCurrent ? "Current" : "", choice.compact && choice.isCustom ? "Custom" : ""].filter(label => label).join(" · ")
      wrapMode: Text.Wrap
      font.family: picker.fontFamily
      font.pixelSize: Style.font.caption
      color: picker.foreground
    }

    Text {
      visible: !choice.compact && choice.isCustom
      width: parent.width
      text: modelData.id
      textFormat: Text.PlainText
      wrapMode: Text.Wrap
      font.family: picker.fontFamily
      font.pixelSize: Style.font.caption
      color: picker.foreground
    }

    Text {
      visible: !choice.compact && text !== ""
      width: parent.width
      text: [choice.diagnostic, choice.runningDiagnostic].filter(line => line).join("\n")
      textFormat: Text.PlainText
      wrapMode: Text.Wrap
      font.family: picker.fontFamily
      font.pixelSize: Style.font.caption
      color: picker.foreground
    }
  }
}
