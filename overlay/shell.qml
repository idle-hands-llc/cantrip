import QtQuick
import Quickshell
import Quickshell.Wayland
import Quickshell.Io

ShellRoot {
  id: root

  readonly property string homeDir: Quickshell.env("HOME") || ""
  readonly property string cliBin: {
    const state = Quickshell.env("XDG_STATE_HOME") || ""
    return (state.startsWith("/") ? state : homeDir + "/.local/state") + "/cantrip/cli"
  }
  readonly property string themeColorsPath: homeDir + "/.local/state/omarchy/current/theme/colors.toml"
  property string socketPath: ""
  property string pendingSocketPath: ""
  property string shaderCacheDir: ""
  property string shaderCacheId: ""
  property var pendingShaderCache: null
  property bool pathsResolveExited: false
  property int pathsResolveCode: -1
  property bool pathsStdoutDone: false
  property bool pathsResolveSettled: false
  property int pathsRetryDelayMs: 2000

  function startPathsResolve() {
    if (root.socketPath !== "" || pathsResolver.running) return
    root.pendingSocketPath = ""
    root.pendingShaderCache = null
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
    if (root.pathsResolveCode === 0 && root.pendingSocketPath !== "") {
      root.shaderCacheDir = root.pendingShaderCache ? root.pendingShaderCache.dir : ""
      root.shaderCacheId = root.pendingShaderCache ? root.pendingShaderCache.id : ""
      root.socketPath = root.pendingSocketPath
      root.pathsRetryDelayMs = 2000
      pathsRetryTimer.stop()
    } else {
      root.schedulePathsRetry()
    }
  }

  function schedulePathsRetry() {
    root.socketPath = ""
    pathsRetryTimer.interval = root.pathsRetryDelayMs
    root.pathsRetryDelayMs = Math.min(30000, root.pathsRetryDelayMs * 2)
    pathsRetryTimer.restart()
  }

  // Resolve and validate the overlay socket path via `cantrip paths --json` so QML shares
  // Go's exact runtime-dir validation and stays inactive on an unsafe runtime directory.
  Process {
    id: pathsResolver
    running: true
    command: [root.cliBin, "paths", "--json"]
    stdout: StdioCollector {
      waitForEnd: true
      onStreamFinished: {
        try {
          var data = JSON.parse(String(text || "{}"))
          if (typeof data.overlay_sock === "string" && data.overlay_sock !== "") {
            root.pendingSocketPath = data.overlay_sock
          } else {
            root.pendingSocketPath = ""
          }
          if (typeof data.themes_cache_dir === "string" && data.themes_cache_dir.startsWith("/")
              && typeof data.themes_cache_id === "string" && /^[a-f0-9]{64}$/.test(data.themes_cache_id)) {
            root.pendingShaderCache = { dir: data.themes_cache_dir, id: data.themes_cache_id }
          }
        } catch (e) {
          root.pendingSocketPath = ""
        }
        root.pathsStdoutDone = true
        root.finalizePathsResolve()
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
            root.schedulePathsRetry()
          }
        })
      }
    }
  }

  Timer {
    id: pathsRetryTimer
    interval: 2000
    repeat: false
    onTriggered: root.startPathsResolve()
  }

  readonly property var styleIds: ({
    "horizon": 0.0,
    "tally": 1.0,
    "viewfinder": 2.0,
    "console": 3.0,
    "scope": 4.0,
    "northern": 5.0,
    "tide": 6.0,
    "sparks": 7.0,
    "orbit": 8.0,
    "prism": 9.0,
    "opal": 10.0,
    "notch": 11.0,
    "lissajous": 12.0,
    "orb": 13.0,
    "spectra": 14.0,
    "halftone": 15.0,
    "tesla": 16.0
  })

  property var shaderRequest: null
  property var fadingShaderSession: null
  property double shaderRevision: 0
  property double nextConnectionId: 0
  property var checkingShader: null
  property var checkedShader: null
  property var failedShader: null
  // Qt caches successfully reflected shader metadata by URL. A second ShaderEffect
  // using that URL can skip preparation without emitting a Compiled status.
  readonly property var loadedShaders: new Set()

  function reportShaderFailure(request, reason) {
    if (root.shaderRequest !== request || root.failedShader === request) return
    console.warn("cantrip: theme " + request.style + ": " + reason + "; run cantrip theme check " + request.style)
    root.failedShader = request
  }

  function setShaderRequest(msg, session, connectionId) {
    root.fadingShaderSession = msg.state === "idle" && msg.instant !== true && root.smoothOpacity > 0.0
      ? { connectionId: connectionId, session: session } : null
    var style = typeof msg.style === "string" ? msg.style : ""
    var builtin = Object.prototype.hasOwnProperty.call(root.styleIds, style)
    if (builtin) root.targetStyle = root.styleIds[style]
    else if (style !== "") root.targetStyle = 0.0
    if (msg.state === "idle" || builtin || !style.startsWith("custom/") || !msg.shader) {
      root.shaderRequest = null
      root.checkedShader = null
      root.failedShader = null
      return
    }
    var dev = msg.preview === "dev" && session > 0
    var leaf = typeof msg.shader === "string" ? msg.shader : ""
    var cacheMatches = root.shaderCacheId !== "" && msg.shader_cache === root.shaderCacheId
    var current = root.shaderRequest
    if (current && current.style === style && current.leaf === leaf && current.cacheMatches === cacheMatches
        && current.connectionId === connectionId && current.session === session && current.dev === dev) return
    var url = ""
    if (/^[a-z0-9][a-z0-9-]{0,31}\.[a-f0-9]{64}\.qsb$/.test(leaf) && leaf.split(".")[0] === style.slice(7)
        && cacheMatches) {
      var path = root.shaderCacheDir + "/" + leaf
      url = "file://" + path.split("/").map(encodeURIComponent).join("/")
    }
    var request = { revision: ++root.shaderRevision, style: style, leaf: leaf, cacheMatches: cacheMatches,
                    connectionId: connectionId, session: session, dev: dev, url: url }
    root.shaderRequest = request
    root.checkedShader = null
    root.failedShader = null
    if (url === "") {
      root.reportShaderFailure(request, cacheMatches ? "invalid QSB leaf" : "shader cache does not match cantrip paths --json")
      return
    }
    root.checkShader()
  }

  function checkShader() {
    if (root.checkingShader || !root.shaderRequest || root.shaderRequest.url === ""
        || root.checkedShader === root.shaderRequest || root.failedShader === root.shaderRequest) return
    root.checkingShader = root.shaderRequest
    shaderCheck.command = ["timeout", "3s", "/bin/sh", "-ec", shaderCheck.validate,
                           "cantrip-shader", root.shaderCacheDir, root.shaderRequest.leaf]
    shaderCheck.running = true
  }

  function finishShaderCheck(ok) {
    var request = root.checkingShader
    root.checkingShader = null
    if (request === root.shaderRequest) {
      if (ok) root.checkedShader = request
      else root.reportShaderFailure(request, "missing or unsafe cache artifact " + request.leaf)
    }
    Qt.callLater(root.checkShader)
  }

  Process {
    id: shaderCheck
    // The service shares the Go store's private cache. Reject noncanonical roots,
    // symlink leaves, nonregular files, and alternative Qt file-selector directories.
    // The path and leaf are argv, never shell source. The renderer never writes the cache.
    readonly property string validate: '\n      uid=$(id -u)\n      [ "$(realpath -e -- "$1")" = "$1" ]\n      [ "$(stat -c "%u:%a:%F" -- "$1")" = "$uid:700:directory" ]\n      for selector in "$1"/+*/; do [ ! -d "$selector" ] || exit 1; done\n      file=$1/$2\n      [ "$(stat -c "%u:%a:%F" -- "$file")" = "$uid:600:regular file" ]\n      [ "$(stat -c %s -- "$file")" -le 4194304 ]\n    '
    environment: ({ LC_ALL: "C" })
    onExited: function(code) { root.finishShaderCheck(code === 0) }
    onRunningChanged: {
      if (!running && root.checkingShader) root.finishShaderCheck(false)
    }
  }

  // Live Omarchy theme palette (reloaded automatically when colors.toml changes)
  property color themeAccent: "#ff9f0a"
  property color themeSecondary: "#ff6a3d"
  property color themeHighlight: "#ffd8a8"
  property color themeWarm: "#ff5f4a"
  property real themeIsLight: 0.0

  property string stateName: "idle"        // "idle" | "listening"
  property string targetMonitor: ""
  property real targetLevel: 0.0
  property real targetOpacity: stateName === "idle" ? 0.0 : 1.0
  property real targetRadius: 0.0
  property real targetStyle: 0.0

  property vector4d targetBands: Qt.vector4d(0, 0, 0, 0)
  property vector4d smoothBands: Qt.vector4d(0, 0, 0, 0)

  property vector4d targetRect: Qt.vector4d(0, 0, 0, 0)
  property vector4d smoothRect: Qt.vector4d(0, 0, 0, 0)
  property bool rectInitialized: false

  property real animTime: 0.0
  property real flowPhase: 0.0
  property real smoothLevel: 0.0
  property real holdLevel: 0.0 // level with a fast attack and slow release
  property real fastLevel: 0.0
  property real slowLevel: 0.0
  property real onsetLevel: 0.0
  property real smoothOpacity: 0.0

  property var targetWave: new Array(32).fill(0)
  property var smoothWave: new Array(32).fill(0)
  property vector4d wave0: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave1: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave2: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave3: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave4: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave5: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave6: Qt.vector4d(0, 0, 0, 0)
  property vector4d wave7: Qt.vector4d(0, 0, 0, 0)

  function clearWave() {
    root.targetWave = new Array(32).fill(0)
    root.smoothWave = new Array(32).fill(0)
    root.wave0 = Qt.vector4d(0, 0, 0, 0)
    root.wave1 = Qt.vector4d(0, 0, 0, 0)
    root.wave2 = Qt.vector4d(0, 0, 0, 0)
    root.wave3 = Qt.vector4d(0, 0, 0, 0)
    root.wave4 = Qt.vector4d(0, 0, 0, 0)
    root.wave5 = Qt.vector4d(0, 0, 0, 0)
    root.wave6 = Qt.vector4d(0, 0, 0, 0)
    root.wave7 = Qt.vector4d(0, 0, 0, 0)
  }

  function hexLuminance(hex) {
    var m = String(hex || "").match(/^#([0-9a-fA-F]{6})$/)
    if (!m) return 0.0
    var n = parseInt(m[1], 16)
    var r = ((n >> 16) & 255) / 255.0
    var g = ((n >> 8) & 255) / 255.0
    var b = (n & 255) / 255.0
    return 0.2126 * r + 0.7152 * g + 0.0722 * b
  }

  readonly property bool animating: smoothOpacity > 0.002 || targetOpacity > 0.0

  function hexToHue(hex) {
    var m = String(hex || "").match(/^#([0-9a-fA-F]{6})$/)
    if (!m) return -1
    var n = parseInt(m[1], 16)
    var r = ((n >> 16) & 255) / 255.0
    var g = ((n >> 8) & 255) / 255.0
    var b = (n & 255) / 255.0
    var max = Math.max(r, g, b), min = Math.min(r, g, b)
    var d = max - min
    if (d < 0.05) return -1
    var h = 0
    if (max === r) h = ((g - b) / d) % 6
    else if (max === g) h = (b - r) / d + 2
    else h = (r - g) / d + 4
    h = h * 60
    if (h < 0) h += 360
    return h
  }

  function hueDist(a, b) {
    if (a < 0 || b < 0) return 999
    var d = Math.abs(a - b)
    return d > 180 ? 360 - d : d
  }

  function loadThemeColors(raw) {
    var map = {}
    var lines = String(raw || "").split("\n")
    for (var i = 0; i < lines.length; i++) {
      var m = lines[i].match(/^\s*([a-zA-Z0-9_]+)\s*=\s*"(#[0-9a-fA-F]{6})"/)
      if (m) map[m[1]] = m[2]
    }
    var accent = map["accent"] || map["blue"] || map["orange"] || "#ff9f0a"
    var accentHue = hexToHue(accent)

    // Pick the most harmonious distinct companion from the theme's own colors
    var candidates = [
      map["orange"], map["magenta"], map["cyan"], map["blue"],
      map["yellow"], map["green"], map["red"]
    ]
    var bestSecondary = map["orange"] || map["magenta"] || map["cyan"] || accent
    var bestScore = 9999
    for (var j = 0; j < candidates.length; j++) {
      var c = candidates[j]
      if (!c || c.toLowerCase() === accent.toLowerCase()) continue
      var dist = hueDist(accentHue, hexToHue(c))
      // Sweet spot: ~35 degrees away on the color wheel (analogous, never clashing rainbow)
      var score = Math.abs(dist - 35.0)
      if (dist < 10.0) score += 80.0
      if (score < bestScore) {
        bestScore = score
        bestSecondary = c
      }
    }

    // Highlight: bright analogous tint from the theme
    var isWarm = accentHue >= 0 && (accentHue < 75 || accentHue > 300)
    var highlight = isWarm
      ? (map["bright_yellow"] || map["yellow"] || map["bright_foreground"] || map["foreground"] || "#ffd8a8")
      : (map["bright_cyan"] || map["cyan"] || map["bright_blue"] || map["bright_foreground"] || "#cdeefa")

    var warm = map["orange"] || map["red"] || map["bright_red"] || accent

    root.themeAccent = accent
    root.themeSecondary = bestSecondary
    root.themeHighlight = highlight
    root.themeWarm = warm
    root.themeIsLight = map["background"] && hexLuminance(map["background"]) > 0.55 ? 1.0 : 0.0
  }

  FileView {
    id: themeFile
    path: root.themeColorsPath
    watchChanges: true
    onLoaded: root.loadThemeColors(text())
    onFileChanged: reload()
  }

  function applyMessage(raw, peer) {
    var line = String(raw || "").trim()
    if (line.length === 0) return
    try {
      var msg = JSON.parse(line)
      if (!msg || (msg.state !== "idle" && msg.state !== "listening")) return
      var session = Number.isSafeInteger(msg.session) && msg.session > 0 ? msg.session : 0
      if (session > 0) {
        // A daemon restart can reset its generation. Order only within one connection.
        if (session < peer.session || (session === peer.session && peer.sessionIdle && msg.state !== "idle")) return
        peer.session = session
        peer.sessionIdle = msg.state === "idle"
      }
      var prevState = root.stateName
      root.setShaderRequest(msg, session, peer.connectionId)
      if (msg.state === "listening") {
        if (prevState === "idle") {
          themeFile.reload()
          root.holdLevel = 0.0
          root.onsetLevel = 0.0
          root.fastLevel = 0.0
          root.slowLevel = 0.0
          root.clearWave()
        }
        root.stateName = "listening"
      } else {
        root.stateName = "idle"
        root.targetLevel = 0.0
        root.targetBands = Qt.vector4d(0, 0, 0, 0)
        watchdog.stop()
        if (msg.instant === true) {
          root.smoothOpacity = 0.0
          root.smoothLevel = 0.0
          root.holdLevel = 0.0
          root.fastLevel = 0.0
          root.slowLevel = 0.0
          root.onsetLevel = 0.0
          root.smoothBands = Qt.vector4d(0, 0, 0, 0)
          root.clearWave()
          root.rectInitialized = false
        } else {
          root.targetWave = new Array(32).fill(0)
        }
      }
      if (typeof msg.level === "number" && isFinite(msg.level) && root.stateName === "listening") {
        root.targetLevel = Math.max(0.0, Math.min(1.0, msg.level))
      }
      if (Array.isArray(msg.bands) && msg.bands.length === 4 && root.stateName === "listening") {
        root.targetBands = Qt.vector4d(
          Math.max(0.0, Math.min(1.0, Number(msg.bands[0]) || 0)),
          Math.max(0.0, Math.min(1.0, Number(msg.bands[1]) || 0)),
          Math.max(0.0, Math.min(1.0, Number(msg.bands[2]) || 0)),
          Math.max(0.0, Math.min(1.0, Number(msg.bands[3]) || 0))
        )
      }
      if (Array.isArray(msg.wave) && msg.wave.length >= 32 && root.stateName === "listening") {
        var nextWave = new Array(32)
        for (var wi = 0; wi < 32; wi++) {
          var v = Number(msg.wave[wi]) || 0
          nextWave[wi] = Math.max(-1.0, Math.min(1.0, v))
        }
        root.targetWave = nextWave
      }
      if (typeof msg.monitor === "string") {
        root.targetMonitor = msg.monitor
      }
      if (typeof msg.radius === "number" && isFinite(msg.radius)) {
        root.targetRadius = Math.max(0.0, msg.radius)
      }
      if (Array.isArray(msg.rect) && msg.rect.length === 4) {
        var r = Qt.vector4d(Number(msg.rect[0]) || 0, Number(msg.rect[1]) || 0,
                            Number(msg.rect[2]) || 0, Number(msg.rect[3]) || 0)
        root.targetRect = r
        if (!root.rectInitialized || prevState === "idle") {
          root.smoothRect = r
          root.rectInitialized = true
        }
      } else if (msg.rect === null) {
        root.targetRect = Qt.vector4d(0, 0, 0, 0)
        root.smoothRect = Qt.vector4d(0, 0, 0, 0)
        root.rectInitialized = false
      }
      if (root.stateName === "listening") {
        watchdog.restart()
      }
    } catch (e) {
      // Ignore malformed lines
    }
  }

  Timer {
    id: watchdog
    interval: 60000
    repeat: false
    onTriggered: {
      root.setShaderRequest({ state: "idle", instant: true }, 0, 0)
      root.stateName = "idle"
      root.targetLevel = 0.0
      root.smoothOpacity = 0.0
    }
  }

  SocketServer {
    id: server
    active: root.socketPath !== ""
    path: root.socketPath

    handler: Socket {
      id: conn
      property double connectionId: 0
      property double session: 0
      property bool sessionIdle: false
      Component.onCompleted: connectionId = ++root.nextConnectionId
      parser: SplitParser {
        onRead: function(line) {
          root.applyMessage(line, conn)
        }
      }
    }
  }

  FrameAnimation {
    running: root.animating
    onTriggered: {
      var dt = Math.min(frameTime, 0.05)
      root.animTime += dt

      var levelRate = root.targetLevel > root.smoothLevel ? 24.0 : 10.0
      root.smoothLevel += (root.targetLevel - root.smoothLevel) * Math.min(1.0, dt * levelRate)
      root.holdLevel += (root.smoothLevel - root.holdLevel) * Math.min(1.0, dt * (root.smoothLevel > root.holdLevel ? 22.0 : 2.2))

      // Syllable transient / onset punch + energy-accelerated continuous flow phase
      root.fastLevel += (root.targetLevel - root.fastLevel) * Math.min(1.0, dt * 36.0)
      root.slowLevel += (root.targetLevel - root.slowLevel) * Math.min(1.0, dt * 5.0)
      var rawOnset = Math.min(1.0, Math.max(0.0, (root.fastLevel - root.slowLevel) * 2.8))
      root.onsetLevel += (rawOnset - root.onsetLevel) * Math.min(1.0, dt * (rawOnset > root.onsetLevel ? 40.0 : 11.0))
      root.flowPhase += dt * (0.42 + 2.65 * root.smoothLevel + 1.4 * root.onsetLevel)

      // Smooth each vocal frequency band independently (fast attack, liquid release)
      function lerpBand(cur, tgt) {
        var rate = tgt > cur ? 28.0 : 11.0
        return cur + (tgt - cur) * Math.min(1.0, dt * rate)
      }
      root.smoothBands = Qt.vector4d(
        lerpBand(root.smoothBands.x, root.targetBands.x),
        lerpBand(root.smoothBands.y, root.targetBands.y),
        lerpBand(root.smoothBands.z, root.targetBands.z),
        lerpBand(root.smoothBands.w, root.targetBands.w)
      )

      var wk = Math.min(1.0, dt * 34.0)
      var sw = root.smoothWave
      var tw = root.targetWave
      for (var wi = 0; wi < 32; wi++) {
        sw[wi] += (tw[wi] - sw[wi]) * wk
      }
      root.wave0 = Qt.vector4d(sw[0],  sw[1],  sw[2],  sw[3])
      root.wave1 = Qt.vector4d(sw[4],  sw[5],  sw[6],  sw[7])
      root.wave2 = Qt.vector4d(sw[8],  sw[9],  sw[10], sw[11])
      root.wave3 = Qt.vector4d(sw[12], sw[13], sw[14], sw[15])
      root.wave4 = Qt.vector4d(sw[16], sw[17], sw[18], sw[19])
      root.wave5 = Qt.vector4d(sw[20], sw[21], sw[22], sw[23])
      root.wave6 = Qt.vector4d(sw[24], sw[25], sw[26], sw[27])
      root.wave7 = Qt.vector4d(sw[28], sw[29], sw[30], sw[31])

      var opRate = root.targetOpacity > root.smoothOpacity ? 18.0 : 28.0
      root.smoothOpacity += (root.targetOpacity - root.smoothOpacity) * Math.min(1.0, dt * opRate)
      if (root.targetOpacity === 0.0 && root.smoothOpacity <= 0.002) {
        root.smoothOpacity = 0.0
        root.fadingShaderSession = null
        root.rectInitialized = false
      }

      var rk = Math.min(1.0, dt * 16.0)
      root.smoothRect = Qt.vector4d(
        root.smoothRect.x + (root.targetRect.x - root.smoothRect.x) * rk,
        root.smoothRect.y + (root.targetRect.y - root.smoothRect.y) * rk,
        root.smoothRect.z + (root.targetRect.z - root.smoothRect.z) * rk,
        root.smoothRect.w + (root.targetRect.w - root.smoothRect.w) * rk
      )
    }
  }

  component GlowEffect: ShaderEffect {
    anchors.fill: parent
    opacity: root.smoothOpacity

    property real u_time: root.animTime
    property real u_level: root.smoothLevel
    property real u_radius: root.targetRadius
    property real u_style: root.targetStyle
    property vector2d u_resolution: Qt.vector2d(width, height)
    property vector4d u_rect: root.smoothRect
    property color u_accent: root.themeAccent
    property color u_secondary: root.themeSecondary
    property color u_highlight: root.themeHighlight
    property color u_warm: root.themeWarm
    property vector4d u_bands: root.smoothBands
    property vector4d u_extra: Qt.vector4d(root.holdLevel, root.themeIsLight, root.onsetLevel, root.flowPhase)
    property vector4d u_w0: root.wave0
    property vector4d u_w1: root.wave1
    property vector4d u_w2: root.wave2
    property vector4d u_w3: root.wave3
    property vector4d u_w4: root.wave4
    property vector4d u_w5: root.wave5
    property vector4d u_w6: root.wave6
    property vector4d u_w7: root.wave7
  }

  Variants {
    model: Quickshell.screens

    PanelWindow {
      required property var modelData
      readonly property bool matchesMonitor: root.targetMonitor === "" || root.targetMonitor === "*" || modelData.name === root.targetMonitor

      screen: modelData
      visible: root.animating && matchesMonitor
      color: "transparent"
      mask: Region {}
      anchors { top: true; bottom: true; left: true; right: true }
      exclusionMode: ExclusionMode.Ignore
      WlrLayershell.layer: WlrLayer.Overlay
      WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
      WlrLayershell.namespace: "cantrip-overlay"

      Item {
        id: effects
        anchors.fill: parent
        property var working: null
        property var candidate: null

        function syncShader() {
          var request = root.shaderRequest
          if (candidate && (!request || candidate.request.revision !== request.revision || root.failedShader === request)) {
            candidate.destroy()
            candidate = null
          }
          var fade = root.fadingShaderSession
          if (working && (request ? working.request.style !== request.style
                          || working.request.connectionId !== request.connectionId
                          || working.request.session !== request.session || working.request.dev !== request.dev
                          || (root.failedShader === request && !request.dev)
                          : !fade || working.request.connectionId !== fade.connectionId || working.request.session !== fade.session)) {
            working.destroy()
            working = null
          }
          if (!candidate && request && root.checkedShader === request && root.failedShader !== request
              && (!working || working.request.revision !== request.revision)) {
            candidate = customEffect.createObject(effects, { request: request })
            Qt.callLater(effects.finishCandidate)
          }
        }

        function finishCandidate() {
          var next = candidate
          var request = root.shaderRequest
          if (!next || !request || next.request.revision !== request.revision) return
          if (next.status === ShaderEffect.Error) {
            candidate = null
            next.destroy()
            root.reportShaderFailure(request, "Qt rejected QSB " + request.leaf)
          } else if (next.status === ShaderEffect.Compiled || root.loadedShaders.has(next.request.url)) {
            if (!root.loadedShaders.has(next.request.url)) {
              root.loadedShaders.add(next.request.url)
              console.info("cantrip: theme " + next.request.style + " loaded QSB " + next.request.leaf + " (not GPU validation)")
            }
            if (working) working.destroy()
            working = next
            candidate = null
          }
        }

        Component.onCompleted: syncShader()

        Connections {
          target: root
          function onShaderRequestChanged() { effects.syncShader() }
          function onFadingShaderSessionChanged() { effects.syncShader() }
          function onCheckedShaderChanged() { effects.syncShader() }
          function onFailedShaderChanged() { effects.syncShader() }
        }

        GlowEffect {
          visible: effects.working === null
          fragmentShader: Qt.resolvedUrl("edge-glow.frag.qsb")
        }

        Component {
          id: customEffect
          GlowEffect {
            id: custom
            required property var request
            visible: effects.working === custom
            fragmentShader: request.url
            onStatusChanged: Qt.callLater(effects.finishCandidate)
          }
        }
      }
    }
  }
}
