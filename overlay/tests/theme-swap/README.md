# Linux custom theme renderer and picker proof

From the worktree root, run `bash overlay/tests/theme-swap/run.sh` with a Go
compiler, Docker's `rancher-desktop` context, and access to Fedora packages.
The staged install builds the same Qt helper it would ship. The
script uses a disposable container, temporary homes and sockets, headless Sway,
software OpenGL and `grim`. In the container the real CLI forks and checks
every built-in using Qt 6 `qsb`; those checks do not draw each fork. The wrapper
never starts Cantrip's daemon or uses a microphone. The script prints the scratch
path for its logs (or takes one as its first argument). The Python helpers
refuse to run without the wrapper's fixture marker and scratch paths.

The pixel assertions drive the production Quickshell overlay through its socket.
They cover successful swaps, missing/corrupt artifacts, pruning during a failed
dev edit, nonregular and symlink entries, cache mismatch, old frames, terminal
idle, reconnects that reuse the same style and session, and superseded loads.
The staged CLI also draws real 480×270 thumbnails on Mesa without a display.
The proof samples the conversational still, checks warm reuse, distinguishes a
failed shader from an unavailable renderer, and fixes a shader without a daemon.

The picker proof loads the staged panel and gallery in Quickshell on Sway, with
a fixture for Omarchy's host components and a fake CLI. It checks the shared
short list, a separate gallery that survives panel dismissal, long duplicate
names and distinct stills, keyboard focus across catalog changes, custom-thumbnail
consent across an edit, passive follow-up of external renders, sibling-surface
refreshes and legacy fallback. Delayed replies cover close and reopen during a
save or start, explicit Stop after dismissal, failed conditional stop and retry,
replacement capture, and a thumbnail retry racing a catalog snapshot. The
wrapper copies dark, light, enlarged-text and bottom-of-list failure screenshots
to its output directory. This fixture does not verify the actual Omarchy host,
Hyprland focus rules, an assistive reader, or microphone capture.

The OpenGL proof also feeds a deliberately incompatible SPIR-V-only artifact
outside the Go compiler path. Qt reports the QSB loaded, then logs pipeline
creation failure; the capture goes blank and a known good artifact recovers.
See [Linux overlay diagnostics](../../README.md) for the distinction between
QSB loading and GPU readiness.
