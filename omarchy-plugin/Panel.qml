import QtQuick
import QtQuick.Controls as Controls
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
  property int deliveries: -1 // The daemon's count, or -1 before the first read.
  property int landings: 0
  property string hotkey: "CTRL + SPACE"
  property string model: "istupakov/parakeet-tdt-0.6b-v3-onnx"
  property string asrMode: "auto"
  property string asrPrefer: "remote"
  property string lastAsrKind: ""
  property bool lastAsrFallback: false
  property string glowTarget: "window"
  property string glowStyle: ""
  property string localConfiguredTheme: ""
  property bool hasConfiguredTheme: false
  readonly property string configuredTheme: hasConfiguredTheme ? localConfiguredTheme : glowStyle
  property string missingConfiguredTheme: ""
  property string configurationError: ""
  property string previewOwner: ""
  property string themeError: ""
  property string themeSaveError: ""
  property string themeSaveNotice: ""
  property string previewIntentError: ""
  property string automaticStopError: ""
  readonly property string previewCommandError: [automaticStopError, previewIntentError].filter(line => line).join("\n")
  property string catalogError: ""
  readonly property var fallbackThemes: [
    "horizon", "orbit", "prism", "opal", "notch", "scope", "lissajous", "orb",
    "spectra", "sparks", "northern", "tide", "halftone", "tesla", "tally", "viewfinder", "console"
  ].map(id => ({ id: id, name: id }))
  property var builtinThemes: fallbackThemes
  property var customThemes: []
  property var shortThemes: []
  property bool catalogPresented: false
  readonly property var presentedShortThemes: catalogPresented ? shortThemes : []
  property var thumbnails: ({})
  property var runningThemeDiagnostics: ({})
  property var thumbnailQueue: []
  property var thumbnailWork: null
  property var missingImages: ({})
  property int catalogRequested: 0
  property int catalogLoadingRevision: 0
  property bool catalogNeedsBuiltInThumbnails: false
  property var thumbnailRepliesDuringCatalog: ({})
  readonly property bool catalogLoading: catalogProc.busy
  readonly property alias themeGallery: gallery
  readonly property bool pickerVisible: opened || gallery.visible
  property int previewRevision: 0
  property int pickerEpoch: 0
  property var savingTheme: null
  property var queuedTheme: null
  property bool queuedPreviewStart: false
  property bool queuedPreviewStop: false
  property var acquiredPreview: null
  property bool cleanupRequested: false
  property var unobservedPreview: null
  property var previewState: null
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
  property string keyboardAction: "preview"
  readonly property var actionRows: [
    { id: "preview", label: root.isPickerPreview ? "STOP PREVIEW" : "PREVIEW", primary: root.isPickerPreview },
    { id: "config", label: "CONFIG", primary: false }
  ]
  property bool cursorActive: false
  readonly property var telemetryActions: ["asr_mode", "llm", "glow", "sounds"]
  readonly property int shortListStart: actionRows.length + telemetryActions.length
  readonly property int moreActionIndex: shortListStart + presentedShortThemes.length
  readonly property var keyboardActions: actionRows.map(row => row.id).concat(telemetryActions,
    presentedShortThemes.map(row => "theme:" + row.id), ["more"], lastText !== "" ? ["copy"] : [])
  readonly property int actionIndex: keyboardActions.includes(keyboardAction) ? keyboardActions.indexOf(keyboardAction) : moreActionIndex
  onKeyboardActionsChanged: if (!keyboardActions.includes(keyboardAction)) keyboardAction = "more"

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
  readonly property string missingTheme: missingConfiguredTheme || (configuredTheme !== ""
    && !builtinThemes.concat(customThemes).some(row => row.id === configuredTheme) ? configuredTheme : "")
  readonly property string configuredSummary: !catalogPresented ? "" : missingTheme ? "Configured theme not found: " + missingTheme
    : configuredTheme === "" ? "No configured theme" : ""
  readonly property string selectionProgress: savingTheme ? "Saving " + (queuedTheme || savingTheme).id + "…" : ""
  readonly property string previewHint: previewOwner === "dev" ? "Developer preview active"
    : isPickerPreview ? "Live preview · speak to test" : configuredTheme === "none" ? "The glow is off" : "Select a theme to preview live"
  readonly property string runningThemeDiagnostic: themeError ? "Running session: " + themeError : ""
  readonly property bool isActive: phase === "listening" || phase === "transcribing" || phase === "pasting" || phase === "preview"
  readonly property bool isStopped: phase === "stopped"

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
      if (typeof data.deliveries === "number") {
        if (root.deliveries >= 0 && data.deliveries > root.deliveries) root.landings++
        root.deliveries = data.deliveries
      }
      if (typeof data.hotkey === "string") root.hotkey = data.hotkey
      if (typeof data.model === "string") root.model = data.model
      if (typeof data.asr_mode === "string") root.asrMode = data.asr_mode
      if (typeof data.asr_prefer === "string") root.asrPrefer = data.asr_prefer
      if (typeof data.last_asr_kind === "string") root.lastAsrKind = data.last_asr_kind
      if (typeof data.last_asr_fallback === "boolean") root.lastAsrFallback = data.last_asr_fallback
      if (typeof data.glow_target === "string") root.glowTarget = data.glow_target
      if (typeof data.glow_style === "string") root.glowStyle = data.glow_style
      root.previewOwner = typeof data.preview_owner === "string" ? data.preview_owner : ""
      root.previewState = data
      if (root.unobservedPreview && root.previewSeen(root.unobservedPreview, data)) root.unobservedPreview = null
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
      if (root.opened) root.probeAsrHealth()
      if (root.pickerVisible) root.loadThemeCatalog()
    } else {
      root.failPathsResolve("unsafe cantrip runtime directory")
    }
  }

  function failPathsResolve(fallback) {
    root.statePath = ""
    root.pathsReady = false
    root.pathsError = root.pendingPathsError || fallback
    if (root.pickerVisible && !catalogProc.busy) {
      root.catalogLoadingRevision = root.catalogRequested
      root.applyThemeCatalog(-1, "", "")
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

  function refreshThemeCatalog(passive = false) {
    if (!root.pickerVisible) return
    // Keep ordinary draw requests even when a passive read is already in flight.
    if (!passive) root.catalogNeedsBuiltInThumbnails = true
    root.catalogRequested++
    if (!root.pathsReady) root.startPathsResolve()
    else root.loadThemeCatalog()
  }

  function loadThemeCatalog() {
    if (!root.pickerVisible || !root.pathsReady || catalogProc.busy
        || root.catalogLoadingRevision === root.catalogRequested) return
    root.catalogLoadingRevision = root.catalogRequested
    root.thumbnailRepliesDuringCatalog = ({})
    catalogProc.run(["theme", "list", "--json"])
  }

  function parseReply(output) {
    try { return JSON.parse(output) } catch (e) { return null }
  }

  function validThemeId(id, custom) {
    return typeof id === "string" && (custom ? /^custom\/[a-z0-9][a-z0-9-]{0,31}$/ : /^[a-z0-9][a-z0-9-]{0,31}$/).test(id)
  }

  function validRevision(revision) {
    return typeof revision === "string" && /^[0-9a-f]{64}$/.test(revision)
  }

  function validatedThumbnail(thumb, id) {
    if (!thumb || thumb.version !== 1 || thumb.id !== id) return null
    if (!validRevision(thumb.revision) && !(thumb.revision === "" && thumb.status === "failed_check")) return null
    if (!["unchecked", "pending", "ready", "failed_check", "unavailable_renderer", "obsolete"].includes(thumb.status)) return null
    if (thumb.status === "ready" && (typeof thumb.path !== "string" || !thumb.path.startsWith("/"))) return null
    return thumb
  }

  function applyThemeCatalog(code, output, error) {
    if (!root.pickerVisible) return
    if (root.catalogLoadingRevision !== root.catalogRequested) {
      root.loadThemeCatalog()
      return
    }
    var queueBuiltIns = root.catalogNeedsBuiltInThumbnails
    root.catalogNeedsBuiltInThumbnails = false
    var builtins = root.fallbackThemes, custom = [], thumbs = {}, running = {}, shortIds = null
    var catalog = code === 0 ? root.parseReply(output) : null
    if (catalog && Array.isArray(catalog.builtin_styles) && Array.isArray(catalog.custom_styles)) {
      var available = {}
      function rows(entries, isCustom) {
        return entries.filter(row => row && root.validThemeId(row.id, isCustom) && typeof row.name === "string").map(row => {
          var thumbnail = root.validatedThumbnail(row.thumbnail, row.id)
          if (thumbnail) thumbs[row.id] = thumbnail
          var sessionError = row.running_session ? row.running_session.error : row.error
          if (typeof sessionError === "string" && sessionError !== "") running[row.id] = "Running session: " + sessionError
          var summary = { id: row.id, name: row.name }
          available[row.id] = summary
          return summary
        })
      }
      builtins = rows(catalog.builtin_styles, false)
      custom = rows(catalog.custom_styles, true)
      if (Array.isArray(catalog.short_list)) shortIds = catalog.short_list.filter(id => Object.prototype.hasOwnProperty.call(available, id)).map(id => available[id])
      root.configurationError = catalog.configuration_error || ""
      root.missingConfiguredTheme = catalog.missing_configured_style || ""
      root.catalogError = catalog.discovery_error || (root.configurationError ? "" : error)
    } else {
      catalog = null
      root.configurationError = ""
      root.missingConfiguredTheme = ""
      root.catalogError = (error ? error + "\n" : "") + "Custom catalog unavailable. Refresh or update Cantrip."
    }
    root.hasConfiguredTheme = catalog !== null && typeof catalog.configured_style === "string"
    root.localConfiguredTheme = root.hasConfiguredTheme ? catalog.configured_style : ""
    // Status changes must not recreate delegates or steal keyboard focus.
    if (JSON.stringify(root.builtinThemes) !== JSON.stringify(builtins)) root.builtinThemes = builtins
    if (JSON.stringify(root.customThemes) !== JSON.stringify(custom)) root.customThemes = custom
    if (shortIds === null) {
      var rows = builtins.concat(custom)
      shortIds = rows.filter(row => row.id === root.configuredTheme).concat(builtins.filter(row => row.id !== root.configuredTheme)).slice(0, 7)
    }
    if (JSON.stringify(root.shortThemes) !== JSON.stringify(shortIds)) root.shortThemes = shortIds
    // A thumbnail reply may have arrived while this passive catalog read was in flight.
    for (var id in root.thumbnailRepliesDuringCatalog) {
      var reply = root.thumbnailRepliesDuringCatalog[id]
      if (root.sameThumbnail(reply, thumbs[id]) && thumbs[id].status !== "ready") thumbs[id] = reply
    }
    root.thumbnails = thumbs
    root.runningThemeDiagnostics = running
    root.catalogPresented = true
    if (queueBuiltIns) root.queueBuiltInThumbnails(false)
    else root.renderNextThumbnail() // Resume work that was already queued.
  }

  function sameThumbnail(a, b) {
    return a && b && a.id === b.id && a.revision === b.revision
  }

  function thumbnailFor(id) {
    var thumb = Object.prototype.hasOwnProperty.call(root.thumbnails, id) ? root.thumbnails[id] : {id: id, status: "unchecked"}
    if (sameThumbnail(root.thumbnailWork, thumb) || root.thumbnailQueue.some(request => sameThumbnail(request, thumb)))
      return {id: id, revision: thumb.revision, status: "pending"}
    return thumb
  }

  function hasThumbnailWork(row, retry) {
    var thumb = root.thumbnailFor(row.id)
    return root.validRevision(thumb.revision) && (thumb.status === "unchecked"
      || retry && (thumb.status === "failed_check" || thumb.status === "unavailable_renderer"))
  }

  function renderCustomThumbnails() {
    // Only these displayed, versioned sources are approved. Reloads never expand this batch.
    if (!gallery.visible || !root.pathsReady || !root.catalogPresented) return
    root.queueThumbnails(root.customThemes.filter(row => root.hasThumbnailWork(row, true)).map(row => ({
      id: row.id, revision: root.thumbnails[row.id].revision, custom: true, retry: true
    })))
  }

  function queueBuiltInThumbnails(retry) {
    if (!root.pickerVisible || !root.catalogPresented) return
    var rows = gallery.visible ? root.builtinThemes : root.presentedShortThemes.filter(row => !row.id.startsWith("custom/"))
    root.queueThumbnails(rows.filter(row => root.hasThumbnailWork(row, retry)
      || root.thumbnailFor(row.id).status === "pending" && root.validRevision(root.thumbnails[row.id].revision)).map(row => ({
      id: row.id, revision: root.thumbnails[row.id].revision, custom: false, retry: retry
    })))
  }

  function queueThumbnails(requests) {
    var queue = root.thumbnailQueue.slice()
    for (var request of requests) {
      if (!root.sameThumbnail(root.thumbnailWork, request) && !queue.some(pending => root.sameThumbnail(pending, request))) queue.push(request)
    }
    root.thumbnailQueue = queue
    root.renderNextThumbnail()
  }

  function renderNextThumbnail() {
    if (thumbnailProc.busy || root.catalogLoading || !root.pathsReady) return
    var queue = root.thumbnailQueue.slice()
    while (queue.length) {
      var request = queue.shift()
      if (!root.sameThumbnail(root.thumbnails[request.id], request)) continue
      if (!request.custom && (!root.catalogPresented || !root.pickerVisible
          || !gallery.visible && !root.presentedShortThemes.some(row => row.id === request.id))) continue
      if (root.thumbnails[request.id].status === "ready") continue
      var args = ["theme", "thumbnail", request.id, "--revision", request.revision]
      if (request.custom) args.push("--allow-custom")
      if (request.retry) args.push("--retry")
      root.thumbnailWork = request
      root.thumbnailQueue = queue
      thumbnailProc.run(args)
      return
    }
    root.thumbnailQueue = []
  }

  function finishThumbnail(code, output, error) {
    var work = root.thumbnailWork
    root.thumbnailWork = null
    var thumb = root.validatedThumbnail(root.parseReply(output), work.id)
    if (root.sameThumbnail(root.thumbnails[work.id], work)) {
      if (code !== 0 || !root.sameThumbnail(work, thumb)) {
        thumb = { id: work.id, revision: work.revision, status: "unavailable_renderer",
          diagnostic: error || "Could not get a thumbnail. Refresh or update Cantrip and retry." }
      }
      var updated = Object.assign({}, root.thumbnails)
      updated[work.id] = thumb
      root.thumbnails = updated
      if (thumb.status === "obsolete") root.refreshThemeCatalog()
      else if (catalogProc.busy && ["ready", "failed_check", "unavailable_renderer"].includes(thumb.status))
        root.thumbnailRepliesDuringCatalog[work.id] = thumb
    }
    root.renderNextThumbnail()
  }

  function thumbnailImageFailed(thumb) {
    if (root.thumbnails[thumb.id] !== thumb) return
    var key = thumb.id + ":" + thumb.revision
    var repeats = Object.prototype.hasOwnProperty.call(root.missingImages, key)
    var updated = Object.assign({}, root.thumbnails)
    updated[thumb.id] = {id: thumb.id, revision: thumb.revision, status: "unchecked",
      diagnostic: "Thumbnail is no longer available. Refresh the gallery."}
    root.thumbnails = updated
    if (!repeats) {
      root.missingImages[key] = true
      root.refreshThemeCatalog()
    }
  }

  function openGallery() {
    gallery.openAndFocus()
  }

  function endPickerPreview() {
    root.pickerEpoch++
    root.previewRevision++
    root.queuedPreviewStart = false
    root.cleanupRequested = root.acquiredPreview !== null
    root.runNextPickerCommand()
  }

  function selectFlavor(id) {
    if (!root.pathsReady || !root.pickerVisible) return
    if (id === "none") root.endPickerPreview()
    var pending = root.queuedTheme || root.savingTheme
    if (pending && pending.id === id && pending.epoch === root.pickerEpoch
        && pending.previewRevision === root.previewRevision) return
    var selection = { id: id, epoch: root.pickerEpoch, previewRevision: ++root.previewRevision }
    if (root.savingTheme && root.savingTheme.id === id) {
      // Renew the preview intent without repeating the in-flight write.
      root.savingTheme = selection
      root.queuedTheme = null
    } else root.queuedTheme = selection
    root.queuedPreviewStart = false
    root.themeSaveError = ""
    root.themeSaveNotice = ""
    root.previewIntentError = ""
    root.runNextPickerCommand()
  }

  function finishThemeSave(code, output, error) {
    var saved = root.savingTheme
    root.savingTheme = null
    var reply = root.parseReply(output)
    var persisted = reply ? reply.saved === true : code === 0 || error.startsWith("cantrip: saved glow_style ")
    if (persisted) {
      root.hasConfiguredTheme = true
      root.localConfiguredTheme = saved.id
      root.missingConfiguredTheme = ""
      root.configurationError = ""
      root.refreshThemeCatalog()
      var ref = reply && reply.thumbnail_request
      if (saved.id.startsWith("custom/") && ref && ref.id === saved.id && root.validRevision(ref.revision))
        root.queueThumbnails([{id: ref.id, revision: ref.revision, custom: true, retry: false}])
    }
    stateFile.reload()
    if (!root.queuedTheme) {
      var detail = reply && reply.error || error
      var reloaded = persisted && (reply ? reply.reloaded === true : code === 0 && !detail)
      if (!persisted) root.themeSaveError = detail || ("Could not save " + saved.id + ". Run cantrip theme list for details.")
      else if (!reloaded) {
        if (detail) root.themeSaveError = "Saved " + saved.id + ", but reload failed.\n" + detail
        else root.themeSaveNotice = "Saved " + saved.id + ". Start Cantrip to preview it live."
      } else if (detail) root.themeSaveError = "Saved " + saved.id + ", but hotkey binding failed.\n" + detail
      if (reloaded && saved.id !== "none" && root.pickerVisible && saved.previewRevision === root.previewRevision) root.queuedPreviewStart = true
    }
    root.runNextPickerCommand()
  }

  function runNextPickerCommand() {
    if (!root.pathsReady) return
    // Writes have their own lane. Never cancel an in-flight writer: it may still commit.
    if (!flavorProc.busy && root.queuedTheme) {
      root.savingTheme = root.queuedTheme
      root.queuedTheme = null
      flavorProc.run(["config", "set", "glow_style", root.savingTheme.id, "--json"])
    }
    if (previewProc.busy) return
    if (root.queuedPreviewStop) {
      root.queuedPreviewStop = false
      previewProc.action = "stop"
      previewProc.run(["preview", "stop"])
    } else if (root.cleanupRequested && root.acquiredPreview) {
      var proof = root.acquiredPreview
      // Consume this close, not its proof. A failed attempt waits for another close.
      root.cleanupRequested = false
      previewProc.action = "conditional-stop"
      previewProc.run(["preview", "stop", "--if-session", proof.daemon_id, String(proof.session)])
    } else if (!flavorProc.busy && root.pickerVisible && root.queuedPreviewStart) {
      root.queuedPreviewStart = false
      previewProc.action = "start"
      previewProc.revision = root.previewRevision
      previewProc.epoch = root.pickerEpoch
      previewProc.run(["preview", "start"])
    }
  }

  function previewSeen(snapshot, observed) {
    if (!observed) return false
    if (!Number.isSafeInteger(snapshot.session)) return observed.phase === "preview" && observed.preview_owner !== "dev"
    return observed.pid === snapshot.pid && observed.session >= snapshot.session
  }

  function chooseFromKeyboard() {
    var action = root.keyboardAction
    if (action === "more") root.openGallery()
    else if (action === "copy") root.copyLastText()
    else if (action.startsWith("theme:")) root.selectFlavor(action.slice(6))
    else root.triggerAction(action)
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

  component PanelAction: Rectangle {
    id: control
    required property string label
    property bool primary: false
    property bool keyboardSelected: false
    signal triggered()
    enabled: root.pathsReady
    implicitHeight: Math.max(Style.space(32), actionText.implicitHeight + Style.space(12))
    radius: Style.cornerRadius
    color: mouse.containsMouse ? root.hoverFill : primary
      ? Qt.rgba(root.accent.r, root.accent.g, root.accent.b, 0.16) : root.subtleFill
    border.color: keyboardSelected ? root.foreground : primary ? root.accent : root.subtleBorder
    border.width: keyboardSelected ? 2 : 1
    Accessible.role: Accessible.Button
    Accessible.name: label
    Accessible.onPressAction: if (enabled) control.triggered()

    Text {
      id: actionText
      anchors.centerIn: parent
      width: parent.width - Style.space(8)
      horizontalAlignment: Text.AlignHCenter
      wrapMode: Text.Wrap
      textFormat: Text.PlainText
      text: control.label
      font.family: root.fontFamily
      font.pixelSize: Style.font.caption
      font.bold: control.primary
      color: root.foreground
    }

    MouseArea {
      id: mouse
      anchors.fill: parent
      hoverEnabled: true
      cursorShape: enabled ? Qt.PointingHandCursor : Qt.ArrowCursor
      onClicked: control.triggered()
    }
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
    if (id === "preview") {
      // Act on the displayed state, not the daemon's state when the command runs.
      var action = root.isPickerPreview ? "stop" : "start"
      if (action === "start" && root.configuredTheme === "none" && !root.queuedTheme && !root.savingTheme) return
      root.previewRevision++
      if (action === "stop") {
        root.queuedPreviewStart = false
        root.queuedPreviewStop = true
      } else if (previewProc.busy && previewProc.action === "start" && previewProc.epoch === root.pickerEpoch
          && !root.queuedTheme && !root.savingTheme && !root.queuedPreviewStop) {
        previewProc.revision = root.previewRevision
      } else root.queuedPreviewStart = true
      root.runNextPickerCommand()
    } else if (id === "config") {
      root.openConfigInTerminal()
    } else if (id === "glow") root.toggleGlowTarget()
    else if (id === "sounds") root.toggleSounds()
    else if (id === "llm") root.togglePostProcess()
    else if (id === "asr_mode") root.cycleAsrMode()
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
            root.failPathsResolve("could not run cantrip")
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
    onRunningChanged: {
      if (!running) Qt.callLater(function() { if (!proc.running) proc.finish(-1) })
    }
  }

  ThemeCommand {
    id: catalogProc
    onCompleted: function(code, output, error) { root.applyThemeCatalog(code, output, error) }
  }

  ThemeCommand {
    id: thumbnailProc
    onCompleted: function(code, output, error) { root.finishThumbnail(code, output, error) }
  }

  ThemeCommand {
    id: flavorProc
    onCompleted: function(code, output, error) { root.finishThemeSave(code, output, error) }
  }

  ThemeCommand {
    id: previewProc
    property string action: ""
    property int revision: -1
    property int epoch: -1
    onCompleted: function(code, output, error) {
      var reply = root.parseReply(output)
      var detail = (reply && reply.error) || error || "Could not run cantrip preview."
      if (action !== "start") {
        if (code === 0) {
          root.unobservedPreview = null
          root.acquiredPreview = null
          root.cleanupRequested = false
          root.automaticStopError = ""
          if (action === "stop") {
            // A successful manual stop satisfies repeated presses; a failed one leaves them queued.
            root.queuedPreviewStop = false
            root.previewIntentError = ""
          }
        } else if (action === "conditional-stop") {
          root.automaticStopError = "Could not stop preview automatically. Close the picker to retry.\n" + detail
        } else root.previewIntentError = detail
      } else {
        if (root.pickerVisible && revision === root.previewRevision) root.previewIntentError = code === 0 ? "" : detail
        if (code === 0 && reply && reply.ok && reply.phase === "preview") {
          var snapshot = reply.state || {}
          if (snapshot.preview_owner !== "dev" && !root.previewSeen(snapshot, root.previewState)) root.unobservedPreview = snapshot
          var proof = reply.preview_session
          if (proof && proof.acquired === true && /^[A-Z2-7]{26}$/.test(proof.daemon_id)
              && Number.isSafeInteger(proof.session) && proof.session > 0) {
            root.acquiredPreview = proof
            root.automaticStopError = ""
            // A close during start may precede both the response and state publication.
            root.cleanupRequested = epoch !== root.pickerEpoch
          }
        }
      }
      stateFile.reload()
      root.runNextPickerCommand()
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

  Timer {
    interval: 2000
    // Follow external custom draws with catalog reads only, never a render request.
    running: root.pickerVisible && root.catalogPresented && !root.catalogLoading
      && root.customThemes.some(row => root.thumbnails[row.id]?.status === "pending")
    onTriggered: root.refreshThemeCatalog(true)
  }

  onGlowStyleChanged: if (pickerVisible) Qt.callLater(root.refreshThemeCatalog)

  onPickerVisibleChanged: {
    if (pickerVisible) root.missingImages = ({})
    else {
      root.catalogPresented = false
      root.endPickerPreview()
    }
  }

  onOpenedChanged: {
    if (!opened) return
    if (!root.pathsReady) root.startPathsResolve()
    else {
      stateFile.reload()
      root.probeAsrHealth()
    }
    Qt.callLater(root.refreshThemeCatalog)
    root.keyboardAction = "preview"
    root.cursorActive = false
  }

  ThemeGallery {
    id: gallery
    picker: root
    onVisibleChanged: {
      if (visible) Qt.callLater(root.refreshThemeCatalog)
      else if (root.opened) {
        root.keyboardAction = "more"
        root.cursorActive = true
        if (panel.loadedContent) panel.loadedContent.forceActiveFocus()
        root.endPickerPreview() // The panel stays open, so the picker is still visible.
      }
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
    // The bar shrinks an icon until everything it draws fits, so this only reserves the space and
    // CantripIcon sits on top, where its light can spread.
    iconComponent: Component {
      Rectangle {
        width: button.iconSize
        height: button.iconSize
        color: "transparent"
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

  CantripIcon {
    anchors.centerIn: button
    iconSize: button.iconSize
    scale: button.pressScale ?? 1
    color: root.foreground
    accent: root.accent
    phase: root.phase
    landings: root.landings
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
        var actions = root.keyboardActions
        root.keyboardAction = actions[(root.actionIndex + step + actions.length) % actions.length]
      }
      onActivateRequested: root.chooseFromKeyboard()
      onCloseRequested: root.close()
      onTabRequested: function(direction) { root.switchPanel(direction) }

      Flickable {
        id: panelScroll
        anchors.fill: parent
        contentWidth: width
        contentHeight: col.implicitHeight
        flickableDirection: Flickable.VerticalFlick
        boundsBehavior: Flickable.StopAtBounds
        clip: true
        Controls.ScrollBar.vertical: Controls.ScrollBar {
          policy: panelScroll.contentHeight > panelScroll.height ? Controls.ScrollBar.AlwaysOn : Controls.ScrollBar.AlwaysOff
        }
        function reveal(item) {
          var top = item.mapToItem(col, 0, 0).y
          if (top < contentY) contentY = top
          else if (top + item.height > contentY + height) contentY = top + item.height - height
        }
      }

      Column {
        id: col
        parent: panelScroll.contentItem
        width: panelScroll.width - Style.space(12)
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
              color: root.foreground
              accent: root.accent
              phase: root.phase
              landings: root.landings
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

        // ---------- Dictation and config ----------
        Row {
          width: parent.width
          id: actionRow
          spacing: Style.space(8)
          Repeater {
            model: root.actionRows
            PanelAction {
              required property var modelData
              required property int index
              width: (actionRow.width - actionRow.spacing * (root.actionRows.length - 1)) / root.actionRows.length
              label: modelData.label
              primary: modelData.primary
              keyboardSelected: root.cursorActive && root.actionIndex === index
              onKeyboardSelectedChanged: if (keyboardSelected) panelScroll.reveal(this)
              onTriggered: root.triggerAction(modelData.id)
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

              Rectangle {
                required property var modelData
                readonly property int keyboardIndex: root.telemetryActions.indexOf(modelData.id)
                readonly property bool keyboardSelected: root.cursorActive && keyboardIndex >= 0 && root.actionIndex === root.actionRows.length + keyboardIndex
                width: infoCol.width
                implicitHeight: rowLabel.implicitHeight + Style.space(4)
                radius: Style.cornerRadius
                color: "transparent"
                border.width: keyboardSelected ? 2 : 0
                border.color: root.foreground
                onKeyboardSelectedChanged: if (keyboardSelected) panelScroll.reveal(this)
                Accessible.role: keyboardIndex >= 0 ? Accessible.Button : Accessible.StaticText
                Accessible.name: modelData.k + ": " + modelData.v
                Accessible.onPressAction: if (modelData.clickable) root.triggerAction(modelData.id)

                Text {
                  id: rowLabel
                  anchors.left: parent.left
                  anchors.verticalCenter: parent.verticalCenter
                  textFormat: Text.PlainText
                  text: modelData.k
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                  color: root.foreground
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
                  onClicked: root.triggerAction(modelData.id)
                }
              }
            }
          }
        }

        // ---------- Glow flavor short list ----------
        Column {
          width: parent.width
          spacing: Style.space(6)

          Text {
            text: "GLOW FLAVOR"
            font.family: root.fontFamily
            font.pixelSize: Style.font.bodySmall
            font.bold: true
            color: root.foreground
            Accessible.role: Accessible.Heading
          }

          Text {
            width: parent.width
            text: root.previewHint
            wrapMode: Text.Wrap
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
            color: root.foreground
          }

          Grid {
            width: parent.width
            columns: Math.max(1, Math.min(4, Math.floor((width + spacing) / Math.max(Style.space(75), Style.font.caption * 7))))
            spacing: Style.space(6)
            Repeater {
              model: root.presentedShortThemes
              ThemeChoice {
                required property int index
                picker: root
                compact: true
                keyboardSelected: root.cursorActive && root.actionIndex === root.shortListStart + index
                onKeyboardSelectedChanged: if (keyboardSelected) panelScroll.reveal(this)
                width: (parent.width - parent.spacing * (parent.columns - 1)) / parent.columns
              }
            }
          }

          DiagnosticText {
            color: root.foreground
            text: [root.catalogLoading ? "Loading themes…" : "", root.selectionProgress,
              root.configuredSummary].filter(line => line).join("\n")
          }

          PanelAction {
            width: parent.width
            keyboardSelected: root.cursorActive && root.actionIndex === root.moreActionIndex
            onKeyboardSelectedChanged: if (keyboardSelected) panelScroll.reveal(this)
            onYChanged: if (keyboardSelected) panelScroll.reveal(this)
            label: "More glow themes…"
            enabled: true
            onTriggered: root.openGallery()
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
          DiagnosticText { text: root.themeSaveNotice; color: root.foreground }
          DiagnosticText { text: root.previewCommandError }
          DiagnosticText {
            maximumLineCount: 4
            text: [root.configurationError, root.catalogError, root.runningThemeDiagnostic].filter(msg => msg !== "").join("\n")
          }
        }

        // ---------- Last successful text (click to copy) ----------
        Rectangle {
          visible: root.lastText !== ""
          width: parent.width
          implicitHeight: lastCol.implicitHeight + Style.space(12)
          color: copyArea.containsMouse ? root.hoverFill : root.subtleFill
          readonly property bool keyboardSelected: root.cursorActive && root.actionIndex === root.moreActionIndex + 1
          border.color: keyboardSelected ? root.foreground : root.subtleBorder
          border.width: keyboardSelected ? 2 : 1
          onKeyboardSelectedChanged: if (keyboardSelected) panelScroll.reveal(this)
          radius: Style.cornerRadius
          Accessible.role: Accessible.Button
          Accessible.name: "Copy last successful text"
          Accessible.onPressAction: root.copyLastText()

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

      }
    }
  }
}
