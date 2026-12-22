import QtQuick
import QtQuick.Window
import QtQuick.Controls as Controls
import qs.Commons
import qs.Commons as Commons

Window {
  id: gallery
  required property var picker
  title: "Cantrip — Glow themes"
  width: Style.space(620)
  height: Style.space(660)
  minimumWidth: Style.space(280)
  // Reserve room to browse below the wrapped header, even with enlarged text.
  minimumHeight: Math.ceil(Math.max(Style.space(240), header.implicitHeight + 2 * frame.anchors.margins
    + scroll.anchors.topMargin + Math.max(Style.space(120), Style.font.body * 7)))
  onMinimumHeightChanged: if (gallery.height < gallery.minimumHeight) gallery.height = gallery.minimumHeight
  // This is a toplevel, not a child window of the bar popup.
  transientParent: null
  color: Commons.Color.background || nativePalette.window
  SystemPalette { id: nativePalette }
  readonly property string commandStatus: [picker.themeSaveError, picker.themeSaveNotice,
    picker.previewCommandError, picker.selectionProgress].filter(line => line).join("\n")

  onVisibleChanged: if (visible) {
    if (commandStatus) status.Accessible.announce(commandStatus, Accessible.Polite)
    if (picker.isPreview || picker.isPickerPreview) previewStatus.Accessible.announce(previewStatus.text, Accessible.Polite)
  }

  function openAndFocus() {
    if (!visible) {
      scroll.contentY = 0
      show()
      closeButton.forceActiveFocus()
    }
    raise()
    requestActivate()
  }

  function reveal(item) {
    if (!item.activeFocus) return
    var top = item.mapToItem(body, 0, 0).y
    if (top < scroll.contentY || item.height >= scroll.height) scroll.contentY = top
    else if (top + item.height > scroll.contentY + scroll.height) scroll.contentY = top + item.height - scroll.height
  }

  component GalleryText: Text {
    width: parent.width
    textFormat: Text.PlainText
    wrapMode: Text.Wrap
    font.family: gallery.picker.fontFamily
    font.pixelSize: Style.font.bodySmall
    color: gallery.picker.foreground
  }

  component GalleryButton: Controls.Button {
    width: parent.width
    padding: Style.space(8)
    contentItem: GalleryText { width: parent.availableWidth; text: parent.text }
    background: Rectangle {
      radius: Style.cornerRadius
      color: parent.hovered ? gallery.picker.hoverFill : gallery.picker.subtleFill
      border.color: parent.activeFocus ? gallery.picker.foreground : gallery.picker.subtleBorder
      border.width: parent.activeFocus ? 2 : 1
    }
    Keys.onSpacePressed: function(event) { if (!event.isAutoRepeat) clicked() }
    Keys.onReturnPressed: function(event) { if (!event.isAutoRepeat) clicked() }
    Keys.onEnterPressed: function(event) { if (!event.isAutoRepeat) clicked() }
  }

  component ThemeGrid: Grid {
    required property var rows
    width: parent.width
    columns: Math.max(1, Math.floor((width + spacing) / Math.max(Style.space(178), Style.font.body * 12)))
    spacing: Style.space(8)
    Repeater {
      model: gallery.visible && gallery.picker.catalogPresented ? parent.rows : []
      ThemeChoice {
        picker: gallery.picker
        width: (parent.width - parent.spacing * (parent.columns - 1)) / parent.columns
        onActiveFocusChanged: gallery.reveal(this)
      }
    }
  }

  Item {
    id: frame
    anchors.fill: parent
    anchors.margins: Style.space(12)
    Keys.onEscapePressed: gallery.close()
    Keys.onPressed: function(event) {
      var key = event.key
      if (key !== Qt.Key_Home && key !== Qt.Key_PageUp && key !== Qt.Key_PageDown) return
      // Move focus before paging so no offscreen action stays armed.
      if (!scroll.activeFocus) {
        scroll.readingOrigin = gallery.activeFocusItem
        scroll.forceActiveFocus()
      }
      scroll.cancelFlick()
      var page = Math.max(1, scroll.height - 2 * Style.font.body)
      var bottom = scroll.originY + Math.max(0, scroll.contentHeight - scroll.height)
      var y = key === Qt.Key_Home ? scroll.originY : scroll.contentY + (key === Qt.Key_PageDown ? page : -page)
      scroll.contentY = Math.max(scroll.originY, Math.min(y, bottom))
      event.accepted = true
    }

    Column {
      id: header
      anchors.top: parent.top
      width: parent.width
      spacing: Style.space(6)
      GalleryText {
        text: "Glow themes"
        font.pixelSize: Style.font.body
        font.bold: true
        Accessible.role: Accessible.Heading
      }
      GalleryButton {
        id: closeButton
        text: "Close gallery"
        onClicked: gallery.close()
      }
      GalleryText {
        id: previewStatus
        Accessible.role: Accessible.StatusBar
        Accessible.name: text
        text: gallery.picker.previewHint
        onTextChanged: if (gallery.visible) previewStatus.Accessible.announce(previewStatus.text, Accessible.Polite)
      }
      GalleryText {
        id: status
        Accessible.role: Accessible.StatusBar
        Accessible.name: text
        visible: text !== ""
        text: gallery.commandStatus
        onTextChanged: if (gallery.visible && status.text) status.Accessible.announce(status.text, Accessible.Polite)
        maximumLineCount: 3
        elide: Text.ElideRight
      }
    }

    Flickable {
      id: scroll
      anchors.top: header.bottom
      anchors.topMargin: Style.space(8)
      anchors.bottom: parent.bottom
      width: parent.width
      clip: true
      contentWidth: width
      contentHeight: body.implicitHeight
      flickableDirection: Flickable.VerticalFlick
      boundsBehavior: Flickable.StopAtBounds
      property Item readingOrigin
      Accessible.role: Accessible.Pane
      Accessible.name: "Theme catalog reading region"
      Accessible.focusable: true
      Keys.onPressed: function(event) {
        if (!scroll.activeFocus) return
        switch (event.key) {
          case Qt.Key_Tab:
          case Qt.Key_Backtab:
            var origin = scroll.readingOrigin
            scroll.readingOrigin = null
            if (origin && origin.visible && origin.enabled) origin.forceActiveFocus()
            else refreshButton.forceActiveFocus()
            break
          case Qt.Key_Return:
          case Qt.Key_Enter:
          case Qt.Key_Space:
            break
          default:
            return
        }
        event.accepted = true
      }
      Controls.ScrollBar.vertical: Controls.ScrollBar {
        policy: scroll.contentHeight > scroll.height ? Controls.ScrollBar.AlwaysOn : Controls.ScrollBar.AlwaysOff
      }

      Column {
        id: body
        width: scroll.width - Style.space(14)
        spacing: Style.space(10)

        GalleryButton {
          id: refreshButton
          text: "Refresh themes"
          onClicked: gallery.picker.refreshThemeCatalog()
          onActiveFocusChanged: if (activeFocus) scroll.contentY = scroll.originY
        }
        GalleryText {
          visible: text !== ""
          text: [status.truncated ? gallery.commandStatus : "", gallery.picker.catalogLoading ? "Loading themes…" : "",
            gallery.picker.configuredSummary, gallery.picker.configurationError, gallery.picker.catalogError,
            gallery.picker.pathsError, gallery.picker.runningThemeDiagnostic].filter(line => line).join("\n")
        }

        GalleryText {
          text: "Built-in"
          font.bold: true
          Accessible.role: Accessible.Heading
        }
        GalleryText {
          visible: gallery.picker.catalogPresented && !gallery.picker.builtinThemes.length
          text: "No built-in themes available. Refresh themes or update Cantrip."
        }
        GalleryButton {
          objectName: "retryBuiltInThumbnails"
          visible: gallery.picker.catalogPresented && gallery.picker.builtinThemes.some(row => gallery.picker.hasThumbnailWork(row, true))
          text: "Retry built-in thumbnails"
          onClicked: gallery.picker.queueBuiltInThumbnails(true)
          onActiveFocusChanged: gallery.reveal(this)
        }
        ThemeGrid { rows: gallery.picker.builtinThemes }

        GalleryText {
          text: "Custom"
          font.bold: true
          Accessible.role: Accessible.Heading
        }
        GalleryText {
          visible: gallery.picker.catalogPresented && !gallery.picker.customThemes.length && !gallery.picker.catalogError
          text: "No custom themes found. Run cantrip theme new to create one, then refresh."
        }
        GalleryText {
          visible: gallery.picker.catalogPresented && gallery.picker.customThemes.length > 0
          text: "Custom thumbnails run trusted local shader code on your GPU, without a sandbox. Rendering applies only to the revisions shown here and does not select a theme."
        }
        GalleryButton {
          objectName: "renderCustomThumbnails"
          visible: gallery.picker.catalogPresented && gallery.picker.customThemes.some(row => gallery.picker.hasThumbnailWork(row, true))
          text: "Render custom thumbnails"
          onClicked: gallery.picker.renderCustomThumbnails()
          onActiveFocusChanged: gallery.reveal(this)
        }
        ThemeGrid { rows: gallery.picker.customThemes }
      }
    }

    Rectangle {
      anchors.fill: scroll
      anchors.margins: -2
      color: "transparent"
      border.color: gallery.picker.foreground
      border.width: 2
      visible: scroll.activeFocus
      Accessible.ignored: true
    }
  }
}
