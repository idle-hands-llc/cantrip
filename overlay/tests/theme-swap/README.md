# Linux custom theme renderer and picker proof

From the worktree root, run `bash overlay/tests/theme-swap/run.sh` with a Go
compiler, Docker's `rancher-desktop` context, and access to Fedora packages. The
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
The picker proof loads the production `Panel.qml` with a small fixture for
Omarchy's host components and a fake CLI. It checks keyboard access to a long
list with duplicate display names, the save and preview order, configured
highlight, on-disk result, error separation, removal on reopen and old CLI
fallback. The picker fixture distinguishes closing during start from closing
just after a successful start: a stop in the first case alone does not prove
ownership when the state file is late. It also holds the first stop open until
the second click, then leaves the picker open to detect any replay.

The OpenGL proof also feeds a deliberately incompatible SPIR-V-only artifact
outside the Go compiler path. Qt reports the QSB loaded, then logs pipeline
creation failure; the capture goes blank and a known good artifact recovers.
See [Linux overlay diagnostics](../../README.md) for the distinction between
QSB loading and GPU readiness.
