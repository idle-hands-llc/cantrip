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
