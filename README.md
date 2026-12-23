# Cantrip

Cantrip turns speech into text on Apple Silicon Macs and Hyprland desktops. Press a shortcut to start recording, then press it again to transcribe and insert the text. Cantrip recognizes speech on your device by default, without an account. It does not transcribe live as you speak.

![Teal, violet and gold Northern Lights glow across the top of a black screen](docs/images/northern-lights-demo.png)

*Northern Lights, one of 17 voice-reactive styles. Captured from the running Linux overlay with synthetic audio.*

## Install and set up

### macOS

Requires Apple Silicon and macOS 14 (Sonoma) or later.

```sh
brew install --cask idle-hands-llc/tap/cantrip
```

Or install without Homebrew. Download `Cantrip-<version>-arm64.zip` and its `.sha256` file from the [latest release](https://github.com/idle-hands-llc/cantrip/releases/latest) into one folder. Then, in that folder, replacing `<version>` with the release version (for example `0.1.0`):

```sh
shasum -a 256 -c Cantrip-<version>-arm64.zip.sha256 &&
  ditto -x -k Cantrip-<version>-arm64.zip /Applications
```

Open **Cantrip** from Applications. The checklist shows Microphone, Accessibility, Hotkey, Model and Login Item together. Save the shortcut even if you keep the default, and use the action next to any unfinished step. To check or repair setup later, open the gear menu in Cantrip's menu bar panel and choose **Setup…**, or run `cantrip setup`. If the menu bar has no room for the icon, open Cantrip again from Applications or Spotlight to get the panel in a window. That window has no Record button, so use your shortcut to dictate. Homebrew puts `cantrip` on your PATH; without Homebrew, add `/Applications/Cantrip.app/Contents/MacOS` to your PATH to run `cantrip` in a terminal.

### Linux

Requires an x86-64 Arch-based system, Hyprland **0.56.2 or later** with a **Lua** config, a user systemd session, and a working default microphone via PulseAudio or PipeWire's PulseAudio compatibility layer. Omarchy is optional.

Download `cantrip-<version>-1-x86_64.pkg.tar.zst` and its `.sha256` file from the [latest release](https://github.com/idle-hands-llc/cantrip/releases/latest) into one folder. Then, in that folder, replacing `<version>` with the release version (for example `0.1.0`):

```sh
sha256sum -c cantrip-<version>-1-x86_64.pkg.tar.zst.sha256 &&
  sudo pacman -U cantrip-<version>-1-x86_64.pkg.tar.zst &&
  cantrip setup
```

Or build the package from the latest release's source:

```sh
sudo pacman -S --needed base-devel &&
  mkdir -p cantrip-pkg && cd cantrip-pkg &&
  curl -fLO https://github.com/idle-hands-llc/cantrip/releases/latest/download/PKGBUILD &&
  curl -fLO https://github.com/idle-hands-llc/cantrip/releases/latest/download/cantrip.install &&
  makepkg -si &&
  cantrip setup
```

Run setup in your Hyprland session, without `sudo`. In the checklist, enter `c` to continue first run in order, a row number or ID to retry one check, `r` to refresh, or `q` to quit. Launching **Cantrip** from the application menu or running `cantrip` without arguments also starts or resumes first run. Setup asks before adding the Hyprland shortcut include or Omarchy bar widget. If you decline the include, follow the printed instructions to bind the shortcut yourself. Rerun `cantrip setup` any time to check or repair an existing install.

Both platforms need internet access for the initial dependency and model downloads. See [Linux setup help](docs/usage.md#linux-setup-and-troubleshooting) or [Mac setup help](docs/usage.md#mac-setup-and-troubleshooting) if setup stalls.

## First dictation

1. Focus a scratch editor. Press **Ctrl+Space** (or the shortcut you chose) and speak a short sentence. Press the shortcut again to stop.
2. Keep that field focused until text arrives. Cantrip targets the window focused when you stop and does not submit the text.
3. Press **Escape** to cancel on Mac or on Hyprland when plain Escape is available. `cantrip cancel` also cancels without pasting.

If insertion is unclear, check the field before pasting again. `cantrip copy` copies the full last successful transcript. [`cantrip retry`](docs/usage.md#recordings-and-retry) retries the newest unresolved recording with your **current** recognition and cleanup settings; it copies the result instead of pasting.

## Choose a glow flavor

The Mac menu and Omarchy panel show seven flavors, ones you saved from the gallery and then built-ins, followed by **None** for no glow. Choosing one does not reorder the list. Choose **More…** on Mac or **More glow themes…** on Omarchy for the full gallery. Built-in stills fill in automatically; render custom thumbnails only for shaders you trust. See [glow flavors and theme authoring](docs/usage.md#visualizations) for preview controls and how to render an offscreen PNG.

## Upgrade or remove

- **Mac:** While idle, run `brew upgrade --cask idle-hands-llc/tap/cantrip`, then reopen Cantrip. Homebrew quits the app during replacement. Without Homebrew, quit Cantrip, move `/Applications/Cantrip.app` to the Trash, install the newer zip the same way and reopen Cantrip. `cantrip restart` relaunches a running app or opens it if stopped.
- **Linux:** Upgrade by installing or building the newer release's package the same way, or, once Cantrip is on the AUR, with your normal `yay` system update. If the AUR package is behind the latest release, install that release's package the same way. Then run `cantrip restart` while idle (or sign out and back in). Existing services and the Omarchy panel may be running the old version until then.

Upgrades preserve setup. Cantrip will tell you if a new version needs a setup change. `cantrip restart` refuses while a dictation is in progress; finish or cancel it first.

To remove Cantrip, run **`cantrip setup --remove` first**. On Linux, also remove the `dofile(...)` line if setup prints one, then reload Hyprland. Remove the package with `brew uninstall --cask idle-hands-llc/tap/cantrip` on Mac (or move `/Applications/Cantrip.app` to the Trash if you installed the zip) or `sudo pacman -R cantrip` on Linux. Normal removal keeps your settings, recordings and model caches; see [uninstall and retained data](docs/usage.md#uninstall).

## Privacy and limitations

- **Local by default:** Fresh setup uses on-device recognition, an empty custom vocabulary, and no text cleanup. Once the model is ready, dictation can run offline. Cantrip preserves existing routing: configured remote recognition may send audio and optional remote cleanup may send text, including on retry. [Verify the running daemon's route](docs/usage.md#verify-the-running-daemons-route) if you aren't sure.
- **Local retention:** Cantrip keeps up to five completed recordings that reached recognition, including successes. They have no time expiry. There is no transcript history, but runtime state can contain the last full transcript. See [retention and erasure](docs/usage.md#erasing-private-data).
- **Insertion is best effort:** Cantrip can't distinguish fields in one window. On Linux it restores plain text or an image to the clipboard after an automatic paste, and refuses to paste if it can't save what is there. See [paste and clipboard limits](docs/usage.md#paste-and-clipboard-limits).
- **Custom themes:** Both platforms accept [local GLSL themes](docs/usage.md#custom-themes-on-linux-and-macos). They are trusted GPU code, not sandboxed. Authoring requires additional tools; a graphics driver may reject a compiled theme even after validation.

## Build from source

Contributors can use `make setup` and `make update` from a clean `main` checkout in a desktop session. Both platforms need Go (see [go.mod](go.mod)), Make, Git and `jq`. On Linux install the [package runtime dependencies](packaging/aur/PKGBUILD), Qt 6 Shader Tools (`qsb`), a C++17 compiler, pkg-config and the Qt 6 Quick and OpenGL development libraries. On macOS build natively with Swift **6.2 or later** (Xcode **26 or later**) and a macOS SDK; source setup uses a local signing identity, not Developer ID. See [source-build details](docs/usage.md#source-builds).

## Credits

Cantrip uses NVIDIA's Parakeet TDT 0.6B v3 model, converted for Core ML by FluidInference and for ONNX by Ivan Stupakov. [FluidAudio](https://github.com/FluidInference/FluidAudio) and [ONNX ASR](https://github.com/istupakov/onnx-asr) power local recognition. The Linux glow uses [Quickshell](https://quickshell.org/), and Cantrip can integrate with the [Omarchy](https://omarchy.org/) bar.

[Usage guide](docs/usage.md) · [Changelog](CHANGELOG.md) · [MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md) · [Security](SECURITY.md)
