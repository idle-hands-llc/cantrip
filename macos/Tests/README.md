# macOS custom-theme verification

From the repository root, run `bash macos/Tests/check-themes.sh` on a Metal-capable
Mac with Go, `jq`, Swift Command Line Tools, `glslangValidator` and `spirv-cross`
already available. The script uses a temporary home and runtime directory, and
never launches Cantrip.app or a daemon. It uses the real CLI to fork and prepare
every built-in and creates a native Metal pipeline for each fork. The offscreen
probe checks Metal pixels, native failure, fallback, pruning, recovery and a
late successful load. A separate picker fixture runs the real catalog and
config commands against isolated files and substitutes the preview and reload
consequences of a daemon. It does not exercise a displayed menu-bar panel or
microphone.

The runtime Metal proof works on Command Line Tools alone. The XCTest suite and
offline `metal`/`metallib` steps in `make check-mac` need Xcode 26 or later
(Swift 6.2+) with its Metal toolchain. CI does not run either Swift verification path.

If a translated theme is rejected by the macOS renderer, open Console and
filter by subsystem `dev.idlehands.cantrip`, category `themes`, or run:

```sh
log show --last 10m --predicate 'subsystem == "dev.idlehands.cantrip" AND category == "themes"'
```

The log names the style and native failure. `cantrip theme check <id>` verifies
translation only. The configured choice is not a renderer acknowledgment: an
ordinary failure draws Horizon and a failed hot edit can keep the previous
development preview. Themes are trusted local GPU code.
