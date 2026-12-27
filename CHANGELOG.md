# Changelog

## 0.1.0

### Install and setup

- First public release for Apple Silicon macOS 14+ through the Homebrew cask or the signed release zip, and for x86-64 Arch-based Hyprland 0.56.2+ with Lua through the prebuilt release package or the release's `PKGBUILD` until it is on the AUR.
- Reopen the setup checklist to check or repair an installation without resetting it. Mac checks permissions, the saved shortcut, model readiness and the login item. Linux checks the model, user units, Hyprland binding and optional Omarchy integration, with targeted repairs and explicit consent for desktop changes. On Mac, the edge of the setup window’s preview lights up as checks pass, and you set the hotkey by pressing it.
- Cantrip has an app icon, a rune in a voice wave. The Mac menu bar and the Omarchy bar use a simple version of it.
- The icon acts out each dictation: two wisps circle the rune and turn it into other runes while you speak, they spin inward while Cantrip transcribes, and they merge in a flash when the text lands. It holds still when Reduce Motion is on, or animations are off in Omarchy.
- On Mac, open Cantrip again from Applications or Spotlight to get its settings and themes in a window when the menu bar has no room for the icon. Setup and the gallery open in front of other apps, and Cantrip appears in the Dock while a window is open.
- Install and upgrade through your package manager. `cantrip restart` restarts while idle; `cantrip setup --remove` undoes user setup before package removal and preserves recordings and configuration.
- Saved edits to `config.toml` apply within a few seconds, without a restart. An edit that doesn't load keeps the running settings and reports the error.

### Dictation and privacy

- Fresh setup uses local Parakeet v3 recognition, an empty custom vocabulary, and no text cleanup. Existing recognition and cleanup settings are preserved. Optional remote recognition and cleanup remain available.
- Press the shortcut to start and stop; Escape cancels where available. A press too short to hold a word is ignored. Insertion checks the destination window at Stop and does not retarget or submit. Clipboard restoration is best effort.
- If optional text cleanup stops responding, for example when a VPN drops, dictations skip it and paste the recognized text right away until a background check finds it working again.
- The latest five completed recordings that reached recognition stay local, including successes. `cantrip copy` copies the last successful text; `cantrip retry` transcribes the newest unresolved take with current settings and copies it without pasting.

### Glow

- Seventeen voice-reactive styles, with Horizon as the default. The Mac menu and Omarchy panel show a short list with stills that stays in order while you choose; **More…** opens the full Built-in and Custom gallery. Browsing does not execute custom shaders for thumbnails without consent.
- Choose **None** to dictate without a glow.
- Use the managed examples under `cantrip theme path` to create, fork, check and preview a local GLSL theme. `cantrip theme render` draws an offscreen PNG at three voice levels without a running daemon.
- While you dictate, the glow follows the focused window when it moves or when focus changes, so it shows where the text will go.
