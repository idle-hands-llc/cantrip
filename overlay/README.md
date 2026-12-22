# Linux overlay diagnostics

If a custom glow is missing, inspect `journalctl --user -u cantrip-overlay.service`
for its theme ID and QSB load diagnostic. For a cache mismatch, compare
`cantrip paths --json` in the overlay and daemon service environments.
`cantrip theme check <id>` checks the source and compiles it; it does not confirm
what the GPU draws. Custom themes are trusted local GPU code, not a sandbox.

A missing, unsafe or unreadable QSB leaves Horizon visible (or the previous
working effect during the same development preview). Qt Quick can report that
it loaded a QSB without reporting whether the graphics backend built its
pipeline. A QSB accepted by Qt Quick but rejected by the backend can leave the
overlay blank. Look for the preceding QSB/style line and the Qt backend error
in the same journal. Select Horizon or make another valid edit to recover.

`cantrip theme render <id> --out strip.png` uses the installed Qt Quick helper
and needs no display, compositor, or daemon. It writes a transparent 1440×270
PNG with three 480×270 views: quiet, conversational, loud (left to right).
Choose a new output path. The EGLFS plugin and a surfaceless OpenGL backend
are required; Mesa software OpenGL works without a GPU. Qt Quick's `software`
scenegraph does not support shaders. Built-ins use the installed QSB; custom
themes require `qsb` from Qt 6 Shader Tools. Source builds also need a C++17
compiler, pkg-config, and Qt 6 Quick and OpenGL development libraries.

From the repository root, run `bash packaging/tests/aur.sh` for the installed
Arch proof: all built-in strips without `qsb`, custom pixel and transparency
checks, and native, backend and output failures with no changes to user or
daemon state. The [standalone Qt draw proof](tests/offscreen/README.md) isolates
native rejection from intentional transparency. Run
[the theme-swap and picker proof](tests/theme-swap/README.md)
with `bash overlay/tests/theme-swap/run.sh` for the staged renderer, thumbnails
and Quickshell UI. Allow several minutes on a loaded machine after the
container dependencies are ready; the picker phase alone allows six minutes.
It uses headless Sway and a fixture for the Omarchy host, not a live Hyprland or
Omarchy desktop.
