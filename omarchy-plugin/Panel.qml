import QtQuick
import Quickshell
import Quickshell.Io
import qs.Commons
import qs.Commons as Commons
import qs.Ui

Panel {
  id: root
  moduleName: "idlehands.cantrip"
  ipcTarget: "idlehands.cantrip"

  property string statePath: ""
  property string pathsError: ""
  property bool pathsReady: false
  property string pendingStatePath: ""
  property string pendingPathsError: ""
  property bool pathsResolveExited: false
  property int pathsResolveCode: -1
  property bool pathsStdoutDone: false
  property bool pathsResolveSettled: false
  readonly property string cliBin: {
    const state = Quickshell.env("XDG_STATE_HOME") || ""
    const home = Quickshell.env("HOME") || ""
    return (state.startsWith("/") ? state : home + "/.local/state") + "/cantrip/cli"
  }

  property string phase: "stopped"
  property string hotkey: "CTRL + SPACE"
  property string model: "istupakov/parakeet-tdt-0.6b-v3-onnx"
  property string asrMode: "auto"
  property string asrPrefer: "remote"
  property string lastAsrKind: ""
  property bool lastAsrFallback: false
  property string glowTarget: "window"
  property string glowStyle: "horizon"
  property string previewOwner: ""
  property string themeError: ""
  property string themeSaveError: ""
  property string previewCommandError: ""
  property string catalogError: ""
  readonly property var fallbackThemes: [
    "horizon", "orbit", "prism", "opal", "notch", "scope", "lissajous", "orb",
    "spectra", "sparks", "northern", "tide", "halftone", "tesla", "tally", "viewfinder", "console"
  ].map(id => ({ id: id, name: id }))
  property var builtinThemes: fallbackThemes
  property var customThemes: []
  property int pickerOpening: 0
  property int catalogOpening: 0
  property int previewRevision: 0
  property var savingTheme: null
  property var queuedTheme: null
  property string queuedPreview: ""
  property bool closePreviewQueued: false
  property var unobservedPreview: null
  property bool soundsEnabled: true
  property bool postProcessEnabled: false
  property string postProcessModel: ""
  property string lastText: ""
  property string lastError: ""
  property string cliError: ""
  property string copyError: ""
  property string asrSwitchErr: ""
  property bool asrSwitchExited: false
  property int asrSwitchCode: 0
  property int lastLatencyMs: 0
  property int lastAsrLatencyMs: 0
  property int lastLlmLatencyMs: 0
  property bool lastLocalOk: false
  property int lastLocalMs: 0
  property bool lastRemoteOk: false
  property int lastRemoteMs: 0
  property bool healthProbeQueued: false
  property string asrHealthSummary: "checking..."
  property bool asrHealthChecked: false
  property bool asrSwitchPending: false
  property bool copyPending: false
  property bool copiedFeedback: false
  property int actionIndex: 0
  readonly property var actionRows: [
    { id: "toggle", label: root.phase === "listening" ? "STOP" : "RECORD", primary: true },
    { id: "preview", label: root.isPickerPreview ? "STOP PREVIEW" : "PREVIEW", primary: root.isPickerPreview },
    { id: "config", label: "CONFIG", primary: false }
  ]
  property bool cursorActive: false

  readonly property bool asrModeHealthy: {
    if (asrMode === "local") return lastLocalOk
    if (asrMode === "remote") return lastRemoteOk
    return lastLocalOk || lastRemoteOk
  }

  readonly property color foreground: bar ? bar.foreground : Commons.Color.foreground
  readonly property color accent: Commons.Color.accent
  readonly property color urgent: bar ? bar.urgent : Commons.Color.urgent
  readonly property color dim: Qt.darker(foreground, 1.55)
  readonly property color subtleBorder: Qt.rgba(foreground.r, foreground.g, foreground.b, 0.14)
  readonly property color subtleFill: Qt.rgba(foreground.r, foreground.g, foreground.b, 0.05)
  readonly property color hoverFill: bar ? Style.hoverFillFor(bar.foreground, Commons.Color.accent) : subtleFill
  readonly property string fontFamily: bar ? bar.fontFamily : Style.font.family

  readonly property bool isPreview: phase === "preview"
  readonly property bool isPickerPreview: unobservedPreview !== null || (isPreview && previewOwner !== "dev")
  readonly property bool missingTheme: glowStyle.startsWith("custom/") && !customThemes.some(row => row.id === glowStyle)
  readonly property bool isActive: phase === "listening" || phase === "transcribing" || phase === "pasting" || phase === "preview"
  readonly property bool isStopped: phase === "stopped"
  readonly property color barIconColor: isActive ? accent : foreground

  readonly property string shortModel: {
    var parts = String(model || "").split("/")
    return parts.length > 0 ? parts[parts.length - 1] : model
  }


  readonly property string statusLabel: {
    if (phase === "preview") return "PREVIEW"
    if (phase === "listening") return "LISTENING"
    if (phase === "transcribing") return "TRANSCRIBING"
    if (phase === "pasting") return "PASTING"
    if (phase === "idle") return "READY"
    return "STOPPED"
  }

  readonly property color statusColor: {
    if (isActive) return accent
    if (lastError !== "") return urgent
    if (phase === "idle") return foreground
    return dim
  }

  readonly property string latencyLabel: {
    if (lastLatencyMs <= 0) return "—"
    if (lastLlmLatencyMs > 0) {
      return lastLatencyMs + " ms (" + lastAsrLatencyMs + " + " + lastLlmLatencyMs + ")"
    }
    return lastLatencyMs + " ms"
  }

  function parseState(raw) {
    var text = String(raw || "").trim()
    if (text === "") return
    try {
      var data = JSON.parse(text)
      if (typeof data.phase === "string") root.phase = data.phase
      if (typeof data.hotkey === "string") root.hotkey = data.hotkey
      if (typeof data.model === "string") root.model = data.model
      if (typeof data.asr_mode === "string") root.asrMode = data.asr_mode
      if (typeof data.asr_prefer === "string") root.asrPrefer = data.asr_prefer
      if (typeof data.last_asr_kind === "string") root.lastAsrKind = data.last_asr_kind
      if (typeof data.last_asr_fallback === "boolean") root.lastAsrFallback = data.last_asr_fallback
      if (typeof data.glow_target === "string") root.glowTarget = data.glow_target
      if (typeof data.glow_style === "string") root.glowStyle = data.glow_style
      root.previewOwner = typeof data.preview_owner === "string" ? data.preview_owner : ""
      var pending = root.unobservedPreview
      if (pending && (Number.isSafeInteger(pending.session)
          ? data.pid === pending.pid && data.session >= pending.session
          : data.phase === "preview" && root.previewOwner !== "dev")) {
        root.unobservedPreview = null
      }
      root.themeError = typeof data.theme_error === "string" ? data.theme_error : ""
      if (typeof data.sounds === "boolean") root.soundsEnabled = data.sounds
      if (typeof data.postprocess_enabled === "boolean") root.postProcessEnabled = data.postprocess_enabled
      if (typeof data.postprocess_model === "string") root.postProcessModel = data.postprocess_model
      if (typeof data.last_text === "string") root.lastText = data.last_text.slice(0, 240)
      if (typeof data.last_error === "string") root.lastError = data.last_error
      if (typeof data.last_latency_ms === "number") root.lastLatencyMs = Math.max(0, Math.round(data.last_latency_ms))
      if (typeof data.last_asr_latency_ms === "number") root.lastAsrLatencyMs = Math.max(0, Math.round(data.last_asr_latency_ms))
      if (typeof data.last_llm_latency_ms === "number") root.lastLlmLatencyMs = Math.max(0, Math.round(data.last_llm_latency_ms))
    } catch (e) {
      // Ignore transient partial writes
    }
  }

  function startPathsResolve() {
    if (pathsResolver.running) return
    root.pendingStatePath = ""
    root.pendingPathsError = ""
    root.pathsResolveExited = false
    root.pathsResolveCode = -1
    root.pathsStdoutDone = false
    root.pathsResolveSettled = false
    pathsResolver.running = true
  }

  function finalizePathsResolve() {
    if (root.pathsResolveSettled || !root.pathsResolveExited) return
    if (root.pathsResolveCode === 0 && !root.pathsStdoutDone) return
    root.pathsResolveSettled = true
    if (root.pathsResolveCode === 0 && root.pendingStatePath !== "") {
      root.statePath = root.pendingStatePath
      root.pathsError = ""
      root.pathsReady = true
      stateFile.reload()
      if (root.opened) {
        root.probeAsrHealth()
        root.loadThemeCatalog()
      }
    } else {
      root.statePath = ""
      root.pathsReady = false
      root.pathsError = root.pendingPathsError !== "" ? root.pendingPathsError : "unsafe cantrip runtime directory"
    }
  }

  function runCli(args) {
    if (!root.pathsReady || actionProc.running) return
    actionProc.command = [root.cliBin].concat(args)
    actionProc.running = true
  }

  function openConfigInTerminal() {
    if (!root.pathsReady) return
    root.close()
    if (root.bar) {
      root.bar.run("xdg-terminal-exec '" + root.cliBin.replace(/'/g, "'\\''") + "' config")
    }
  }

  function copyLastText() {
    if (!root.pathsReady || root.copyPending || copyProc.running) return
    root.copyError = ""
    root.copiedFeedback = false
    root.copyPending = true
    copyProc.running = true
  }

  function loadThemeCatalog() {
    if (!root.opened || !root.pathsReady || catalogProc.busy || root.catalogOpening === root.pickerOpening) return
    root.catalogOpening = root.pickerOpening
    catalogProc.run(["theme", "list", "--json"])
  }

  function applyThemeCatalog(code, output, error) {
    if (!root.opened) return
    if (root.catalogOpening !== root.pickerOpening) {
      root.loadThemeCatalog()
      return
    }
    try {
      if (code !== 0) throw new Error("theme list failed")
      var catalog = JSON.parse(output)
      var builtins = catalog.builtin_styles.filter(row => row && typeof row.id === "string" && /^[a-z0-9][a-z0-9-]{0,31}$/.test(row.id) && typeof row.name === "string")
      var custom = catalog.custom_styles.filter(row => row && typeof row.id === "string" && /^custom\/[a-z0-9][a-z0-9-]{0,31}$/.test(row.id) && typeof row.name === "string")
      if (builtins.length === 0) throw new Error("missing built-in themes")
      root.builtinThemes = builtins
      root.customThemes = custom
      root.catalogError = error === "" ? "" : error + " · Run cantrip theme list for details."
    } catch (e) {
      root.builtinThemes = root.fallbackThemes
      root.customThemes = []
      root.catalogError = "Custom catalog unavailable. Run cantrip theme list or update Cantrip."
    }
    root.actionIndex = Math.min(root.actionIndex, root.actionRows.length + root.builtinThemes.length + root.customThemes.length - 1)
  }

  function selectFlavor(id) {
    if (!root.pathsReady || !root.opened) return
    root.previewRevision++
    root.queuedTheme = { id: id, previewRevision: root.previewRevision }
    if (root.queuedPreview === "start") root.queuedPreview = ""
    root.themeSaveError = ""
    root.previewCommandError = ""
    root.saveNextTheme()
  }

  function saveNextTheme() {
    if (root.savingTheme || !root.queuedTheme) return
    root.savingTheme = root.queuedTheme
    root.queuedTheme = null
    // Never cancel an in-flight writer: it may commit despite being superseded.
    flavorProc.run(["config", "set", "glow_style", root.savingTheme.id])
  }

  function finishThemeSave(code, error) {
    var saved = root.savingTheme
    root.savingTheme = null
    stateFile.reload()
    if (root.queuedTheme) {
      root.saveNextTheme()
      return
    }
    if (code !== 0) {
      // The CLI reports post-save failures separately from preparation errors.
      if (error.startsWith("cantrip: saved glow_style ")) {
        root.themeSaveError = "Saved " + saved.id + ", but reload or binding failed.\n" + error
      } else {
        root.themeSaveError = error || ("Could not save " + saved.id + ". Run cantrip theme list for details.")
      }
    } else if (root.opened && saved.previewRevision === root.previewRevision) {
      root.queuedPreview = "start"
      root.runNextPreview()
    }
  }

  function runNextPreview() {
    if (previewProc.busy || !root.pathsReady) return
    var action = root.closePreviewQueued ? "stop" : root.opened ? root.queuedPreview : ""
    if (action === "") return
    previewProc.revision = root.closePreviewQueued ? -1 : root.previewRevision
    if (root.closePreviewQueued) root.closePreviewQueued = false
    else root.queuedPreview = ""
    previewProc.action = action
    previewProc.run(["preview", action])
  }

  function chooseFromKeyboard(index) {
    var offset = index - root.actionRows.length
    if (offset < 0) root.triggerAction(root.actionRows[index].id)
    else if (offset < root.builtinThemes.length) root.selectFlavor(root.builtinThemes[offset].id)
    else {
      var row = root.customThemes[offset - root.builtinThemes.length]
      if (row) root.selectFlavor(row.id)
    }
  }

  function toggleGlowTarget() {
    if (!root.pathsReady) return
    var next = root.glowTarget === "window" ? "monitor" : "window"
    root.runCli(["config", "set", "glow_target", next])
  }

  function toggleSounds() {
    if (!root.pathsReady) return
    root.runCli(["config", "set", "sounds", root.soundsEnabled ? "false" : "true"])
  }

  function cycleAsrMode() {
    if (!root.pathsReady || root.asrSwitchPending || asrSwitchProc.running) return
    var order = ["auto", "local", "remote"]
    var idx = order.indexOf(root.asrMode)
    var next = order[(idx + 1) % order.length]
    root.asrSwitchPending = true
    root.asrSwitchErr = ""
    root.asrSwitchExited = false
    root.asrSwitchCode = 0
    root.cliError = ""
    asrSwitchProc.command = [root.cliBin, "config", "set", "asr.mode", next]
    asrSwitchProc.running = true
  }

  function togglePostProcess() {
    if (!root.pathsReady) return
    root.runCli(["config", "set", "postprocess.enabled", root.postProcessEnabled ? "false" : "true"])
  }

  function probeAsrHealth() {
    if (!root.pathsReady) return
    if (healthProc.running) {
      root.healthProbeQueued = true
      return
    }
    root.healthProbeQueued = false
    root.asrHealthSummary = "checking..."
    healthProc.command = [root.cliBin, "status", "--json"]
    healthProc.running = true
  }

  component DiagnosticText: Text {
    visible: text !== ""
    width: parent.width
    wrapMode: Text.Wrap
    maximumLineCount: 2
    elide: Text.ElideRight
    textFormat: Text.PlainText
    font.family: root.fontFamily
    font.pixelSize: Style.font.caption
    color: root.urgent
  }

  function parseHealth(raw) {
    try {
      var data = JSON.parse(String(raw || ""))
      if (data && data.health) {
        root.asrHealthChecked = true
        var loc = data.health.local
        var rem = data.health.remote
        root.lastLocalOk = !!(loc && loc.ok === true)
        root.lastLocalMs = root.lastLocalOk ? Math.round(loc.latency_ms || 0) : 0
        root.lastRemoteOk = !!(rem && rem.ok === true)
        root.lastRemoteMs = root.lastRemoteOk ? Math.round(rem.latency_ms || 0) : 0
        var parts = []
        if (root.lastLocalOk) parts.push("local " + root.lastLocalMs + "ms")
        if (root.lastRemoteOk) parts.push("remote " + root.lastRemoteMs + "ms")
        root.asrHealthSummary = parts.length > 0 ? parts.join(" · ") : "offline"
        return
      }
    } catch (e) {
    }
    root.asrHealthChecked = true
    root.lastLocalOk = false
    root.lastRemoteOk = false
    root.asrHealthSummary = "unavailable"
  }

  function triggerAction(id) {
    if (!root.pathsReady) return
    if (id === "toggle") {
      root.close()
      root.runCli(["toggle"])
    } else if (id === "preview") {
      // Act on the displayed state, not the daemon's state when the command runs.
      var action = root.isPickerPreview ? "stop" : "start"
      root.previewRevision++
      if (previewProc.busy && previewProc.action === action) {
        previewProc.revision = root.previewRevision
        root.queuedPreview = ""
      } else {
        root.queuedPreview = action
      }
      root.runNextPreview()
    } else if (id === "config") {
      root.openConfigInTerminal()
    }
  }

  Process {
    id: pathsResolver
    running: true
    command: [root.cliBin, "paths", "--json"]
    stdout: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        try {
          var data = JSON.parse(String(text || "{}"))
          if (typeof data.state_file === "string" && data.state_file !== "") {
            root.pendingStatePath = data.state_file
          } else {
            root.pendingStatePath = ""
            if (root.pendingPathsError === "") root.pendingPathsError = "invalid cantrip paths output"
          }
        } catch (e) {
          root.pendingStatePath = ""
          if (root.pendingPathsError === "") root.pendingPathsError = "invalid cantrip paths output"
        }
        root.pathsStdoutDone = true
        root.finalizePathsResolve()
      }
    }
    stderr: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        var msg = String(text || "").trim()
        if (msg !== "") {
          root.pendingPathsError = msg
          if (!root.pathsReady && root.pathsResolveExited) {
            root.pathsError = msg
          }
        }
      }
    }
    onExited: function(code) {
      root.pathsResolveCode = code
      root.pathsResolveExited = true
      root.finalizePathsResolve()
    }
    onRunningChanged: {
      if (!running) {
        Qt.callLater(function() {
          if (!pathsResolver.running && !root.pathsResolveExited && !root.pathsResolveSettled) {
            root.pathsResolveSettled = true
            root.statePath = ""
            root.pathsReady = false
            root.pathsError = root.pendingPathsError !== "" ? root.pendingPathsError : "could not run cantrip"
          }
        })
      }
    }
  }

  FileView {
    id: stateFile
    path: root.statePath
    watchChanges: root.statePath !== ""
    onLoaded: root.parseState(text())
    onFileChanged: reload()
  }

  Process {
    id: actionProc
    onExited: stateFile.reload()
  }

  Process {
    id: asrSwitchProc
    stderr: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        var msg = String(text || "").trim()
        if (msg !== "") {
          root.asrSwitchErr = msg
          if (root.asrSwitchExited && root.asrSwitchCode !== 0) {
            root.cliError = msg
          }
        }
      }
    }
    onExited: function(code) {
      root.asrSwitchCode = code
      root.asrSwitchExited = true
      root.asrSwitchPending = false
      if (code === 0) {
        root.cliError = ""
      } else {
        root.cliError = root.asrSwitchErr !== "" ? root.asrSwitchErr : ("failed to switch ASR mode (exit " + code + ")")
      }
      stateFile.reload()
      root.probeAsrHealth()
    }
    onRunningChanged: {
      if (!running) {
        Qt.callLater(function() {
          if (!asrSwitchProc.running && !root.asrSwitchExited && root.asrSwitchPending) {
            root.asrSwitchPending = false
            root.cliError = root.asrSwitchErr !== "" ? root.asrSwitchErr : "could not run cantrip"
            stateFile.reload()
          }
        })
      }
    }
  }

  component ThemeCommand: Process {
    id: proc
    property bool busy: false
    property string output: ""
    property string error: ""
    signal completed(int code, string output, string error)

    function run(args) {
      output = ""
      error = ""
      busy = true
      command = [root.cliBin].concat(args)
      running = true
    }
    function finish(code) {
      if (!busy) return
      var stdoutText = output, stderrText = error
      busy = false
      completed(code, stdoutText, stderrText)
    }

    stdout: StdioCollector { onStreamFinished: proc.output = text }
    stderr: StdioCollector { onStreamFinished: proc.error = String(text).trim() }
    onExited: function(code) { proc.finish(code) }
    onRunningChanged: { if (!running) proc.finish(-1) }
  }

  ThemeCommand {
    id: catalogProc
    onCompleted: function(code, output, error) { root.applyThemeCatalog(code, output, error) }
  }

  ThemeCommand {
    id: flavorProc
    onCompleted: function(code, output, error) { root.finishThemeSave(code, error) }
  }

  ThemeCommand {
    id: previewProc
    property string action: ""
    property int revision: -1
    onCompleted: function(code, output, error) {
      if (code === 0) {
        if (root.opened && revision === root.previewRevision) root.previewCommandError = ""
        if (action === "stop") {
          root.unobservedPreview = null
          root.closePreviewQueued = false
        } else {
          // A successful start owns a stop even while FileView still shows an older phase.
          try {
            var reply = JSON.parse(output)
            var snapshot = reply.state || {}
            if (reply.ok && reply.phase === "preview" && (reply.state || reply.target)
                && snapshot.preview_owner !== "dev") root.unobservedPreview = snapshot
          } catch (e) {}
        }
      } else if (root.opened && revision === root.previewRevision) {
        root.previewCommandError = error || "Could not run cantrip preview."
      }
      stateFile.reload()
      root.runNextPreview()
    }
  }

  Process {
    id: copyProc
    command: [root.cliBin, "copy"]
    stderr: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        var msg = String(text || "").trim()
        if (msg !== "") root.copyError = msg
      }
    }
    onExited: function(code) {
      root.copyPending = false
      if (code === 0) {
        root.copiedFeedback = true
        copyResetTimer.restart()
      } else if (root.copyError === "") {
        root.copyError = "Could not copy last successful text. Run cantrip copy for details."
      }
    }
    onRunningChanged: {
      if (!running) {
        Qt.callLater(function() {
          if (!copyProc.running && root.copyPending) {
            root.copyPending = false
            root.copyError = "Could not run cantrip copy."
          }
        })
      }
    }
  }

  Process {
    id: healthProc
    stdout: StdioCollector {
      waitForEnd: true
      onStreamFinished: root.parseHealth(text)
    }
    onExited: {
      if (root.healthProbeQueued) {
        root.healthProbeQueued = false
        root.probeAsrHealth()
      }
    }
  }

  Timer {
    id: copyResetTimer
    interval: 1200
    repeat: false
    onTriggered: root.copiedFeedback = false
  }

  onOpenedChanged: {
    if (opened) {
      root.pickerOpening++
      if (!root.pathsReady) {
        root.startPathsResolve()
      } else {
        stateFile.reload()
        root.probeAsrHealth()
        root.loadThemeCatalog()
      }
      root.actionIndex = 0
      root.cursorActive = false
    } else {
      root.previewRevision++
      root.queuedPreview = ""
      // Serialize the close stop behind any preview command already dispatched.
      if (root.isPickerPreview || previewProc.busy) root.closePreviewQueued = true
      root.runNextPreview()
    }
  }

  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight

  BarIconButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    active: root.isActive
    tooltipText: ""
    iconComponent: Component {
      Item {
        CantripIcon {
          x: (parent.width - width) / 2
          y: (parent.height - height) / 2
          iconSize: button.iconSize
          color: root.barIconColor
          active: root.isActive
          stopped: root.isStopped
        }
      }
    }
    onPressed: function(b) {
      if (b === Qt.RightButton) {
        if (root.pathsReady) root.runCli(["toggle"])
      } else {
        root.toggle()
      }
    }
  }

  KeyboardPanel {
    id: panel
    anchorItem: button
    owner: root
    bar: root.bar
    open: root.opened
    focusTarget: panel.loadedContent
    contentWidth: panel.fittedContentWidth(Style.space(368))
    contentHeight: panel.fittedContentHeight(panel.loadedContentHeight)

    content: PanelKeyCatcher {
      anchors.fill: parent
      implicitHeight: col.implicitHeight
      onMoveRequested: function(dx, dy) {
        if (!root.cursorActive) { root.cursorActive = true; return }
        var step = dx !== 0 ? dx : dy
        var total = root.actionRows.length + root.builtinThemes.length + root.customThemes.length
        root.actionIndex = (root.actionIndex + step + total) % total
      }
      onActivateRequested: root.chooseFromKeyboard(root.actionIndex)
      onCloseRequested: root.close()
      onTabRequested: function(direction) { root.switchPanel(direction) }

      Column {
        id: col
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        spacing: Style.space(12)

        // ---------- Header ----------
        Item {
          width: parent.width
          implicitHeight: Math.max(titleRow.implicitHeight, statusPill.implicitHeight)

          Row {
            id: titleRow
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            spacing: Style.space(8)

            CantripIcon {
              iconSize: Style.font.icon
              color: root.isActive ? root.accent : root.foreground
              active: root.isActive
              stopped: root.isStopped
              anchors.verticalCenter: parent.verticalCenter
            }

            Text {
              textFormat: Text.PlainText
              text: "CANTRIP"
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
              font.bold: true
              color: root.foreground
              anchors.verticalCenter: parent.verticalCenter
            }
          }

          Rectangle {
            id: statusPill
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            color: root.isActive ? Qt.rgba(root.accent.r, root.accent.g, root.accent.b, 0.18) : root.subtleFill
            border.color: root.isActive ? root.accent : root.subtleBorder
            border.width: 1
            radius: Style.cornerRadius
            implicitWidth: statusText.implicitWidth + Style.space(14)
            implicitHeight: statusText.implicitHeight + Style.space(6)

            Text {
              id: statusText
              anchors.centerIn: parent
              textFormat: Text.PlainText
              text: root.statusLabel
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
              font.bold: true
              color: root.statusColor
            }
          }
        }

        // ---------- Telemetry card ----------
        Rectangle {
          width: parent.width
          implicitHeight: infoCol.implicitHeight + Style.space(16)
          color: root.subtleFill
          border.color: root.subtleBorder
          border.width: 1
          radius: Style.cornerRadius

          Column {
            id: infoCol
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: Style.space(8)
            spacing: Style.space(6)

            Repeater {
              model: [
                { id: "hotkey", k: "HOTKEY", v: root.hotkey || "none", tone: "normal" },
                { id: "asr_mode", k: "ASR", v: (root.asrMode === "auto" ? ("auto (" + root.asrPrefer + " first)") : (root.asrMode + " only")) + " · " + root.asrHealthSummary + (root.asrSwitchPending ? "  (saving...)" : "  (switch)"), tone: !root.asrHealthChecked ? "dim" : (root.asrModeHealthy ? "accent" : "urgent"), clickable: !root.asrSwitchPending },
                { id: "last_asr", k: "LAST ASR", v: root.lastAsrKind === "" ? "—" : (root.lastAsrKind + (root.lastAsrFallback ? " (fallback)" : "")), tone: root.lastAsrFallback ? "urgent" : "normal" },
                { id: "model", k: "MODEL", v: root.shortModel, tone: "normal" },
                { id: "llm", k: "LLM", v: (root.postProcessEnabled ? (root.postProcessModel || "on") : "off") + "  (toggle)", tone: root.postProcessEnabled ? "accent" : "dim", clickable: true },
                { id: "glow", k: "GLOW", v: root.glowTarget + "  (switch)", tone: "accent", clickable: true },
                { id: "sounds", k: "SOUNDS", v: (root.soundsEnabled ? "on" : "off") + "  (toggle)", tone: "accent", clickable: true },
                { id: "latency", k: "LATENCY", v: root.latencyLabel, tone: "normal" }
              ]

              Item {
                required property var modelData
                width: infoCol.width
                implicitHeight: rowLabel.implicitHeight + Style.space(2)

                Text {
                  id: rowLabel
                  anchors.left: parent.left
                  anchors.verticalCenter: parent.verticalCenter
                  textFormat: Text.PlainText
                  text: modelData.k
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                  color: root.dim
                }

                Text {
                  anchors.right: parent.right
                  anchors.left: rowLabel.right
                  anchors.leftMargin: Style.space(10)
                  anchors.verticalCenter: parent.verticalCenter
                  horizontalAlignment: Text.AlignRight
                  elide: Text.ElideMiddle
                  textFormat: Text.PlainText
                  text: modelData.v
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.bodySmall
                  color: modelData.tone === "accent" ? root.accent : (modelData.tone === "urgent" ? root.urgent : (modelData.tone === "dim" ? root.dim : root.foreground))
                }

                MouseArea {
                  anchors.fill: parent
                  enabled: root.pathsReady && modelData.clickable === true
                  cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                  onClicked: {
                    if (modelData.id === "glow") root.toggleGlowTarget()
                    else if (modelData.id === "sounds") root.toggleSounds()
                    else if (modelData.id === "llm") root.togglePostProcess()
                    else if (modelData.id === "asr_mode") root.cycleAsrMode()
                  }
                }
              }
            }
          }
        }

        // ---------- Live flavor picker (clicking auditions immediately) ----------
        Column {
          width: parent.width
          spacing: Style.space(5)

          Item {
            width: parent.width
            implicitHeight: flavorTitle.implicitHeight

            Text {
              id: flavorTitle
              anchors.left: parent.left
              textFormat: Text.PlainText
              text: "GLOW FLAVOR"
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
              color: root.dim
            }

            Text {
              anchors.right: parent.right
              textFormat: Text.PlainText
              text: root.previewOwner === "dev" ? "DEV PREVIEW" : root.isPickerPreview ? "LIVE PREVIEW · SPEAK TO TEST" : "SELECT TO PREVIEW LIVE"
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
              color: root.isPreview ? root.accent : root.dim
            }
          }

          Grid {
            width: parent.width
            columns: 4
            columnSpacing: Style.space(6)
            rowSpacing: Style.space(6)

            Repeater {
              model: root.builtinThemes

              Rectangle {
                required property var modelData
                required property int index
                readonly property bool isCurrent: root.glowStyle === modelData.id
                readonly property bool selected: root.cursorActive && root.actionIndex === index + root.actionRows.length
                Accessible.role: Accessible.Button
                Accessible.name: modelData.name
                width: (col.width - Style.space(18)) / 4
                height: Style.space(28)
                radius: Style.cornerRadius
                color: isCurrent
                  ? Qt.rgba(root.accent.r, root.accent.g, root.accent.b, 0.20)
                  : (selected || pillMouse.containsMouse ? root.hoverFill : root.subtleFill)
                border.color: isCurrent || selected ? root.accent : root.subtleBorder
                border.width: selected ? 2 : 1

                Text {
                  anchors.centerIn: parent
                  width: parent.width - Style.space(8)
                  horizontalAlignment: Text.AlignHCenter
                  elide: Text.ElideRight
                  textFormat: Text.PlainText
                  text: modelData.name
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                  font.bold: isCurrent
                  color: isCurrent ? root.accent : root.foreground
                }

                MouseArea {
                  id: pillMouse
                  anchors.fill: parent
                  enabled: root.pathsReady
                  hoverEnabled: true
                  cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                  onClicked: root.selectFlavor(modelData.id)
                }
              }
            }
          }

          Text {
            visible: customList.count > 0
            text: "CUSTOM"
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
            color: root.dim
          }

          ListView {
            id: customList
            readonly property int rowHeight: Style.space(36)
            visible: count > 0
            width: parent.width
            height: Math.min(count * rowHeight + Math.max(0, count - 1) * spacing, Style.space(120))
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            spacing: Style.space(4)
            model: root.customThemes
            currentIndex: root.cursorActive ? Math.max(-1, root.actionIndex - root.actionRows.length - root.builtinThemes.length) : -1
            onCurrentIndexChanged: if (currentIndex >= 0) positionViewAtIndex(currentIndex, ListView.Contain)

            delegate: Rectangle {
              required property var modelData
              required property int index
              readonly property bool isCurrent: root.glowStyle === modelData.id
              readonly property bool selected: customList.currentIndex === index
              width: customList.width - Style.space(7)
              height: customList.rowHeight
              radius: Style.cornerRadius
              color: isCurrent ? Qt.rgba(root.accent.r, root.accent.g, root.accent.b, 0.20)
                : (selected || customMouse.containsMouse ? root.hoverFill : root.subtleFill)
              border.color: isCurrent || selected ? root.accent : root.subtleBorder
              border.width: selected ? 2 : 1
              Accessible.role: Accessible.Button
              Accessible.name: modelData.name + " (" + modelData.id + ")"

              Column {
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                anchors.leftMargin: Style.space(8)
                anchors.rightMargin: Style.space(8)

                Text {
                  width: parent.width
                  elide: Text.ElideRight
                  textFormat: Text.PlainText
                  text: modelData.name
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.bodySmall
                  font.bold: isCurrent
                  color: isCurrent ? root.accent : root.foreground
                }

                Text {
                  width: parent.width
                  elide: Text.ElideMiddle
                  textFormat: Text.PlainText
                  text: modelData.id
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                  color: root.dim
                }
              }

              MouseArea {
                id: customMouse
                anchors.fill: parent
                enabled: root.pathsReady
                hoverEnabled: true
                cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                onClicked: root.selectFlavor(modelData.id)
              }
            }

            Rectangle {
              parent: customList
              visible: customList.contentHeight > customList.height
              x: customList.width - width
              y: Math.max(0, customList.visibleArea.yPosition) * customList.height
              width: Style.space(3)
              height: Math.max(width, customList.height * customList.visibleArea.heightRatio)
              radius: width / 2
              color: root.dim
            }
          }

          Text {
            visible: text !== ""
            width: parent.width
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            text: root.savingTheme ? "Saving " + (root.queuedTheme || root.savingTheme).id + "…"
              : root.missingTheme ? "Configured: " + root.glowStyle + " (not in catalog)" : ""
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
            color: root.dim
          }
        }

        // ---------- Error / warning banner ----------
        Rectangle {
          visible: errText.text !== ""
          width: parent.width
          implicitHeight: errText.implicitHeight + Style.space(12)
          color: Qt.rgba(root.urgent.r, root.urgent.g, root.urgent.b, 0.12)
          border.color: root.urgent
          border.width: 1
          radius: Style.cornerRadius

          Text {
            id: errText
            anchors.fill: parent
            anchors.margins: Style.space(6)
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            text: [root.pathsError || root.cliError || root.lastError, root.copyError].filter(msg => msg !== "").join("\n")
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
            color: root.urgent
          }
        }

        Column {
          width: parent.width

          DiagnosticText { text: root.themeSaveError }
          DiagnosticText { text: root.previewCommandError }
          DiagnosticText {
            maximumLineCount: 4
            text: [root.themeError, root.catalogError].filter(msg => msg !== "").join("\n")
          }
        }

        // ---------- Last successful text (click to copy) ----------
        Rectangle {
          visible: root.lastText !== ""
          width: parent.width
          implicitHeight: lastCol.implicitHeight + Style.space(12)
          color: copyArea.containsMouse ? root.hoverFill : root.subtleFill
          border.color: root.subtleBorder
          border.width: 1
          radius: Style.cornerRadius

          Column {
            id: lastCol
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: Style.space(6)
            spacing: Style.space(4)

            Text {
              textFormat: Text.PlainText
              text: root.copiedFeedback ? "COPIED TO CLIPBOARD" : "COPY LAST SUCCESSFUL TEXT"
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
              color: root.copiedFeedback ? root.accent : root.dim
            }

            Text {
              width: parent.width
              wrapMode: Text.Wrap
              maximumLineCount: 3
              elide: Text.ElideRight
              textFormat: Text.PlainText
              text: root.lastText
              font.family: root.fontFamily
              font.pixelSize: Style.font.bodySmall
              color: root.foreground
            }
          }

          MouseArea {
            id: copyArea
            anchors.fill: parent
            enabled: root.pathsReady && !root.copyPending
            hoverEnabled: true
            cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
            onClicked: root.copyLastText()
          }
        }

        // ---------- Action row ----------
        Row {
          width: parent.width
          id: actionRow
          spacing: Style.space(8)

          Repeater {
            model: root.actionRows

            Rectangle {
              required property var modelData
              required property int index
              readonly property bool selected: root.cursorActive && root.actionIndex === index
              width: (actionRow.width - actionRow.spacing * (root.actionRows.length - 1)) / root.actionRows.length
              height: Style.space(32)
              radius: Style.cornerRadius
              color: (btnMouse.containsMouse || selected)
                ? root.hoverFill
                : (modelData.primary ? Qt.rgba(root.accent.r, root.accent.g, root.accent.b, 0.16) : root.subtleFill)
              border.color: (selected || modelData.primary) ? root.accent : root.subtleBorder
              border.width: selected ? 2 : 1

              Text {
                anchors.centerIn: parent
                textFormat: Text.PlainText
                text: modelData.label
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: modelData.primary || selected
                color: (modelData.primary || selected) ? root.accent : root.foreground
              }

              MouseArea {
                id: btnMouse
                anchors.fill: parent
                enabled: root.pathsReady
                hoverEnabled: true
                cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
                onClicked: root.triggerAction(modelData.id)
              }
            }
          }
        }
      }
    }
  }
}
