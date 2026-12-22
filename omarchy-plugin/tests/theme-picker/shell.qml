import QtQuick
import Quickshell
import Quickshell.Io
import qs.Commons as Commons
import "Cantrip" as Cantrip

ShellRoot {
  id: test
  readonly property string home: Quickshell.env("HOME")
  readonly property string latest: "custom/z-" + "x".repeat(30)
  property string events: ""
  property string config: ""
  property int step: 0
  property int ticks: 0
  property int entered: 0
  property var keyboard: null
  property var checkpoint: ({})
  property int regressions: 0

  function mark(...prefixes) {
    var snapshot = {}
    for (var prefix of prefixes) snapshot[prefix] = count(prefix)
    checkpoint = snapshot
  }

  function since(prefix) { return count(prefix) - checkpoint[prefix] }

  function regression(ok, what) {
    if (ok) return
    console.error("picker regression: " + what)
    regressions++
  }

  function settling() { return ticks - entered < 80 }

  function pressKey(key, modifiers = Qt.NoModifier) {
    if (!keyboard) keyboard = Qt.createQmlObject('import QtTest; TestCase { when: false }', picker.themeGallery.contentItem)
    keyboard.keyClick(key, modifiers)
  }

  function readWithPages(viewport, item, from = 0, through = 1) {
    if (!viewport.activeFocus || !item || item.truncated) return false
    var top = item.mapToItem(viewport.contentItem, 0, 0).y
    var covered = viewport.contentY + viewport.height
    if (viewport.contentY > top + item.height * from) return false
    while (covered < top + item.height * through) {
      pressKey(Qt.Key_PageDown)
      var bottom = viewport.contentY + viewport.height
      if (viewport.contentY > covered || bottom <= covered) return false
      covered = bottom
    }
    return viewport.activeFocus
  }

  function check(ok, what) {
    if (!ok) {
      console.error("picker proof: " + what + "\n" + test.events)
      Qt.exit(1)
    }
    return ok
  }

  function find(parent, predicate) {
    if (predicate(parent)) return parent
    for (var child of parent.children) {
      var match = find(child, predicate)
      if (match) return match
    }
    return null
  }

  function card(id) {
    return find(picker.themeGallery.contentItem, item => item.modelData && item.modelData.id === id)
  }

  function panelCard(id) {
    return find(picker, item => item.compact && item.modelData.id === id)
  }

  function panelKeys() {
    return find(picker, item => typeof item.activateRequested === "function")
  }

  function count(prefix) {
    return events.split("\n").filter(line => line.startsWith(prefix)).length
  }

  function fixture(...args) {
    helper.command = ["/stage/usr/bin/cantrip-picker-fixture", "fixture"].concat(args)
    helper.running = true
  }

  FloatingWindow {
    visible: true
    color: Commons.Color.background
    implicitWidth: 368
    implicitHeight: 680
    Cantrip.Panel { id: picker }
  }

  Process {
    id: helper
    onExited: function(code) { test.check(code === 0, "fixture action failed: " + helper.command) }
  }
  FileView {
    id: eventFile
    path: test.home + "/events"
    onLoaded: test.events = text()
  }
  FileView {
    path: test.home + "/config.toml"
    watchChanges: true
    onLoaded: test.config = text()
    onFileChanged: reload()
  }

  Timer {
    interval: 100
    repeat: true
    running: true
    onTriggered: {
      eventFile.reload()
      if (!test.check(++test.ticks - test.entered < 300, "timed out at step " + test.step)) return
      if (helper.running) return
      switch (test.step) {
      case 0:
        if (!picker.pathsReady) return
        picker.opened = true
        break
      case 1:
        if (picker.shortThemes.length !== 3 || picker.thumbnailFor("horizon").status !== "ready"
            || picker.thumbnailFor("prism").status !== "unavailable_renderer") return
        if (!test.check(picker.shortThemes[1].id === "prism" && test.count("thumbnail custom/") === 0,
                        "Go order or passive custom trust was lost")) return
        test.fixture("shot", "panel-dark-failure")
        break
      case 2:
        var keys = test.panelKeys()
        if (!test.check(!!keys, "panel keyboard path is missing")) return
        keys.moveRequested(0, -1)
        keys.moveRequested(0, -1)
        if (!test.check(picker.actionIndex === picker.moreActionIndex, "More is not keyboard reachable")) return
        keys.activateRequested()
        break
      case 3:
        if (!picker.themeGallery.visible) return
        if (!test.check(picker.opened, "gallery did not allow both surfaces")) return
        picker.opened = false
        break
      case 4:
        if (!test.check(picker.themeGallery.visible && test.count("conditional-stop ") === 0
                        && !!test.card(test.latest) && test.count("thumbnail custom/") === 0,
                        "gallery did not survive panel dismissal, show full catalog or honor trust")) return
        test.fixture("shot", "gallery-dark")
        break
      case 5:
        test.pressKey(Qt.Key_Tab)
        var refresh = test.find(picker.themeGallery.contentItem, item => item.text === "Refresh themes" && item.activeFocus)
        if (!test.check(!!refresh, "Tab did not move from Close to Refresh")) return
        var retry = test.find(picker.themeGallery.contentItem, item => item.objectName === "retryBuiltInThumbnails")
        retry.forceActiveFocus()
        if (!test.check(retry.activeFocus, "retry thumbnail button cannot take keyboard focus")) return
        test.pressKey(Qt.Key_Return)
        break
      case 6:
        if (picker.thumbnailFor("prism").status !== "ready") return
        test.fixture("slow-thumb")
        break
      case 7:
        var render = test.find(picker.themeGallery.contentItem, item => item.objectName === "renderCustomThumbnails")
        if (!test.check(render && render.visible && render.enabled, "consent control was unavailable")) return
        render.click()
        break
      case 8:
        if (!test.count("thumbnail custom/slow a")) return
        if (!test.check(picker.thumbnailFor("custom/slow").status === "pending", "queued draw was not shown as pending")) return
        test.fixture("shot", "gallery-dark-loading")
        break
      case 9: test.fixture("edit"); break
      case 10: test.fixture("release"); break
      case 11:
        if (picker.thumbnailFor("custom/edit").revision !== "b".repeat(64) || !test.count("thumbnail custom/edit a")) return
        if (!test.check(test.count("thumbnail custom/edit a") === 1 && test.count("thumbnail custom/edit b") === 0
                        && picker.thumbnailFor("custom/edit").status === "unchecked",
                        "consent was reused for the edited revision or did not refresh after an obsolete reply")) return
        picker.renderCustomThumbnails()
        break
      case 12:
        if (picker.thumbnailFor("custom/edit").status !== "ready"
            || picker.thumbnailFor("custom/invalid").status !== "failed_check") return
        if (!test.check(test.card("custom/invalid").diagnostic.includes("shader check failed")
                        && test.card("custom/edit").runningDiagnostic.includes("Running session:"),
                        "unselected check failure or separate running diagnostic was hidden")) return
        Commons.Color.light = true
        Commons.Style.textScale = 2
        picker.themeGallery.width = 320
        Qt.callLater(function() { test.card(test.latest).forceActiveFocus() })
        break
      case 13:
        if (!test.check(test.card(test.latest).activeFocus && test.card(test.latest).width < 320,
                        "narrow gallery did not expose the long-label choice")) return
        test.fixture("shot", "gallery-light-narrow-large")
        break
      case 14:
        if (!test.check(test.card(test.latest).activeFocus, "gallery lost its focused card after resizing")) return
        test.pressKey(Qt.Key_Return)
        break
      case 15:
        if (!test.count("started " + test.latest) || picker.configuredTheme !== test.latest) return
        if (!test.check(test.config.includes(test.latest) && test.card(test.latest).isCurrent,
                        "keyboard activation failed to save, highlight and preview")) return
        picker.opened = true
        picker.themeGallery.close()
        break
      case 16:
        if (!test.count("stopped " + test.latest) || picker.phase !== "idle") return
        if (!test.check(test.count("conditional-stop ") === 1 && picker.pickerVisible
                        && picker.cursorActive && picker.actionIndex === picker.moreActionIndex,
                        "closing gallery left its preview running or failed to restore the open panel's cursor")) return
        picker.triggerAction("preview")
        picker.selectFlavor("custom/slow")
        break
      case 17:
        if (!test.count("begin custom/slow")) return
        picker.selectFlavor("custom/invalid")
        picker.selectFlavor("prism")
        test.fixture("release")
        break
      case 18:
        if (!picker.themeSaveError.includes("did not reload") || !test.config.includes("prism")) return
        if (!test.check(picker.configuredTheme === "prism" && !test.count("begin custom/invalid") && !test.count("start custom/slow"),
                        "rapid saves did not coalesce or saved vs reloaded was lost")) return
        picker.selectFlavor("custom/invalid")
        break
      case 19:
        if (!picker.themeSaveError.includes("failed preparation")) return
        if (!test.check(picker.configuredTheme === "prism" && picker.lastError === "fixture dictation failure", "failed save changed current or dictation error")) return
        test.fixture("fail-stop")
        break
      case 20: picker.triggerAction("preview"); break
      case 21:
        if (!picker.previewCommandError.includes("preview stop failed")) return
        picker.opened = false
        break
      case 22:
        if (!test.count("stopped prism")) return
        if (!test.check(test.count("conditional-stop prism") === 1, "last close did not use acquired proof exactly once")) return
        Commons.Color.light = false
        Commons.Style.textScale = 1
        test.fixture("independent")
        break
      case 23:
        if (picker.phase !== "preview") return
        picker.opened = true
        picker.selectFlavor("horizon")
        break
      case 24:
        if (!test.count("started horizon")) return
        picker.opened = false
        break
      case 25:
        if (test.ticks - test.entered < 5) return
        if (!test.check(test.count("conditional-stop ") === 2 && picker.phase === "preview", "picker adopted an independent preview")) return
        test.fixture("idle")
        break
      case 26:
        if (picker.phase !== "idle") return
        test.fixture("slow-start")
        break
      case 27:
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 28:
        if (test.count("start horizon") < 2) return
        picker.opened = false
        test.fixture("release")
        break
      case 29:
        if (test.count("conditional-stop horizon") < 1 || picker.phase !== "idle") return
        test.fixture("late-state")
        break
      case 30:
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 31:
        if (test.count("started horizon") !== 3 || !picker.isPickerPreview) return
        if (!test.check(picker.phase === "idle", "preview state was not delayed")) return
        test.fixture("slow-stop")
        break
      case 32: picker.opened = false; break
      case 33:
        if (test.count("conditional-stop horizon") < 2) return
        test.fixture("replace")
        break
      case 34: test.fixture("release"); break
      case 35:
        if (!test.count("conditional ignored")) return
        if (!test.check(picker.phase === "preview", "delayed stop killed a replacement capture")) return
        test.fixture("idle")
        break
      case 36:
        if (picker.phase !== "idle") return
        test.fixture("no-proof")
        break
      case 37:
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 38:
        if (test.count("started horizon") !== 4) return
        picker.opened = false
        test.fixture("dev")
        break
      case 39:
        if (picker.previewOwner !== "dev") return
        if (!test.check(test.count("conditional-stop ") === 4 && test.count("stop horizon") === 0, "proofless close interfered with preview")) return
        test.fixture("old")
        break
      case 40: picker.opened = true; break
      case 41:
        if (!picker.catalogError.includes("catalog unavailable")) return
        if (!test.check(picker.shortThemes.length === 7 && picker.customThemes.length === 0, "failed catalog lost built-in fallback")) return
        picker.openGallery()
        test.fixture("empty")
        break
      case 42: picker.refreshThemeCatalog(); break
      case 43:
        if (picker.catalogLoading || picker.catalogError !== "" || picker.customThemes.length) return
        test.fixture("shot", "gallery-dark-empty")
        break
      case 44: test.fixture("broken-config"); break
      case 45: picker.refreshThemeCatalog(); break
      case 46:
        if (!picker.configurationError) return
        if (!test.check(picker.configuredTheme === "" && !test.card("horizon").isCurrent,
                        "invalid configuration silently selected Horizon")) return
        test.fixture("shot", "gallery-dark-configuration-error")
        break
      case 47:
        picker.themeGallery.close()
        picker.opened = false
        test.fixture("restore-catalog")
        break
      case 48:
        picker.opened = true
        break
      case 49:
        if (!picker.catalogPresented || picker.configurationError) return
        picker.selectFlavor("custom/slow")
        break
      case 50:
        if (test.count("begin custom/slow") < 2) return
        picker.opened = false
        test.fixture("release")
        break
      case 51:
        if (!test.config.includes("custom/slow") || picker.savingTheme) return
        if (!test.check(!test.count("start custom/slow"), "save completed after close started live preview")) return
        test.fixture("missing")
        break
      case 52:
        picker.opened = true
        break
      case 53:
        if (!picker.catalogPresented) return
        if (!test.check(picker.missingTheme === "custom/slow" && picker.shortThemes.every(row => row.id !== "custom/slow"),
                        "reopening showed a deleted configured choice as available")) return
        test.fixture("idle")
        break
      case 54:
        if (picker.phase !== "idle") return
        picker.triggerAction("preview")
        break
      case 55:
        if (picker.phase !== "preview" || !test.count("started custom/slow")) return
        test.fixture("dictation")
        break
      case 56:
        if (picker.phase !== "listening") return
        picker.opened = false
        break
      case 57:
        if (test.count("conditional ignored") < 2) return
        if (!test.check(picker.phase === "listening", "closing after preemption disturbed dictation")) return
        test.fixture("idle")
        break
      case 58:
        if (picker.phase !== "idle") return
        picker.opened = true
        picker.triggerAction("preview")
        test.fixture("slow-stop")
        break
      case 59:
        if (picker.phase !== "preview") return
        picker.triggerAction("preview")
        break
      case 60:
        if (!test.count("stop custom/slow")) return
        picker.triggerAction("preview")
        test.fixture("release")
        break
      case 61:
        if (picker.phase !== "idle" || test.ticks - test.entered < 5) return
        if (!test.check(test.count("stop custom/slow") === 1 && test.count("started custom/slow") === 2,
                        "manual stop was replayed or restarted preview")) return
        test.fixture("restore-catalog")
        break
      case 62: test.fixture("independent"); break
      case 63:
        if (picker.phase !== "preview") return
        test.mark("begin custom/slow", "save custom/slow", "stop custom/slow", "conditional-stop ")
        picker.opened = true
        picker.selectFlavor("custom/slow")
        break
      case 64:
        if (!test.since("begin custom/slow")) return
        picker.triggerAction("preview")
        picker.opened = false
        test.fixture("release")
        break
      case 65:
        if (!test.since("save custom/slow") || ((picker.phase !== "idle" || !test.since("stop custom/slow")) && test.settling())) return
        test.regression(picker.phase === "idle" && test.since("stop custom/slow") === 1 && !test.since("conditional-stop "),
                        "explicit Stop did not drain after dismissal of a slow save with an independent capture")
        test.fixture("idle")
        break
      case 66:
        if (picker.phase !== "idle") return
        test.mark("started ", "conditional-stop ", "stop ")
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 67:
        if (!test.since("started ") || !picker.isPickerPreview) return
        test.fixture("fail-stop")
        break
      case 68: picker.opened = false; break
      case 69:
        if (!test.since("conditional-stop ") || (!picker.previewCommandError && test.settling())) return
        test.regression(picker.previewCommandError.includes("preview stop failed") && picker.phase === "preview",
                        "failed conditional stop did not report the error and leave capture active for retry")
        picker.opened = true
        break
      case 70:
        if (!test.check(test.since("conditional-stop ") === 1, "conditional stop retried without a close")) return
        picker.opened = false
        break
      case 71:
        if ((picker.phase !== "idle" || test.since("conditional-stop ") < 2 || picker.previewCommandError) && test.settling()) return
        test.regression(picker.phase === "idle" && test.since("conditional-stop ") === 2
                        && !test.since("stop ") && picker.previewCommandError === "",
                        "the next close did not retry the failed stop with the original proof")
        test.fixture("idle")
        break
      case 72:
        if (picker.phase !== "idle") return
        test.fixture("slow-start")
        break
      case 73:
        test.mark("start ", "started ", "conditional-stop ")
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 74:
        if (!test.since("start ")) return
        picker.opened = false
        picker.opened = true
        picker.triggerAction("preview")
        test.fixture("release")
        break
      case 75:
        if ((test.since("started ") < 2 || picker.phase !== "preview") && test.settling()) return
        test.regression(test.since("start ") === 2 && test.since("conditional-stop ") === 1 && picker.phase === "preview"
                        && test.events.lastIndexOf("conditional-stop ") < test.events.lastIndexOf("start "),
                        "a fresh Preview before the old reply did not start after old-epoch cleanup")
        picker.opened = false
        break
      case 76:
        if (picker.phase !== "idle") return
        test.mark("begin custom/slow", "started custom/slow", "save custom/slow")
        picker.opened = true
        picker.selectFlavor("custom/slow")
        break
      case 77:
        if (!test.since("begin custom/slow")) return
        picker.opened = false
        picker.opened = true
        picker.selectFlavor("custom/slow")
        test.fixture("release")
        break
      case 78:
        if (!test.since("save custom/slow") || ((picker.phase !== "preview" || !test.since("started custom/slow")) && test.settling())) return
        test.regression(test.since("begin custom/slow") === 1 && test.since("started custom/slow") === 1 && picker.phase === "preview",
                        "the same selection after reopen did not preview from the old save without rewriting")
        picker.opened = false
        break
      case 79:
        if (picker.phase !== "idle") return
        test.mark("started custom/fork")
        picker.opened = true
        picker.selectFlavor("custom/fork")
        break
      case 80:
        if (!picker.themeSaveError.includes("hotkey rejected") || ((picker.phase !== "preview" || !test.since("started custom/fork")) && test.settling())) return
        test.regression(picker.phase === "preview" && test.since("started custom/fork") === 1,
                        "a hotkey warning prevented live preview after the theme saved and reloaded")
        break
      case 81:
        if (!test.check(!test.regressions, test.regressions + " preview regressions")) return
        var fork = test.panelCard("custom/fork"), horizon = test.panelCard("horizon")
        if (!fork || !horizon || fork.thumbnail.status !== "ready" || horizon.thumbnail.status !== "ready") return
        if (!test.check(fork.text === horizon.text && fork.thumbnail.path !== horizon.thumbnail.path
                        && !!test.find(fork, item => item.visible && item.text?.includes("Custom")),
                        "the same-name custom theme lacks a separate still or marker")) return
        test.fixture("shot", "panel-same-name-custom")
        break
      case 82:
        picker.opened = false
        test.fixture("hold-catalog")
        break
      case 83:
        test.mark("catalog sampled", "begin ")
        picker.opened = true
        break
      case 84:
        if (!test.since("catalog sampled")) return
        test.panelKeys().moveRequested(0, -1)
        test.panelKeys().moveRequested(0, -1)
        test.fixture("release-catalog")
        break
      case 85:
        if (!test.panelCard("horizon")) return
        test.panelKeys().activateRequested()
        break
      case 86:
        if (!test.check(picker.themeGallery.visible && !test.since("begin "),
                        "catalog arrival changed keyboard activation from More into a save")) return
        // More is still selected; move up past None, the last short-list card, to Horizon.
        test.panelKeys().moveRequested(0, -1)
        if (!test.check(test.panelCard("none").keyboardSelected, "None is not keyboard reachable")) return
        test.panelKeys().moveRequested(0, -1)
        if (!test.check(test.panelCard("horizon").keyboardSelected, "Horizon did not receive focus")) return
        test.fixture("external-config", "horizon")
        break
      case 87:
        test.fixture("daemon-style", "prism")
        break
      case 88:
        if (picker.configuredTheme !== "horizon") return
        if (!test.check(test.card("horizon").isCurrent && test.panelCard("horizon").keyboardSelected,
                        "style refresh used the daemon as config truth or reordered keyboard focus")) return
        test.fixture("external-config", "prism")
        break
      case 89:
        picker.opened = false
        picker.opened = true
        break
      case 90:
        if (picker.configuredTheme !== "prism") return
        if (!test.check(test.card("prism").isCurrent && test.panelCard("prism").isCurrent,
                        "reopening the panel with gallery open kept a stale Current badge")) return
        test.fixture("external-config", "custom/fork")
        break
      case 91:
        picker.themeGallery.close()
        picker.openGallery()
        break
      case 92:
        if (picker.configuredTheme !== "custom/fork") return
        if (!test.check(test.card("custom/fork").isCurrent && test.panelCard("custom/fork").isCurrent,
                        "reopening the gallery with panel open kept a stale Current badge")) return
        test.fixture("legacy")
        break
      case 93: picker.refreshThemeCatalog(); break
      case 94:
        if (picker.catalogLoading) return
        if (!test.check(picker.configuredTheme === "prism" && picker.shortThemes[0].id === "prism",
                        "a catalog with no configured style kept a stale local override")) return
        test.fixture("restore-catalog")
        break
      case 95: picker.refreshThemeCatalog(); break
      case 96:
        if (picker.configuredTheme !== "custom/fork") return
        test.fixture("old")
        break
      case 97: picker.refreshThemeCatalog(); break
      case 98:
        if (!picker.catalogError.includes("catalog unavailable")) return
        if (!test.check(picker.configuredTheme === "prism", "failed catalog did not restore daemon fallback")) return
        test.fixture("restore-catalog")
        break
      case 99:
        picker.opened = false
        test.fixture("prism-failed")
        break
      case 100: picker.refreshThemeCatalog(); break
      case 101:
        if (picker.thumbnailFor("prism").status !== "unavailable_renderer") return
        test.fixture("slow-prism")
        break
      case 102:
        test.mark("thumbnail prism a retry", "catalog sampled")
        picker.queueBuiltInThumbnails(true)
        break
      case 103:
        if (!test.since("thumbnail prism a retry")) return
        test.fixture("hold-catalog")
        break
      case 104: picker.refreshThemeCatalog(); break
      case 105:
        if (!test.since("catalog sampled")) return
        test.fixture("release")
        break
      case 106:
        if (picker.thumbnailFor("prism").status !== "ready") return
        test.fixture("release-catalog")
        break
      case 107:
        if (picker.catalogLoading) return
        if (!test.check(picker.thumbnailFor("prism").status === "ready", "an older catalog failure overwrote a completed retry")) return
        test.fixture("external-pending")
        break
      case 108:
        test.mark("catalog", "thumbnail ")
        picker.refreshThemeCatalog()
        break
      case 109:
        if (picker.thumbnailFor("custom/external").status !== "pending") return
        test.fixture("external-ready", "evict-horizon")
        break
      case 110:
        if (picker.thumbnailFor("custom/external").status !== "ready" || test.since("catalog") < 2
            || picker.thumbnailFor("horizon").status === "pending") return
        test.regression(!test.since("thumbnail ") && picker.thumbnailFor("horizon").status === "unchecked",
                        "passive follow-up issued a thumbnail command after an external custom draw evicted a built-in")
        test.fixture("external-pending")
        break
      case 111:
        test.mark("catalog", "thumbnail custom/external")
        picker.refreshThemeCatalog()
        break
      case 112:
        if (test.since("catalog") < 10 && test.ticks - test.entered < 260) return
        test.regression(test.since("catalog") >= 10 && test.ticks - test.entered >= 150
                        && !test.since("thumbnail custom/external")
                        && picker.thumbnailFor("custom/external").status === "pending",
                        "passive custom rechecks did not continue at about two seconds per read")
        test.fixture("external-ready")
        break
      case 113:
        picker.refreshThemeCatalog()
        Commons.Color.light = true
        picker.themeGallery.width = 620
        break
      case 114:
        if (picker.catalogLoading) return
        test.fixture("shot", "gallery-light")
        break
      case 115:
        Commons.Style.textScale = 2
        picker.themeGallery.width = picker.themeGallery.minimumWidth
        test.fixture("fail-last")
        break
      case 116:
        test.card(test.latest).forceActiveFocus()
        test.pressKey(Qt.Key_Return)
        break
      case 117:
        if (!picker.themeSaveError.includes("failed preparation")) return
        var content = picker.themeGallery.contentItem
        var status = test.find(content, item => item.visible && item.Accessible.role === Accessible.StatusBar
                               && item.text?.includes("failed preparation"))
        var viewport = test.find(content, item => item.contentY !== undefined && item.clip)
        var last = test.card(test.latest)
        var top = status?.mapToItem(content, 0, 0).y
        if (!test.check(status && top >= 0 && top + status.height <= viewport.mapToItem(content, 0, 0).y
                        && viewport.contentY > viewport.height
                        && last.activeFocus && last.mapToItem(viewport, 0, 0).y < viewport.height
                        && picker.configuredTheme !== test.latest,
                        "the last row's failed save was not visible beside the scrolled viewer at minimum width")) return
        test.fixture("shot", "gallery-light-bottom-save-failure")
        break
      case 118:
        picker.themeGallery.height = picker.themeGallery.minimumHeight
        break
      case 119:
        var content = picker.themeGallery.contentItem
        var status = test.find(content, item => item.visible && item.text?.includes("failed preparation"))
        var viewport = test.find(content, item => item.contentY !== undefined && item.clip)
        test.regression(status?.lineCount === 3 && picker.themeGallery.width === picker.themeGallery.minimumWidth
                        && picker.themeGallery.height === picker.themeGallery.minimumHeight
                        && viewport.height >= Commons.Style.font.body * 6
                        && status.mapToItem(content, 0, 0).y + status.height <= viewport.mapToItem(content, 0, 0).y,
                        "at double text and both minimum dimensions, the three-line error left no usable catalog")
        test.fixture("shot", "gallery-light-minimum-large-failure")
        break
      case 120:
        test.mark("begin ", "thumbnail ")
        test.fixture("fail-last")
        break
      case 121:
        var content = picker.themeGallery.contentItem
        var viewport = test.find(content, item => item.contentY !== undefined && item.clip)
        var last = test.card(test.latest)
        var idText = test.find(last, item => item.visible && item.text === test.latest)
        var refresh = test.find(content, item => item.text === "Refresh themes")
        refresh.forceActiveFocus()
        last.forceActiveFocus()
        test.pressKey(Qt.Key_PageDown)
        test.regression(test.readWithPages(viewport, idText),
                        "Page Down did not let the reader reach the last card's complete ID")
        var position = viewport.contentY
        test.pressKey(Qt.Key_PageUp)
        test.regression(viewport.activeFocus && viewport.contentY < position, "Page Up did not scroll in the reading region")
        test.pressKey(Qt.Key_Home)
        test.regression(viewport.activeFocus && viewport.contentY === viewport.originY, "Home did not scroll the reading region to the top")
        var diagnostic = test.find(test.card("custom/invalid"), item => item.visible && item.text?.includes("Edit the source"))
        test.regression(test.readWithPages(viewport, diagnostic), "the complete long diagnostic was not reachable by keyboard")
        for (var key of [Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space]) test.pressKey(key)
        test.regression(!picker.selectionProgress, "an activation key started a save from the reading region")
        test.pressKey(Qt.Key_Tab)
        var top = last.mapToItem(viewport, 0, 0).y
        test.regression(last.activeFocus && top < viewport.height && top + last.height > 0,
                        "Tab did not restore and reveal the last card")
        break
      case 122:
        var content = picker.themeGallery.contentItem
        var viewport = test.find(content, item => item.contentY !== undefined && item.clip)
        var render = test.find(content, item => item.objectName === "renderCustomThumbnails")
        render.forceActiveFocus()
        test.pressKey(Qt.Key_Home)
        var notice = test.find(viewport.contentItem, item => item.visible && item.text?.includes("without a sandbox"))
        test.regression(test.readWithPages(viewport, notice, 0, 0.5), "the start of the custom shader notice was not reachable by keyboard")
        for (var key of [Qt.Key_Return, Qt.Key_Enter, Qt.Key_Space]) test.pressKey(key)
        test.fixture("shot", "gallery-light-minimum-large-reading-notice")
        break
      case 123:
        var content = picker.themeGallery.contentItem
        var viewport = test.find(content, item => item.contentY !== undefined && item.clip)
        var render = test.find(content, item => item.objectName === "renderCustomThumbnails")
        var notice = test.find(viewport.contentItem, item => item.visible && item.text?.includes("without a sandbox"))
        test.regression(test.readWithPages(viewport, notice, 0.5), "the end of the custom shader notice was not reachable by keyboard")
        test.regression(!test.since("begin ") && !test.since("thumbnail "), "an activation key in reading mode saved or rendered a theme")
        test.pressKey(Qt.Key_Tab, Qt.ShiftModifier)
        var top = render.mapToItem(viewport, 0, 0).y
        test.regression(render.activeFocus && top < viewport.height && top + render.height > 0,
                        "Shift Tab did not restore and reveal Render custom thumbnails")
        test.fixture("fail-last")
        break
      case 124:
        test.mark("begin " + test.latest)
        test.card(test.latest).forceActiveFocus()
        test.pressKey(Qt.Key_Return)
        break
      case 125:
        if (!test.since("begin " + test.latest) || !picker.themeSaveError.includes("failed preparation")) return
        Commons.Style.textScale = 1
        picker.themeGallery.width = 620
        picker.themeGallery.height = 660
        test.card("custom/fork").forceActiveFocus()
        test.pressKey(Qt.Key_Return)
        break
      case 126:
        if (!picker.isPickerPreview || !picker.themeSaveError.includes("hotkey rejected")) return
        var content = picker.themeGallery.contentItem
        var warning = test.find(content, item => item.visible && item.Accessible.name?.includes("hotkey rejected"))
        var live = test.find(content, item => item.visible && item.Accessible.name?.includes("Live preview"))
        test.regression(!picker.opened && warning && live && live !== warning
                        && live.Accessible.role === Accessible.StatusBar && !live.truncated,
                        "a gallery-only hotkey warning hid the live microphone announcement")
        test.fixture("shot", "gallery-hotkey-warning-live-preview")
        break
      case 127: picker.themeGallery.close(); break
      case 128:
        if (picker.phase !== "idle") return
        test.fixture("offline-save")
        picker.openGallery()
        break
      case 129:
        if (!test.card("horizon")) return
        test.mark("save horizon", "start ")
        test.card("horizon").forceActiveFocus()
        test.pressKey(Qt.Key_Return)
        break
      case 130:
        if (!test.since("save horizon") || picker.configuredTheme !== "horizon" || picker.selectionProgress) return
        var status = test.find(picker.themeGallery.contentItem, item => item.visible && item.Accessible.role === Accessible.StatusBar
                               && item.text?.includes("horizon"))
        if (!status) return
        test.regression(status.text.includes("Start Cantrip") && !status.text.includes("reload failed") && !test.since("start "),
                        "an offline save did not offer start guidance without reporting a failure or starting preview")
        picker.opened = true
        picker.themeGallery.close()
        test.fixture("independent")
        break
      case 131:
        if (!picker.isPickerPreview) return
        test.mark("begin custom/slow", "save custom/slow", "stop ", "conditional-stop ", "start ")
        picker.selectFlavor("custom/slow")
        break
      case 132:
        if (!test.since("begin custom/slow")) return
        picker.triggerAction("preview")
        picker.opened = false
        break
      case 133:
        if ((picker.phase !== "idle" || !test.since("stop ")) && test.settling()) return
        test.regression(picker.phase === "idle" && test.since("stop ") === 1
                        && !test.since("conditional-stop ") && !test.since("save custom/slow"),
                        "explicit Stop waited for a blocked save with an independent capture")
        test.fixture("release")
        break
      case 134:
        if (!test.since("save custom/slow") || picker.phase !== "idle" || !test.since("stop ")) return
        test.regression(!test.since("start "), "closing during a save restarted preview")
        test.mark("started ")
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 135:
        if (!test.since("started ") || !picker.isPickerPreview) return
        test.mark("begin custom/slow", "save custom/slow", "conditional-stop ", "stop ")
        picker.selectFlavor("custom/slow")
        break
      case 136:
        if (!test.since("begin custom/slow")) return
        picker.opened = false
        break
      case 137:
        if ((picker.phase !== "idle" || !test.since("conditional-stop ")) && test.settling()) return
        test.regression(picker.phase === "idle" && test.since("conditional-stop ") === 1
                        && !test.since("stop ") && !test.since("save custom/slow"),
                        "conditional Stop waited for a blocked save with an acquired capture")
        test.fixture("release")
        break
      case 138:
        if (!test.since("save custom/slow") || picker.phase !== "idle" || !test.since("conditional-stop ")) return
        test.fixture("independent")
        break
      case 139:
        if (!picker.isPickerPreview) return
        picker.opened = true
        test.fixture("slow-fail-stop")
        break
      case 140:
        test.mark("stop ", "conditional-stop ")
        picker.triggerAction("preview")
        break
      case 141:
        if (!test.since("stop ")) return
        picker.triggerAction("preview")
        picker.opened = false
        test.fixture("release")
        break
      case 142:
        if ((picker.phase !== "idle" || test.since("stop ") < 2 || picker.previewCommandError) && test.settling()) return
        test.regression(picker.phase === "idle" && test.since("stop ") === 2 && !test.since("conditional-stop ")
                        && !picker.previewCommandError,
                        "a second explicit Stop was lost when the in-flight Stop failed")
        break
      case 143:
        test.mark("started ")
        picker.opened = true
        picker.selectFlavor("horizon")
        break
      case 144:
        if (!test.since("started ") || !picker.isPickerPreview) return
        // The fixture keeps previewing after the save, as when CANTRIP_GLOW_STYLE overrides it.
        test.mark("save none", "conditional-stop ", "start ")
        picker.selectFlavor("none")
        break
      case 145:
        if ((!test.since("save none") || picker.phase !== "idle" || picker.savingTheme) && test.settling()) return
        test.regression(picker.phase === "idle" && test.since("conditional-stop ") === 1 && !test.since("start ")
                        && test.panelCard("none").isCurrent && test.panelCard("none").diagnostic === "",
                        "choosing None left the microphone on or started a preview")
        picker.selectFlavor("horizon")
        break
      case 146:
        if (!picker.isPickerPreview || picker.savingTheme) return
        picker.opened = false
        break
      case 147:
        if (picker.phase !== "idle") return
        test.fixture("external-pending")
        break
      case 148:
        picker.openGallery()
        break
      case 149:
        if (picker.catalogLoading || picker.thumbnailFor("custom/external").status !== "pending"
            || picker.thumbnailFor("horizon").status !== "ready") return
        test.mark("catalog sampled", "thumbnail ", "thumbnail horizon ")
        test.fixture("hold-catalog")
        break
      case 150:
        if (!test.since("catalog sampled")) return
        test.fixture("external-ready", "evict-horizon")
        break
      case 151:
        var refresh = test.find(picker.themeGallery.contentItem, item => item.text === "Refresh themes")
        refresh.forceActiveFocus()
        test.pressKey(Qt.Key_Return)
        test.fixture("release-catalog")
        break
      case 152:
        var horizon = picker.thumbnailFor("horizon").status
        if (picker.catalogLoading || picker.thumbnailFor("custom/external").status !== "ready"
            || horizon === "pending" || horizon === "ready" && !test.since("thumbnail horizon ")) return
        test.regression(horizon === "ready" && test.since("thumbnail ") === 1
                        && test.since("thumbnail horizon ") === 1,
                        "an ordinary refresh during a passive read did not redraw the evicted built-in exactly once")
        test.card(test.latest).forceActiveFocus()
        test.pressKey(Qt.Key_Home)
        test.fixture("empty")
        break
      case 153:
        picker.refreshThemeCatalog()
        break
      case 154:
        if (picker.catalogLoading || test.card(test.latest)) return
        var content = picker.themeGallery.contentItem
        var viewport = test.find(content, item => item.contentY !== undefined && item.clip)
        var wasReading = viewport.activeFocus
        test.pressKey(Qt.Key_Tab)
        var refresh = test.find(content, item => item.text === "Refresh themes")
        test.regression(wasReading && refresh.activeFocus, "an absent reading origin did not fall back to Refresh themes")
        test.pressKey(Qt.Key_Home)
        wasReading = viewport.activeFocus
        test.pressKey(Qt.Key_Escape)
        test.regression(wasReading && !picker.themeGallery.visible, "Escape did not close the gallery from the reading region")
        break
      case 155:
        if (!test.check(!test.regressions, test.regressions + " picker regressions")) return
        console.info("picker proof: separate window, keyboard, catalog refresh and thumbnails, preview ownership and recovery passed")
        Qt.exit(0)
        return
      }
      test.step++
      test.entered = test.ticks
    }
  }
}
