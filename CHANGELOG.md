# Changelog

## 0.1.0

### Install and setup

- First public release for Apple Silicon macOS 14+ through the Homebrew cask or the signed release zip, and for x86-64 Arch-based Hyprland 0.56.2+ with Lua through the prebuilt release package or the release's `PKGBUILD` until it is on the AUR.
- Resumable first-run setup guides permissions, shortcuts and the local speech model. The Mac app registers a login item; Linux setup offers the Hyprland include and, on Omarchy, a bar widget.
- Install and upgrade through your package manager. `cantrip restart` restarts while idle; `cantrip setup --remove` undoes user setup before package removal and preserves recordings and configuration.
- Saved edits to `config.toml` apply within a few seconds, without a restart. An edit that doesn't load keeps the running settings and reports the error.

### Dictation and privacy

- Fresh setup uses local Parakeet v3 recognition, an empty custom vocabulary, and no text cleanup. Existing recognition and cleanup settings are preserved. Optional remote recognition and cleanup remain available.
- Press the shortcut to start and stop; Escape cancels where available. Insertion checks the destination window at Stop and does not retarget or submit. Clipboard restoration is best effort.
- The latest five completed recordings that reached recognition stay local, including successes. `cantrip copy` copies the last successful text; `cantrip retry` transcribes the newest unresolved take with current settings and copies it without pasting.

### Glow

- Seventeen voice-reactive styles, with Horizon as the default. Use `cantrip theme` to create, fork, check and preview a local GLSL theme on Mac or Linux.
- While you dictate, the glow follows the focused window, or its monitor with `glow_target = "monitor"`, so it shows where the text will go.
