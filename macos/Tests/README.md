# macOS setup and theme verification

From the repository root, run `bash macos/Tests/check-themes.sh` on a Metal-capable
Mac with Go, `jq`, Swift Command Line Tools, `glslangValidator` and `spirv-cross`
already available. The script uses a temporary home and runtime directory, and
never launches Cantrip.app or a daemon. It uses the real CLI to fork and prepare
every built-in and creates a native Metal pipeline for each fork. The offscreen
probe checks Metal pixels, native failure, fallback, pruning, recovery and a
late successful load. A separate picker fixture runs the real catalog and
config commands against isolated files and substitutes the preview and reload
consequences of a daemon. The Swift `ThemeGalleryTests` render AppKit-hosted
picker surfaces, exercise keyboard actions and verify visible selection feedback.
They use a fixture process rather than the installed daemon or the microphone.

Run `bash macos/Tests/check-render.sh` from the repository root for the
installed-path proof. It builds a disposable ad-hoc bundle and runs its CLI
without launching the menu app or a daemon. The bundled proof resets `PATH` to
`/usr/bin:/bin`, so install `glslangValidator` and `spirv-cross` in
`/opt/homebrew/bin` or `/usr/local/bin` for the custom renders. It samples all
built-in strips without optional compilers, checks known custom pixels and
verifies that native rejection emits no PNG. The separate Go fixture
`TestThemeRenderInstalledFixture` checks refusal of existing files, symlinks and
output paths with missing parent directories. Allow several minutes for a cold
build; the bundled Go test alone allows three minutes.

For screenshot evidence, set `SETUP_WINDOW_PROOF_DIR` and
`THEME_GALLERY_PROOF_DIR` to temporary directories before running
`make check-mac`. Use `THEME_GALLERY_PROOF_CATALOG` to supply a disposable
bundle's `theme list --json` snapshot with real stills. In the isolated home,
create `custom/orbit` with `theme fork orbit orbit`. Render the built-ins and
that fixture with `theme thumbnail ID --revision REV` using each row's
`thumbnail.revision`, adding `--allow-custom` for the fixture only. Take the
snapshot after rendering. The tests use its per-theme PNG paths. On a loaded
machine allow time for the AppKit fixtures: gallery waits are bounded at 30
seconds each, in addition to build time. Keep the screenshots private. These
fixtures do not verify VoiceOver, enlarged macOS text, system permission
prompts, the live microphone or login after reboot.

The runtime Metal proof works on Command Line Tools alone. The XCTest suite and
offline `metal`/`metallib` steps in `make check-mac` need Xcode 26 or later
(Swift 6.2+) with its Metal toolchain. CI runs `make check-mac` on every pull request,
and its `mac-icon` artifact has pictures of the menu bar icon. To take them locally, set
`RUNE_ICON_PROOF_DIR` to a temporary directory. CI does not run the Metal proof.

If a translated theme is rejected by the macOS renderer, open Console and
filter by subsystem `dev.idlehands.cantrip`, category `themes`, or run:

```sh
log show --last 10m --predicate 'subsystem == "dev.idlehands.cantrip" AND category == "themes"'
```

The log names the style and native failure. `cantrip theme check <id>` verifies
translation only. The configured choice is not a renderer acknowledgment: an
ordinary failure draws Horizon and a failed hot edit can keep the previous
development preview. Themes are trusted local GPU code.
