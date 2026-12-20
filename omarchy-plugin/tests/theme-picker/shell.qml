import QtQuick
import Quickshell
import Quickshell.Io
import "Cantrip" as Cantrip

ShellRoot {
  id: test
  readonly property string home: Quickshell.env("HOME")
  readonly property string latest: "custom/z-" + "x".repeat(30)
  property string events: ""
  property string config: ""
  property int step: 0
  property int ticks: 0
  property int stopSettledAt: 0

  function assertThat(ok, what) {
    if (!ok) {
      console.error("picker proof: " + what)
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

  function showsDiagnostic(message) {
    var firstLine = message.split("\n")[0]
    return !!find(picker, item => item.visible && item.width > 0 && item.height > 0
                  && typeof item.text === "string" && item.text.startsWith(firstLine))
  }

  function countEvent(event) {
    return events.split(event + "\n").length - 1
  }

  function fixture(action) {
    helper.command = ["/stage/usr/bin/cantrip-picker-fixture", "fixture", action]
    helper.running = true
  }

  FloatingWindow {
    visible: true
    implicitWidth: 368
    implicitHeight: 620
    Cantrip.Panel { id: picker }
  }

  Process { id: helper }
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
    interval: 50
    repeat: true
    running: true
    onTriggered: {
      eventFile.reload()
      if (!test.assertThat(++test.ticks < 200, "timed out at step " + test.step + "\n" + test.events)) return
      switch (test.step) {
      case 0:
        if (!picker.pathsReady) return
        picker.opened = true
        break
      case 1:
        if (picker.customThemes.length !== 102 || !test.events.includes("paths\n") || !test.events.includes("status\n")) return
        var list = test.find(picker, item => item.count === 102 && typeof item.positionViewAtIndex === "function")
        if (!test.assertThat(list && list.height > 0 && list.height < list.contentHeight, "custom themes must scroll in a bounded viewport")) return
        picker.selectFlavor("custom/slow")
        break
      case 2:
        if (!test.events.includes("begin custom/slow")) return
        var keys = test.find(picker, item => typeof item.activateRequested === "function")
        if (!test.assertThat(keys, "picker key catcher is missing")) return
        keys.moveRequested(-1, 0)
        keys.moveRequested(-1, 0)
        keys.activateRequested()
        if (!test.assertThat(picker.glowStyle === "horizon", "an unconfirmed choice was highlighted")) return
        test.fixture("release")
        break
      case 3:
        if (!test.events.includes("start " + test.latest) || picker.glowStyle !== test.latest || !test.config.includes(test.latest)) return
        var selected = test.find(picker, item => item.isCurrent === true && item.modelData && item.modelData.id === test.latest)
        if (!test.assertThat(!!selected, "latest choice is not highlighted in the rendered QML delegate")) return
        var firstSave = test.events.indexOf("save custom/slow")
        if (!test.assertThat(firstSave >= 0 && firstSave < test.events.indexOf("begin " + test.latest)
                             && !test.events.includes("start custom/slow"), "saves were not serialized before preview")) return
        picker.selectFlavor("custom/invalid")
        break
      case 4:
        if (!picker.themeSaveError.includes("failed preparation")) return
        if (!test.assertThat(picker.glowStyle === test.latest && test.config.includes(test.latest)
                             && picker.lastError === "fixture dictation failure", "failed preparation changed config, highlight or dictation error")) return
        test.fixture("fail-stop-long")
        break
      case 5:
        if (helper.running || picker.phase !== "preview") return
        picker.triggerAction("preview")
        break
      case 6:
        if (!picker.previewCommandError.includes("preview diagnostic, line 4")) return
        if (!test.assertThat(test.showsDiagnostic(picker.themeSaveError) && test.showsDiagnostic(picker.previewCommandError),
                             "short save and long preview errors must both be visible")) return
        picker.selectFlavor("prism")
        break
      case 7:
        if (!picker.themeSaveError.includes("did not reload") || !test.config.includes("prism")) return
        if (!test.assertThat(picker.glowStyle === test.latest, "reload failure replaced the confirmed ID")) return
        test.fixture("fail-stop")
        break
      case 8:
        if (helper.running) return
        picker.triggerAction("preview")
        break
      case 9:
        if (!picker.previewCommandError.includes("fixture preview stop failed")) return
        if (!test.assertThat(test.showsDiagnostic(picker.themeSaveError) && test.showsDiagnostic(picker.previewCommandError),
                             "long save and short preview errors must both be visible")) return
        console.info("picker proof: save and preview summaries were visible in both cases")
        picker.triggerAction("preview")
        break
      case 10:
        if (!test.events.includes("stopped prism") || picker.phase !== "idle" || picker.previewCommandError !== "") return
        if (!test.assertThat(picker.themeSaveError.includes("did not reload"), "preview retry cleared an unresolved save error")) return
        console.info("picker proof: successful preview retry cleared only the preview error")
        picker.opened = false
        break
      case 11:
        picker.opened = true
        picker.selectFlavor("custom/slow")
        break
      case 12:
        if (test.events.split("begin custom/slow").length !== 3) return
        picker.opened = false
        test.fixture("release")
        break
      case 13:
        if (picker.glowStyle !== "custom/slow") return
        if (!test.assertThat(!test.events.includes("start custom/slow"), "a completed save started preview after close")) return
        test.fixture("slow-start")
        break
      case 14:
        if (helper.running) return
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 15:
        if (!test.events.includes("start custom/slow")) return
        picker.opened = false
        test.fixture("release")
        break
      case 16:
        if (test.countEvent("stopped custom/slow") !== 1 || picker.phase !== "idle") return
        console.info("picker proof: close while preview start is in flight stopped capture")
        test.fixture("late-state")
        break
      case 17:
        if (helper.running) return
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 18:
        if (test.countEvent("started custom/slow") !== 2
            || !test.find(picker, item => item.text === "STOP PREVIEW")) return
        if (!test.assertThat(picker.phase === "idle", "state file published preview before the close")) return
        picker.opened = false
        break
      case 19:
        if (test.countEvent("stopped custom/slow") !== 2) return
        console.info("picker proof: close after successful start with unpublished preview state stopped capture")
        test.fixture("slow-stop")
        break
      case 20:
        if (helper.running) return
        picker.opened = true
        picker.triggerAction("preview")
        break
      case 21:
        if (picker.phase !== "preview" || test.countEvent("started custom/slow") !== 3) return
        picker.triggerAction("preview")
        break
      case 22:
        if (test.countEvent("stop custom/slow") !== 3) return
        if (!test.assertThat(!!test.find(picker, item => item.text === "STOP PREVIEW"), "fixture stop finished before the second click")) return
        picker.triggerAction("preview")
        test.fixture("release")
        break
      case 23:
        if (test.countEvent("stopped custom/slow") < 3) return
        if (test.stopSettledAt === 0) test.stopSettledAt = test.ticks
        // Leave the picker open so closing it cannot hide a queued replay.
        if (test.ticks - test.stopSettledAt < 10) return
        if (!test.assertThat(picker.phase === "idle" && test.countEvent("stop custom/slow") === 3
                            && test.countEvent("started custom/slow") === 3 && !test.events.includes("toggle "),
                            "duplicate STOP was replayed or restarted capture")) return
        console.info("picker proof: repeated STOP PREVIEW while stop was in flight did not replay")
        picker.opened = false
        test.fixture("remove")
        break
      case 24:
        if (helper.running) return
        picker.opened = true
        break
      case 25:
        if (picker.customThemes.length !== 101) return
        if (!test.assertThat(picker.customThemes.every(row => row.id !== test.latest), "removed theme remains in catalog")) return
        test.fixture("dev")
        break
      case 26:
        if (picker.previewOwner !== "dev") return
        picker.opened = false
        test.fixture("old")
        break
      case 27:
        if (helper.running) return
        picker.opened = true
        break
      case 28:
        if (!picker.catalogError.includes("catalog unavailable")) return
        if (!test.assertThat(picker.customThemes.length === 0 && picker.builtinThemes.length === 17
                            && picker.missingTheme && picker.previewOwner === "dev",
                            "legacy fallback damaged missing-selection display or development preview")) return
        if (!test.assertThat(test.countEvent("stop custom/slow") === 3,
                            "picker close interfered with development preview")) return
        if (!test.assertThat(test.showsDiagnostic(picker.catalogError), "catalog failure was not visible")) return
        picker.opened = false
        test.fixture("restore-catalog")
        break
      case 29:
        if (helper.running) return
        picker.opened = true
        break
      case 30:
        if (picker.customThemes.length !== 101) return
        if (!test.assertThat(picker.catalogError === ""
                            && !test.showsDiagnostic("Custom catalog unavailable")
                            && !test.showsDiagnostic("unknown command: theme"),
                            "catalog error remained after a successful request with empty stderr")) return
        console.info("picker proof: large/duplicate-name catalog, keyboard reach, ordered saves/preview, failures, removal, coalesced stops, legacy fallback and catalog recovery passed")
        Qt.exit(0)
        return
      }
      test.step++
    }
  }
}
