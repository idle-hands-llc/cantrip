# Using and maintaining Cantrip

For the first run, start with the [quick start](../README.md).

## Visualizations

Horizon (`horizon`) is the default. The 17 style IDs are `horizon`, `orbit`, `prism`, `opal`, `notch`, `scope`, `lissajous`, `orb`, `spectra`, `sparks`, `northern` (Northern Lights), `tide`, `halftone`, `tesla`, `tally`, `viewfinder`, and `console`. Choose **None**, or set `none`, to dictate without a glow; sounds and the menu bar icon still show when Cantrip is listening.

The Omarchy panel and Mac menu show seven flavors, your saved choices and then built-ins, followed by **None**. A choice that is not listed yet, such as one from the gallery, joins at the front. Choosing a listed flavor does not reorder them. The current choice is always listed if it is available. **More…** on Mac or **More glow themes…** on Omarchy opens a separate, scrollable gallery with **Built-in** and **Custom** sections. You can dismiss the menu or panel and keep the gallery open.

Choosing a flavor saves it and can start live preview, which uses the microphone but does not transcribe or save the preview. Closing the gallery, or the last open picker, stops only a live preview started from a picker, not an independent CLI or development preview. On plain Hyprland the CLI is enough:

```bash
cantrip config set glow_style northern
cantrip preview start
# Speak to see the glow react, then turn preview off.
cantrip preview stop
```

For a timed visualization-only check on Linux, with the overlay running and Cantrip idle, use `cantrip demo --seconds 5 --target monitor --style northern`. On a normal install these commands use your live microphone. Set `glow_target` to `window` or `monitor` to change the glow's placement; this does not change which window can receive text.

### Custom themes on Linux and macOS

Use the installed `cantrip` CLI; authoring does not need a source checkout. On Linux, install Qt 6 Shader Tools (`qt6-shadertools`) for `qsb`; set `CANTRIP_QSB` to the executable if it isn't found. On macOS, install `glslangValidator` and `spirv-cross` only if using custom themes (for example, `brew install glslang spirv-cross`); built-in styles and normal setup don't need them.

```sh
cantrip theme list                  # or: cantrip theme list --json
cantrip theme path                  # print the source directory and refresh the author kit
cantrip theme fork horizon my-glow   # or: cantrip theme new my-glow
# Edit my-glow.frag in the source directory.
cantrip theme check my-glow
cantrip theme render custom/my-glow --out frame.png
# Inspect frame.png, then optionally preview edits:
cantrip theme dev my-glow --sim --target monitor
# Press Ctrl-C to end preview, then save the choice:
cantrip config set glow_style custom/my-glow
```

`cantrip theme spec` prints the [v1 fragment guide](../internal/themes/spec.md) offline: one local GLSL `vec4 render(Shape s)` returning straight RGBA, with documented fields and helpers but no custom uniforms, includes or native entry points. Use only code you trust; shaders are not sandboxed at draw time. `fork` also accepts an explicit custom ID such as `custom/my-glow`; a fork of Notch copies the artwork, not Mac cutout avoidance. `check` accepts a bare slug, a custom ID or an explicit local `.frag` path, and does not select the theme. Pass the real path to a regular `.frag` file; neither the file nor its parent directories may be symlinks.

`theme render` takes a built-in ID or `custom/<slug>` and writes one transparent 1440×270 PNG: three 480×270 views from left to right at quiet, conversational and loud levels. Choose a fresh output path; existing files and symlinks are left alone. Rendering uses synthetic input, not a microphone or daemon, opens no window and does not select the theme. Linux needs a shader-capable OpenGL backend; see [overlay diagnostics](../overlay/README.md).

Built-in thumbnails fill in automatically. In the gallery, **Render custom thumbnails** runs local GPU code for the displayed revisions without selecting them. Use it only for sources you trust. An explicit `theme render` or selection can also supply a still for that revision. An edit needs a new explicit action for its thumbnail, not for ordinary live use of a selected theme. You can select a theme without a still.

**Check failed** means Cantrip couldn't read, compile, translate or draw that source. Fix the source or follow the diagnostic and try again. **Renderer unavailable** (or **No renderer** on a compact tile) means it couldn't attempt or finish the draw, for example because a required tool or graphics backend is missing. Restore the dependency and retry; that status is not a verdict on the shader. **Running session** diagnostics describe the live session, not necessarily the file you see now.

`theme dev` watches saves only during that preview. It needs a running daemon and overlay. `--sim` repeats synthetic speech data without the microphone or recognition; omit it for live microphone input. Dictation or disconnect ends development preview; closing an ordinary picker does not. For custom styles use `theme dev` rather than `demo`.

`cantrip paths --json` reports the source root (`themes_dir`: `CANTRIP_THEMES_DIR`, otherwise `$XDG_CONFIG_HOME/cantrip/themes` or `~/.config/cantrip/themes`) and separate derived cache (`themes_cache_dir`: `$XDG_CACHE_HOME/cantrip/themes` or `~/.cache/cantrip/themes`). Drop regular top-level `<slug>.frag` files in `themes_dir` (the source directory printed by `cantrip theme path`) and reopen the picker; slugs are 1–32 lowercase letters, digits or hyphens and start with a letter or digit. The generated `cantrip/` subfolder contains `AGENTS.md`, `spec.md` and `builtin/*.frag`. Normal daemon startup and `theme path`, `new` and `fork` refresh these managed files. The examples are not selectable custom themes; edit a top-level copy instead. Cantrip leaves your custom sources, top-level `README.md` and unrelated files alone. If a kit entry conflicts, move it aside and run `cantrip theme path` again. Updates and uninstall do not remove the theme directories. Back up your sources, not the rebuildable cache. For a root mismatch, compare paths in the CLI and actual app/service environments. A terminal-only override doesn't change a running service, and the Mac app doesn't import login-shell `CANTRIP_*` overrides.

`theme check` and `config set` validate the local compilation or translation path, not GPU rendering. A failed preparation leaves the saved choice unchanged. A successfully prepared choice can be saved while the overlay is offline; if reload then fails, the CLI reports that it was saved but not reloaded. `cantrip status --json --no-health` separates configured `state.glow_style`, the overlay request `state.requested_style`, and `state.theme_error` when present. None confirms what drew. A missing or broken theme doesn't block dictation: regular sessions can fall back to Horizon without changing TOML, and a bad source edit can keep the last working development preview. Run `cantrip theme check <id>` to diagnose it.

- **Linux:** Check `journalctl --user -u cantrip-overlay.service` for the style and QSB diagnostics. **Known limitation:** if Qt loads a compiled shader but the graphics backend rejects it afterward, the glow stays blank until you select another theme or save a valid edit during development preview. Look for the Qt backend error and the preceding QSB load line with the style ID in the same journal.
- **Mac:** Check Console for subsystem `dev.idlehands.cantrip`, category `themes`. An ordinary native rejection falls back to Horizon; during development a failed swap can keep the previous loaded pipeline. Fix the shader or choose `horizon`.

## Recognition and cleanup

Open the configuration with `cantrip config` (validates and reloads after editing). Edits saved in any other editor apply within a few seconds, including a new `hotkey`. An edit that doesn't load leaves the running settings in place, and Cantrip shows a notification with the error. The default is `~/.config/cantrip/config.toml`; `cantrip paths --json` reports the CLI's current paths. See [the example TOML](../config.example.toml) for keys and defaults; it is a reference, not a replacement for the local-only setup file.

**Before using a network endpoint** for recognition or cleanup, use a trusted `https://` URL. Cantrip does not enforce TLS. Plain `http://` can expose audio, text and API keys to others on the network. Bundled recognition is different: Linux uses loopback HTTP and Mac uses a local app socket.

- **Linux bundled route:** `cantrip-asr.service` serves the bundled loopback recognizer. Cantrip checks that the listener belongs to your effective user or root. A loopback service that fails the owner check is not a trusted local route. To use a different service deliberately, configure it as a remote endpoint rather than bypassing the check.
- **Mac bundled route:** Only the **resolved local target** at exactly `http://127.0.0.1:8786/v1/audio/transcriptions` uses the app's validated host socket for recognition and readiness. Without the host there is no TCP fallback for that local target. The same URL on a remote route uses loopback HTTP, not the socket. Non-default local endpoints use HTTP(S) too. The bundled Mac recognizer does not take a `language` override; HTTP(S) routes send the configured language hint when present, but their servers may not honor it.
- **Remote and auto:** For remote-only use, configure an OpenAI-compatible `remote_endpoint` and `remote_model` under `[asr]` and set `mode = "remote"`. Set credentials only if required, preferably via `remote_api_key_env`. On Linux `cantrip setup` preserves existing recognition settings and skips preparing the bundled recognizer when it isn't the configured setup route. If `asr.remote_endpoint` is missing or blank, the old top-level `endpoint` still supplies the remote target. Omitting `asr.mode` means `auto`, which attempts the preferred configured route first (Mac prefers local and Linux prefers remote if `asr.prefer` is omitted). A recognition request error, including a per-request timeout, can send the whole take to the alternate route, starting from the first piece. Caller cancellation or an expired caller deadline does **not** fail over. Routing is chosen at Stop or from today's validated settings for retry; changes do not redirect recognition already in flight.
- **Optional text cleanup:** `[postprocess] enabled = true` may send text to the configured endpoint even if audio never went remote. Cantrip uses one request per eligible result, including retries, with no benchmarks, hedging, redirect following or backup model. It takes the first nonblank entry in the old `models` list, otherwise `model`; empty/remove that list to switch to `model`. Old `hedge_ms` and `bench_interval_min` are ignored; `cantrip bench` is gone. Supported formats are Messages, Responses and Chat Completions. An offline service can take up to `timeout_sec` to fail. If the service can't be reached, times out, or returns a server, rate-limit or login error, later dictations and retries skip cleanup instead of waiting, and `cantrip status` shows it as degraded. Every 30 seconds Cantrip then asks whether the server answers, without your API key. If it does, Cantrip sends one small cleanup request with fixed test text, never a dictation, which your provider may bill. Cleanup resumes when that request succeeds. Cantrip sends no checks while cleanup is working or off. On failure, blank output or an explicit incomplete/token-limit result, Cantrip uses the **entire raw transcript**. A model can still omit or invent words without reporting a cutoff.
- **Older output limits:** The requested allowance is the smaller of `max_tokens` and the larger of 512 or the transcript's UTF-8 byte count plus 128. Omitted or nonpositive `max_tokens` defaults to 4096. An explicit old `max_tokens = 512` still caps requests at 512. Remove it for the default or raise it yourself; more output can take longer and cost more. Check long dictations for missing endings even with a higher limit.

### Long dictations

`[asr] chunk_seconds` sets the maximum audio per recognition request on every route, including bundled Mac recognition. It defaults to 60 without rewriting existing configs and accepts whole seconds from 10 to 300. Try `cantrip config set asr.chunk_seconds 30` on a memory-constrained recognizer. Shorter pieces can reduce peak memory use but add round trips; no setting guarantees a recognizer has enough memory. Cantrip uses the Stop or Retry setting for the entire attempt, including any fallback.

Takes within the limit are sent unchanged. For longer takes Cantrip searches the last six seconds of each allowed window for a quiet pause, keeping split pieces at least five seconds long. It cuts near the quietest eligible point if there is no suitable pause. Splitting never drops or overlaps samples, but words near a cut may be misrecognized. Requests run one at a time in chronological order; the reported ASR latency covers the whole attempt, including all pieces and any fallback, and can span multiple per-request timeouts.

A successful blank response, such as for a pause, just contributes no words. Cantrip joins the nonblank parts of one successful route before cleanup or delivery; if all parts are blank, the original stays available for retry. A request error (for example HTTP 500 or an invalid response) discards that route's text. If auto mode has an alternate route, it recognizes the entire take from the beginning; Cantrip never combines text from different routes or delivers a partial transcript.

### Verify the running daemon's route

For bundled local recognition with cleanup off, set `mode = "local"` in `[asr]`, keep the bundled `local_endpoint` (the default URL above), and set `enabled = false` in `[postprocess]`. These are the defaults for a fresh setup. This keeps dictation and retry audio and transcripts on-device during recognition and cleanup. It does **not** mean no network contacts: `cantrip status` and automatic health checks from the Mac app or Omarchy panel can probe both configured recognizers, including one not used for recognition. `--no-health` skips these probes only for that CLI invocation.

The human-readable `status` route is from the CLI's shell configuration, not the daemon's. The Linux user service can have a different environment; the Mac app does not import `CANTRIP_*` overrides from the login shell. Make sure the CLI points at the daemon you intend to use.

After a failure, read the previous error privately with `cantrip status --no-health` before running this check: a general config reload can clear it. While idle, reload successfully and inspect only these fields from the daemon's live response in a private terminal:

```bash
cantrip reload >/dev/null &&
  cantrip status --json --no-health | jq -e '
    objects | select(.daemon_running == true) | .state | objects
    | select((.asr_mode == "local" or .asr_mode == "remote" or .asr_mode == "auto")
        and (.asr_prefer == "local" or .asr_prefer == "remote")
        and ((.local_endpoint | type) == "string" and (.remote_endpoint | type) == "string")
        and ((.postprocess_enabled | type) == "boolean"))
    | {asr_mode, asr_prefer, local_endpoint, remote_endpoint, postprocess_enabled}'
```

For bundled local use, look for `asr_mode: "local"`, the exact bundled `local_endpoint`, and `postprocess_enabled: false`. A local preference alone does not prevent fallback in `auto`; a nonempty `remote_endpoint` may still be probed even in `local`. If the check fails, prints nothing, or shows unexpected settings, fix the app or service configuration before recording or retrying. Do not share the full JSON (it can include the last transcript) or the endpoint values. Recheck before retrying; a previous snapshot does not guarantee the routing for the next take.

## Paste and clipboard limits

Cantrip samples the destination window at **Stop**, including with monitor glow, and checks it again during delivery. Switching windows while speaking is fine. Switching after Stop, including to another window of the same app, can prevent insertion. Cantrip does not refocus or resend a shortcut. A window is not a field, document or chat thread; leave the intended field active and do not depend on Cantrip to prevent an app from acting on a paste.

- **Linux clipboard mode:** An empty clipboard is OK. Cantrip restores **only plain UTF-8 text, or an image such as a screenshot when there is no plain text**. Other formats, such as browser HTML, won't be restored; an image offered in several formats comes back as PNG if that is one of them. It refuses automatic paste if the clipboard is marked sensitive, can't be read, holds neither text nor an image, or is over 1 MiB of text or 64 MiB of image. Linux direct typing (`paste_mode = "wtype"`) checks the same destination and refuses text containing line breaks or other control characters; clipboard paste carries literal text instead.
- **Mac:** Automatic paste requires Accessibility and the matching app/daemon. It restores the readable representations of each item in order. A missing representation is skipped if the item still has readable data; if a whole item would disappear or the board can't be read, Cantrip leaves it alone and does not paste. An empty pasteboard is fine. Headless automatic paste is not supported; intentional copy is separate.

Clipboard checks and restoration are best effort: Cantrip avoids overwriting changes it detects, but Wayland has no atomic compare-and-swap here, identical external copies can be indistinguishable, and focus or clipboard changes can happen after the final check. A dispatched shortcut or an ambiguous acknowledgement is not proof of insertion. **Look at the intended field for any complete or partial insertion before manually pasting the full `cantrip copy` result.** Manual copy intentionally replaces the clipboard.

## Recordings and retry

Completed original dictations that reach recognition share one five-recording pool, including blank results, recognition errors and successes even if paste failed. Files survive restarts, with no automatic expiry. Long or noisy tries that reach recognition can evict an older failure. The directory is owner-only (`0700`) and Cantrip's WAVs are owner-only (`0600`). Interruptions, power loss, a full disk or pruning failures can prevent saving or retaining a recording. Check storage warnings rather than assuming an audio file exists.

While idle, open `~/.local/state/cantrip/failed` in your file manager. If `XDG_STATE_HOME` is set in the **daemon's** environment, use the `cantrip/failed` subfolder of that directory instead. Pending recordings end in `.wav`; recognized dictations and retries that successfully copied end in `.wav.saved`. To listen, use a local WAV player; if it needs a `.wav` extension, make a copy **outside the pool** and remove that copy when done. Move a blocking unresolved file out of the folder or delete it to let `cantrip retry` select the next newest unresolved recording. To deliberately requeue a resolved recording, remove only its `.saved` suffix, taking care not to overwrite another file. This preserves its original order, so it may not be the newest pending recording.

[Verify recognition and cleanup settings](#verify-the-running-daemons-route) before retrying. A successful `cantrip retry` response means the daemon accepted the retry, not that it copied text. Wait for the notification that recovered text was copied, check errors privately with `cantrip status --no-health`, and verify the clipboard contents privately before pasting. An idle daemon does not mean the copy succeeded.

Retry recognizes the whole saved take, not just the piece that failed. It can use a different `asr.chunk_seconds` without modifying the saved audio. Retry does not try older files automatically. A blank, error, cancellation or failed copy leaves the same file pending. After a successful retry copy, Cantrip renames that file without renewing its age or duplicating the audio; a failed rename is reported and can leave it eligible again.

## Linux setup and troubleshooting

Run `cantrip setup` in your Hyprland session to see all checks, including the model, units, generated Lua, loaded shortcut, plugin, bar and activation. Select a number or ID to repair that row, `c` to continue unfinished setup, `r` to refresh, or `q` to quit. Select `activation` to finish a pending reload, including after changing a shortcut outside Hyprland. Select `dofile` or `bar` to reconsider either optional change. The checklist reports why a probe is unavailable and what to try next. A declined or not-applicable check does not need a repair.

- **Missing session or permissions:** Run setup from an active Hyprland Lua desktop with a working Wayland socket and user D-Bus/systemd. If the user manager lacks the session variables, run `systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE` in that session and rerun `cantrip setup`. Service tools must also be on the user manager's `PATH`. Login autostart needs a session that activates `graphical-session.target` (for example, a Hyprland UWSM session); otherwise import the session environment after login and start the Cantrip user units if they did not start automatically.
- **No recording:** Check `pactl get-default-source` and `pactl get-source-mute @DEFAULT_SOURCE@`. Select an actual input rather than a monitor source, and unmute it if needed. Preflight checks connectivity and mute state, not whether speech can be recorded or transcribed.
- **Model starting or stuck:** Inspect `journalctl --user -u cantrip-asr.service -n 50 --no-pager`. Dependency startup and downloading/loading the model are distinct stages. Let active downloads finish; check network access, free disk space, permissions and port conflicts if progress stops. Only restart a stalled local service while idle, with `systemctl --user restart cantrip-asr.service`, then retry `cantrip setup`. Setup checks the bundled model's service and loopback health, not an actual decode. It does not verify a custom or remote recognizer. For glow or daemon failures, inspect `journalctl --user -u cantrip.service -u cantrip-overlay.service`.
- **Shortcut missing or conflicting:** In your Hyprland Lua config (usually `~/.config/hypr/hyprland.lua`), add the line below once, after other bindings. If setup prints a different `dofile(...)` path, use that instead. Run `hyprctl reload` and `hyprctl configerrors`, fix any errors, then rerun `cantrip setup`. Use `hyprctl -j binds` to find a duplicate shortcut, then remove the conflicting binding yourself or choose another `hotkey` in `config.toml`. The binding check does not prove that the shortcut works in practice. If Cantrip refuses to replace the generated Lua, inspect and move the conflicting entry aside before retrying `hypr-lua`. Keep any personal binding in your own Hyprland config.

```lua
dofile(os.getenv("HOME") .. "/.config/cantrip/hypr.lua")
```

If the built-in hotkey is disabled (`hotkey = "none"`) or unavailable, bind `cantrip toggle` (or use the `cli_path` from `cantrip paths --json`) to a shortcut or use a launcher that leaves the intended field focused when the command runs. Typing the Stop command into a focused terminal targets that terminal instead.

## Mac setup and troubleshooting

Choose **Setup…** from the gear in the Mac menu, or run `cantrip setup` to open the same checklist used on first run. It rechecks the five rows while open without asking for permissions just to inspect them.

- **Microphone or Accessibility:** Use the action on that row to request access or open System Settings. If you dismiss the Accessibility prompt, use the action again to open System Settings. If Cantrip is already on in that list but Setup still says access is needed, remove its entry there and use the action again. If you switch from a locally signed build to the cask, you may have to grant both permissions again.
- **Hotkey:** Choose **Use** to keep the suggested shortcut, or click it and press the keys you want; Esc cancels. Once it works, choose **Change** to record another. **Saved, waiting for Cantrip to start** means the shortcut isn't verified yet. An enabled event tap is not proof of keystroke delivery; try the shortcut in a scratch editor.
- **Model:** Choose **Download Model** when it hasn't started. If loading fails, check connectivity and free disk space and choose **Retry Model Load**. Once Cantrip is running, [check the daemon's route separately](#verify-the-running-daemons-route).
- **Login Item:** If macOS requires approval, use **Open Login Items** to allow Cantrip. Setup passes this row only when the login item is enabled. After approving in System Settings, choose **Save Setup Progress** at the bottom of the checklist when it appears so Cantrip can start.

## Packaged layout

On Linux, run `make build` (with Qt's `qsb` available), then `make install DESTDIR=/path/to/stage PREFIX=/usr` to assemble a package. The install step only copies files: it never starts, enables or queries a user service. `cantrip paths --json` reports the actual executable and asset paths, even in a staging tree. The systemd units target the final prefix, not `DESTDIR`. The recognizer unit defaults to `$(PREFIX)/bin/uv`; set `UV_BIN=/absolute/path/to/uv` at install time if `uv` will live elsewhere on the target system. The overlay and Omarchy panel use the CLI link recorded by setup in `$XDG_STATE_HOME/cantrip/cli` (default `~/.local/state/cantrip/cli`), as does the generated Hyprland binding. The local recognizer uses its shipped `uv.lock`; `uv` builds the environment in the user's cache, not the installed project. On macOS the CLI and resources are located by the application bundle.

## Updates and recovery

For packaged installs, update with Homebrew, the release downloads or your Arch package manager as described in the [README](../README.md#upgrade-or-remove). While idle, run `cantrip restart` or reopen the upgraded Mac app. Prefer a forward fix. If a downgrade is necessary, back up config, custom themes and important recordings privately, and reinstall the complete older package or app as a matched set. Don't reset setup to bypass a newer setup record; follow the compatibility notice. If the older release can't use custom IDs or `none`, choose `horizon` first and clear a `CANTRIP_GLOW_STYLE` override set to one of them.

## Source builds

Use `make setup` from the checkout. On Apple Silicon select Swift 6.2 or later (Xcode 26 or later); the installed app still runs on macOS 14+. Source setup requests permission to create or reuse the `Cantrip Local Dev` signing identity in your login keychain. Keep `macos/build/Cantrip.app` in the checkout. If an unrelated CLI link or signing identity blocks setup, inspect it rather than forcing a replacement.

Keep `main` clean and tracking upstream; `make update` fast-forwards only and refuses local divergence. Stop preview or finish/cancel any dictation, and don't start a new one until the update finishes. The preflight and later checks are not an atomic lock on dictation. An unresponsive running install is not proof of an idle one: inspect the service or quit the Mac app normally before retrying. Only remove a stale socket after confirming no daemon is running. On Linux, the updater restarts the Omarchy bar when the panel changed and refreshes the local recognizer if its service is enabled; rerun `make setup` if you need to re-verify binding or local readiness. On Mac the updater stages and verifies a signed replacement before swapping and reopens it afterward.

If a **Mac swap was interrupted**, quit any running Cantrip and inspect `macos/build/`. If `Cantrip.app` is missing, an interrupted swap may have left the previous bundle in `macos/build/.setup.*/previous.app`. Check that the candidate is the expected previous app signed with your existing `Cantrip Local Dev` identity. Move only that bundle back to `macos/build/Cantrip.app` if that destination is absent, then reopen it. Do not overwrite a present bundle or pick among ambiguous candidates. Keep the stage until you've verified recovery. If a first setup did not reach the swap, there may be no previous bundle; fix the reported problem and rerun setup.

Prefer a forward fix over downgrading to a version with blind insertion or destructive audio recovery. If you must roll back, use a reviewed revision that respects `[asr]`, with the matching CLI, daemon and native components rebuilt together. Back up config and needed WAVs privately first, keep the local signing identity, and recheck routing before retries. Disable cleanup **before** reverting to versions that benchmark (otherwise they can make background metered calls). Never roll back to a version that ignores `[asr]`: it can send speech to an old top-level endpoint even with local mode configured. Before downgrading to failure-only retention, delete or privately move `.wav.saved` files out of the pool; those versions neither retry nor prune them. Do not use old unguarded paste or retry through old defaults as a recovery method.

Before downgrading to a version that doesn't recognize custom IDs or `none`, run `cantrip config set glow_style horizon` with the current CLI. Clear any `CANTRIP_GLOW_STYLE` override set to one of those values in the launch environment (and in shells that run the CLI) before starting the older version; saving Horizon alone doesn't clear an override. Keep the matching CLI, daemon and overlay together. Your theme sources are left untouched.

## Uninstall

For either package, while idle run `cantrip setup --remove` **before** uninstalling the package. This clears setup state, not your config or recordings.

- **Linux:** Removal disables verified Cantrip user units and removes only the plugin link, generated Lua and bar widget it can verify it owns. If a Lua conflict blocks removal, inspect the conflicting file, move it aside and rerun `cantrip setup --remove`. An ambiguous Omarchy widget is left in place with a warning; removal still succeeds, and you can remove the widget from the bar by hand without rerunning setup. Follow any printed `dofile(...)` removal instructions and run `hyprctl reload`. Then run `sudo pacman -R cantrip`; for a source build instead use `make uninstall` from the installing checkout. `uv` and Hugging Face caches (normally under `~/.cache/uv` and `~/.cache/huggingface`) can be shared with other tools. Remove only entries you no longer need.
- **Mac:** Removal unregisters the login item and quits Cantrip. Then run `brew uninstall --cask idle-hands-llc/tap/cantrip`, or move `/Applications/Cantrip.app` to the Trash if you installed the release zip. For a source build, remove `macos/build/Cantrip.app` and remove `~/.local/bin/cantrip` only if it is a symlink into that bundle. You can revoke Microphone and Accessibility in System Settings. FluidAudio manages the model cache under `~/Library/Application Support/FluidAudio/Models`; remove only unneeded model entries. The source-build signing identity is not erased automatically.

### Erasing private data

Uninstall does not erase configuration, audio, caches or every runtime artifact. While idle, remove unwanted WAVs from the [recording pool](#recordings-and-retry), plus any copies you made.

The splitter does not write audio files. The bundled recognizers still write a temporary WAV **outside the pool** per request, so a long take can generate several temporary WAVs. Linux writes randomly named `.wav` files in Python's temporary directory, normally `/tmp` unless the recognizer service uses a different location (for example via `TMPDIR`). Mac writes `cantrip-<UUID>.wav` in the app's system-provided temporary directory (`FileManager.default.temporaryDirectory`, usually the user's temporary directory). Both try to remove these files when recognition finishes, but an interruption or deletion error can leave one behind. Stop the Linux local recognizer service or quit the Mac app before inspecting known leftovers. Inspect known files locally and remove only individual files you can identify as Cantrip's; don't delete unrelated temporary WAVs or assume a filename alone proves where the audio came from.

Before deleting runtime state, stop the daemon so it cannot write the state again. `cantrip paths --json` shows the CLI's `state_file` and `config_path`; use it **before** removing the CLI, and check for overrides (`CANTRIP_STATE_FILE`, `CANTRIP_CONFIG`) in the actual app/service environment. The state file can contain full last text; remove it if you do not want to keep it. Remove unneeded configuration (normally under `~/.config/cantrip`) if you no longer need settings or saved credentials. Also consider clipboard managers, synced folders, backups, terminal output and the app you pasted into. Cantrip cannot erase those copies or data previously sent to a remote service.
