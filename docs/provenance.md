# Release provenance

This inventory distinguishes what Cantrip distributes from what the user's system or an upstream publisher supplies. Versions below describe the reviewed dependency resolutions, not additional pins. Reconcile the table with the actual package, app, and model downloads for each release. The [distributed notices](../THIRD_PARTY_NOTICES.md) reproduce the applicable license texts for bundled code and credit the default model publishers.

## Project assets

| Asset | Source | License | Status |
| --- | --- | --- | --- |
| `internal/themes/builtin/console.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/halftone.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/horizon.frag` | Created in this project (first commit `ce032fa`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/lissajous.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/northern.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/notch.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/opal.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/orb.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/orbit.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/prism.frag` | Created in this project (first commit `ce032fa`; current style in `81fe3ef`, standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/scope.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/sparks.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/spectra.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/tally.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/tesla.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/tide.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/builtin/viewfinder.frag` | Created in this project (first commit `81fe3ef`; standalone in `4a6503d`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `internal/themes/starter.frag` | Created in this project (first commit `4a6503d`) | MIT, Idle Hands LLC | Embedded fragment template |
| `internal/themes/v1-{uniforms,prelude,footer}.glsl`, `internal/themes/spec.md` | Created in this project (first commit `4a6503d`) | MIT, Idle Hands LLC | Embedded boilerplate and guide |
| `internal/themes/testdata/{portable-guide,portable-pixels}.frag` | Created in this project (first commit `4a6503d`) | MIT, Idle Hands LLC | Test-only shader sources |
| `macos/Sources/CantripApp/EdgeGlow.metal` | Created in this project (first commit `c4722f3`, port of the GLSL shader; expanded in `81fe3ef`); copied verbatim to SwiftPM resource bundle | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `overlay/shell.qml` | Created in this project (first commit `ce032fa`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `omarchy-plugin/Panel.qml` | Created in this project (first commit `ce032fa`); calls Omarchy UI APIs, does not bundle them | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `omarchy-plugin/CantripIcon.qml` | Created in this project; draws the same rune and bars as the Mac menu bar icon in [`CantripApp.swift`](../macos/Sources/CantripApp/CantripApp.swift) | MIT, Idle Hands LLC | Project source |
| `omarchy-plugin/manifest.json` | Created in this project (first commit `ce032fa`) | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20 |
| `docs/images/northern-lights-demo.png` | Created in this project (first commit `d90ba82`); cropped actual Cantrip render with synthetic input on an isolated display | MIT, Idle Hands LLC | Originality confirmed by the author 2026-12-20; PNG contains only `IHDR`, `IDAT`, `IEND` chunks |
| `macos/Resources/Cantrip.icns` | Drawn by [`make-icon.swift`](../macos/scripts/make-icon.swift) in this project from original shapes and the historical rune Ansuz; no font or third-party artwork | MIT, Idle Hands LLC | Generated from project source |
| `packaging/linux/cantrip.png` | The 256-pixel image from `macos/Resources/Cantrip.icns`, byte for byte | MIT, Idle Hands LLC | Generated from project source |
| Linux `edge-glow.frag.qsb` | [`cmd/glow-shader`](../cmd/glow-shader/main.go) combines the project GLSL above and compiles it with Qt `qsb`; the output is compiled project shader code, not a copy of the tool | MIT, Idle Hands LLC | Derived from the GLSL above |
| Audio cues and synthetic demo signal | Synthesized at runtime by [`internal/audio`](../internal/audio/audio.go); no sample files distributed | MIT, Idle Hands LLC | Project sources |
| Mac bundle metadata, entitlements and signing manifests | [`bundle.sh`](../macos/scripts/bundle.sh), [`Cantrip.entitlements`](../macos/Resources/Cantrip.entitlements), and build/signing tools; no framework payload copied from the SDK | MIT, Idle Hands LLC (project inputs); Apple SDK/signing terms for system tools | Generated during build |
| Linux desktop entry, units and setup-generated Lua | [`cantrip.desktop`](../packaging/linux/cantrip.desktop), [`systemd/`](../systemd), `scripts/render-unit.sh` and `internal/hypr`; the installed units have the prefix and `uv` path substituted | MIT, Idle Hands LLC | Project sources and generated configuration |
| Linux recognizer wrapper and AUR/Homebrew metadata | [`local-asr/server.py`](../local-asr/server.py) and [`packaging/`](../packaging); release templates are rendered with the tag and checksums | MIT, Idle Hands LLC | Project sources; dependencies below |

## Linked code and toolchain

| Component | Reviewed source | License | Where it is used |
| --- | --- | --- | --- |
| BurntSushi/toml `v1.6.0` | [`go.sum`](../go.sum); [source and COPYING](https://github.com/BurntSushi/toml/blob/v1.6.0/COPYING) | MIT | Linked into `cantrip` on both platforms |
| Go runtime and standard library | [Go 1.27.5](https://github.com/golang/go/tree/go1.27.5) used in the local release build; [license](https://go.dev/LICENSE) | BSD-3-Clause | Linked into `cantrip` on both platforms |
| `golang.org/x/crypto`, `golang.org/x/net`, `golang.org/x/sys`, `golang.org/x/text` | [Go 1.27.5 standard library vendor tree and module versions](https://github.com/golang/go/blob/go1.27.5/src/vendor/modules.txt) | BSD-3-Clause (matching Go copyright and license text) | Toolchain-vendored portions selected by the Go build; `x/sys` on Linux |
| FluidAudio `0.18.7` | [`Package.resolved`](../macos/Package.resolved); [resolved source and license](https://github.com/FluidInference/FluidAudio/blob/a4a2679591e9c9c2fa73c417f60c5cdc1930bdfb/LICENSE) | Apache-2.0 | Mac host; traits for TTS, diarization and the native text engine disabled |
| fastcluster wrapper in FluidAudio | [FluidAudio's notice](https://github.com/FluidInference/FluidAudio/blob/a4a2679591e9c9c2fa73c417f60c5cdc1930bdfb/ThirdPartyLicenses/fastcluster-LICENSE.md), based on [fastcluster](https://github.com/fastcluster/fastcluster) | BSD-2-Clause | Vendored by FluidAudio; notice retained for the wrapper in its target graph |
| Swift and macOS frameworks (including AppKit, Core ML, AVFoundation, ServiceManagement) | [Swift runtime license](https://github.com/swiftlang/swift/blob/main/LICENSE.txt), [Apple SDK/Xcode terms](https://www.apple.com/legal/sla/) | Apache-2.0 with Runtime Library Exception (Swift); Apple terms (system frameworks) | Compiler and OS-provided libraries; no separate Swift or Apple framework payload in the app |
| LuxTTS English G2P resources (excluded) | [FluidAudio data notice](https://github.com/FluidInference/FluidAudio/blob/a4a2679591e9c9c2fa73c417f60c5cdc1930bdfb/ThirdPartyLicenses/LuxTtsEnglishG2P-LICENSE.md): eSpeak NG, FrequencyWords/OpenSubtitles and dwyl/english-words derivatives | GPL-3.0-or-later (eSpeak dictionary data), CC BY-SA 4.0 (FrequencyWords), Unlicense (dwyl) | Not needed for Parakeet; do not distribute these lexicons |
| FluidAudio diarization and NeMo text engine (excluded) | [VBx](https://github.com/BUTSpeechFIT/VBx); [text-processing-rs `v0.3.4`](https://github.com/FluidInference/text-processing-rs/tree/v0.3.4) and its [upstream NeMo grammars](https://github.com/NVIDIA/NeMo-text-processing) | Apache-2.0; vendored Rust code under MIT and/or Apache-2.0 | Not needed for Parakeet; neither shipped nor activated |

## Linux recognition environment

`uv run --locked` installs upstream wheels under the user's cache. The Cantrip package ships the [lock](../local-asr/uv.lock), not the wheels, so each wheel's own license and bundled library notices remain with that wheel. The PyPI links identify the exact resolved releases and their distribution files.

| Component | Resolved source | License |
| --- | --- | --- |
| anyio `4.16.0` | [PyPI](https://pypi.org/project/anyio/4.16.0/) | MIT |
| cantrip-local-asr `0.1.0` | [This project](../local-asr/pyproject.toml), local virtual package | MIT, Idle Hands LLC |
| click `8.5.1` | [PyPI](https://pypi.org/project/click/8.5.1/) | BSD-3-Clause |
| filelock `4.7.0` | [PyPI](https://pypi.org/project/filelock/4.7.0/) | MIT |
| flatbuffers `26.12.11` | [PyPI](https://pypi.org/project/flatbuffers/26.12.11/) | Apache-2.0 |
| fsspec `2026.9.0` | [PyPI](https://pypi.org/project/fsspec/2026.9.0/) | BSD-3-Clause |
| h11 `0.16.0` | [PyPI](https://pypi.org/project/h11/0.16.0/) | MIT |
| hf-xet `1.8.2` | [PyPI](https://pypi.org/project/hf-xet/1.8.2/); [xet-core](https://github.com/huggingface/xet-core) | Apache-2.0; native wheel includes its own license |
| httpcore2 `2.18.1` | [PyPI](https://pypi.org/project/httpcore2/2.18.1/) | BSD-3-Clause |
| httpx2 `2.18.1` | [PyPI](https://pypi.org/project/httpx2/2.18.1/) | BSD-3-Clause |
| huggingface-hub `2.8.0` | [PyPI](https://pypi.org/project/huggingface-hub/2.8.0/) | Apache-2.0 |
| idna `3.22` | [PyPI](https://pypi.org/project/idna/3.22/) | BSD-3-Clause |
| numpy `2.4.6` | [PyPI](https://pypi.org/project/numpy/2.4.6/) | BSD-3-Clause and 0BSD, MIT, Zlib and CC0-1.0 components; see wheel licenses below |
| numpy `2.5.5` | [PyPI](https://pypi.org/project/numpy/2.5.5/) | BSD-3-Clause and 0BSD, MIT, Zlib and CC0-1.0 components; see wheel licenses below |
| NumPy native libraries | The applicable NumPy wheel's `.dist-info/licenses/LICENSE.txt`; [OpenBLAS](https://github.com/OpenMathLib/OpenBLAS), [LAPACK](https://github.com/Reference-LAPACK/lapack), [GCC runtimes](https://gcc.gnu.org/onlinedocs/libgfortran/) | BSD-3-Clause, BSD-3-Clause-Open-MPI, GPL-3.0-or-later with GCC-exception-3.1, respectively |
| onnx-asr `0.13.0` | [PyPI](https://pypi.org/project/onnx-asr/0.13.0/); [upstream source](https://github.com/istupakov/onnx-asr) | MIT |
| onnxruntime `1.32.0` | [PyPI](https://pypi.org/project/onnxruntime/1.32.0/); wheel `onnxruntime/LICENSE` and `onnxruntime/ThirdPartyNotices.txt` | MIT; wheel preserves its bundled component notices |
| packaging `26.4` | [PyPI](https://pypi.org/project/packaging/26.4/) | Apache-2.0 OR BSD-2-Clause |
| protobuf `7.37.1` | [PyPI](https://pypi.org/project/protobuf/7.37.1/) | BSD-3-Clause |
| pyyaml `6.0.5` | [PyPI](https://pypi.org/project/pyyaml/6.0.5/), with [LibYAML](https://github.com/yaml/libyaml) for native bindings | MIT (both) |
| tqdm `4.70.2` | [PyPI](https://pypi.org/project/tqdm/4.70.2/) | MPL-2.0 AND MIT |
| truststore `0.10.5` | [PyPI](https://pypi.org/project/truststore/0.10.5/) | MIT |
| typing-extensions `4.16.0` | [PyPI](https://pypi.org/project/typing-extensions/4.16.0/) | PSF-2.0 |

## Downloaded models

These revisions are the upstream snapshots inspected for the audit. They are not new pins: the dependencies select `main` for the bundled Parakeet models. No voice-activity model is selected by either recognizer; Cantrip detects/trims silence in [`internal/audio`](../internal/audio/audio.go). An operator who overrides the Linux server's model or supplies a custom recognizer must review that model separately.

| Model and variant | Reviewed snapshot and source | License |
| --- | --- | --- |
| NVIDIA Parakeet TDT 0.6B v3 (source weights, not downloaded directly) | [NVIDIA model card](https://huggingface.co/nvidia/parakeet-tdt-0.6b-v3/tree/541d1f99c6b0c3cd0b11a95167540bb8edefd82b) | CC BY 4.0, NVIDIA |
| Linux ONNX int8 (default) | [Ivan Stupakov's ONNX conversion](https://huggingface.co/istupakov/parakeet-tdt-0.6b-v3-onnx/tree/2b137ccbd5ba5421c1e1391a227af0ab94a9beb5), `nemo-parakeet-tdt-0.6b-v3`; quantized encoder and decoder/joint, `nemo128.onnx` and vocabulary | CC BY 4.0, NVIDIA and ONNX conversion by Ivan Stupakov |
| Linux ONNX FP32 and FP16 (explicit quantization overrides) | [Same ONNX snapshot](https://huggingface.co/istupakov/parakeet-tdt-0.6b-v3-onnx/tree/2b137ccbd5ba5421c1e1391a227af0ab94a9beb5), unquantized encoder/decoder and encoder data or `*.fp16.onnx` encoder/decoder | CC BY 4.0, NVIDIA and ONNX conversion by Ivan Stupakov |
| Mac Core ML `.v3`, default int8 encoder | [FluidInference Core ML conversion](https://huggingface.co/FluidInference/parakeet-tdt-0.6b-v3-coreml/tree/7dd20fe6b1797d35f5e3307e8b1732d9a178edfe), `Encoder`, `Preprocessor`, `Decoder`, `JointDecisionv3` Core ML models and Parakeet v3 vocabulary | CC BY 4.0, NVIDIA and Core ML conversion by FluidInference |

## External runtime and packaging components

Cantrip does not repackage these tools. Arch installs package dependencies with their distribution licenses; Apple supplies macOS libraries. Optional tools and package managers are installed separately.

| Component | Source | License / terms |
| --- | --- | --- |
| bash | [GNU Bash](https://www.gnu.org/software/bash/) | GPL-3.0-or-later |
| coreutils | [GNU Coreutils](https://www.gnu.org/software/coreutils/) | GPL-3.0-or-later; GFDL-1.3-or-later documentation |
| curl | [curl license](https://curl.se/docs/copyright.html) | curl license |
| glibc | [GNU C Library](https://www.gnu.org/software/libc/) | LGPL-2.1-or-later; GPL-2.0-or-later components |
| hicolor-icon-theme | [Default icon theme](https://gitlab.freedesktop.org/xdg/default-icon-theme) | GPL-2.0-or-later |
| Hyprland | [Hyprland](https://github.com/hyprwm/Hyprland) | BSD-3-Clause |
| jq | [jq](https://github.com/jqlang/jq) | MIT |
| libnotify (`notify-send`) | [GNOME libnotify](https://gitlab.gnome.org/GNOME/libnotify) | LGPL-2.1-or-later |
| libpulse (`pactl`, `parec`, `paplay`) | [PulseAudio](https://www.freedesktop.org/wiki/Software/PulseAudio/) | LGPL-2.1-or-later (Arch libpulse) |
| CPython | [Python terms](https://docs.python.org/3/license.html) | PSF-2.0 and Python's bundled license notices |
| Quickshell | [Quickshell](https://quickshell.org/); [source](https://git.outfoxxed.me/quickshell/quickshell) | LGPL-3.0-only |
| Qt 6 Shader Tools (`qsb`) | [Qt licenses and attributions](https://doc.qt.io/qt-6/qtshadertools-index.html#licenses-and-attributions) | LGPL-3.0-only / GPL-3.0-only or Qt commercial terms; `qsb` uses Qt GPL exception and has upstream bundled notices |
| systemd | [systemd](https://github.com/systemd/systemd) | LGPL-2.1-or-later with GPL-2.0-or-later, CC0-1.0 and MIT-0 components |
| uv | [uv](https://github.com/astral-sh/uv) | MIT OR Apache-2.0 |
| wl-clipboard | [wl-clipboard](https://github.com/bugaevc/wl-clipboard) | GPL-3.0-or-later |
| wtype | [wtype](https://github.com/atx/wtype) | MIT |
| PulseAudio-compatible PipeWire service (optional OS alternative) | [PipeWire](https://pipewire.org/) | MIT for Arch pipewire-pulse |
| Omarchy (optional desktop integration) | [Omarchy](https://github.com/omacom/omarchy) | MIT |
| glslangValidator (optional Mac theme compiler) | [glslang](https://github.com/KhronosGroup/glslang/blob/main/LICENSE.txt) | BSD-2-Clause, BSD-3-Clause, MIT, Apache-2.0 and other component terms in the upstream notices |
| SPIRV-Cross (optional Mac theme translation) | [SPIRV-Cross](https://github.com/KhronosGroup/SPIRV-Cross/blob/main/LICENSE) | Apache-2.0 |
| Homebrew and yay (installation tools) | [Homebrew](https://github.com/Homebrew/brew), [yay](https://github.com/Jguer/yay) | BSD-2-Clause (Homebrew), GPL-3.0 (yay) |
