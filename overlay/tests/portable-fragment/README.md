# Portable fragment renderer proof

Run from the repository root. These checks use the same embedded v1 source
assembly and compiler adapters as the application, and never launch Cantrip.
`portable-guide.frag` exercises every public field and helper. The pixel probe
uses a 64×48 logical display at 2× scale, an asymmetric target rect, a fractional
opacity, palette colors, cubic waveform samples including both endpoints, and a
noise term. Expected 8-bit samples in `portable-pixels.tsv` come from the shader
formula at pixel centers. Both tests allow ±3 per channel for GPU rounding.

The optional Go proof also compiles all 17 fork sources in
[`internal/themes/builtin`](../../../internal/themes/builtin) and exports their
artifacts into the same scratch directory. An exported `.msl` is a translation,
not proof of a native pipeline. On Linux, `make shader` builds the packaged
`bin/edge-glow.frag.qsb` from those same sources, using the existing `u_style`
indices. To compare the package to an earlier build, use two copies of the
fixed-URL fixture below, changing only `fragmentShader` and setting `u_style`
identically in each copy. Compare `grim` captures at nonzero level and fractional
opacity, including Horizon at index 0, before installing anything.

## Native Metal (including Command Line Tools)

Use a Mac with a Metal device and the optional `glslangValidator` and
`spirv-cross` executables already installed. This checks actual Metal library and
pipeline creation, draws into a texture with the built-in vertex function, and
checks premultiplied RGBA over transparent and over an opaque background. It also
checks GLSL source diagnostics, native compilation errors and native link errors.

```bash
set -eo pipefail
out=$(mktemp -d)
CANTRIP_THEME_PROOF_DIR="$out" go test -v ./internal/themes | tee "$out/compiler.log"
swiftc -swift-version 5 macos/Sources/CantripApp/GlowPipeline.swift \
  macos/Tests/PortableFragmentProof.swift -o "$out/metal-proof"
"$out/metal-proof" macos/Sources/CantripApp/EdgeGlow.metal "$out" \
  internal/themes/testdata/portable-pixels.tsv | tee "$out/metal.log"
```

## Real qsb and Quickshell on isolated Wayland

This uses Docker with a Fedora 44 Linux/arm64 container, no host mounts or live
sockets. `sway` uses a disposable headless output; Quickshell uses Qt Quick's
OpenGL renderer with software Mesa. The QML binds the real ShaderEffect
properties and loads a fixed qsb URL, rather than looking up the installed
overlay or reading a daemon connection. Run the commands in Bash with
`set -eo pipefail`; keep the scratch directory to inspect logs and the capture.
Use `GOARCH=amd64` instead if the Docker daemon is x86-64.

```bash
out=$(mktemp -d)
container=$(docker run -d --rm fedora:44 sleep infinity)
trap '
  status=$?
  docker cp "$container:/proof-home/." "$out/" || :
  docker stop "$container" >/dev/null || :
  exit "$status"
' EXIT
docker exec "$container" dnf -y --setopt=install_weak_deps=False \
  --disable-repo=fedora-cisco-openh264 install quickshell qt6-qtshadertools-devel mesa-dri-drivers sway grim
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c ./internal/themes -o "$out/themes.test"
docker exec "$container" install -d -m 755 /proof
docker cp "$out/themes.test" "$container:/proof/"
docker cp internal/themes/testdata "$container:/proof/testdata"
docker cp overlay/tests/portable-fragment/shell.qml "$container:/proof/"
docker exec -w /proof -e CANTRIP_THEME_PROOF_DIR=/proof "$container" ./themes.test -test.v | tee "$out/compiler.log"
docker exec "$container" /usr/lib64/qt6/bin/qsb -d /proof/portable-pixels.frag.qsb >"$out/qsb-dump.log"
docker exec "$container" chmod a+r /proof/portable-pixels.frag.qsb
docker exec "$container" setcap -r /usr/bin/sway
docker exec "$container" install -d -o 65534 -g 65534 -m 700 /proof-runtime /proof-home
isolated=(-u 65534:65534 -e HOME=/proof-home -e XDG_RUNTIME_DIR=/proof-runtime -e WAYLAND_DISPLAY=wayland-1)
docker exec "${isolated[@]}" -e WLR_BACKENDS=headless -e WLR_RENDERER=pixman -e WLR_LIBINPUT_NO_DEVICES=1 -d \
  "$container" sh -c 'exec sway -c /dev/null -d >/proof-home/sway.log 2>&1'
sleep 1
docker exec "${isolated[@]}" "$container" sh -c 'swaymsg -s /proof-runtime/sway-ipc.*.sock output HEADLESS-1 mode 128x96 scale 2'
docker exec "${isolated[@]}" -e QT_QPA_PLATFORM=wayland -e LIBGL_ALWAYS_SOFTWARE=1 -e QSG_INFO=1 -d \
  "$container" sh -c 'exec quickshell -p /proof/shell.qml >/proof-home/quickshell.log 2>&1'
sleep 2
docker exec "${isolated[@]}" "$container" grim -t ppm /proof-home/pixels.ppm
docker cp "$container:/proof-home/pixels.ppm" "$out/"
python3 overlay/tests/portable-fragment/check-pixels.py "$out/pixels.ppm" \
  internal/themes/testdata/portable-pixels.tsv | tee "$out/pixels.log"
```
