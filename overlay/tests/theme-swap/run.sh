#!/usr/bin/env bash
# From the worktree root. No host mounts, installed assets, audio or live sockets.
set -euo pipefail
for key in ${!CANTRIP@}; do unset "$key"; done
out=${1:-$(mktemp -d)}
mkdir -p "$out/home" "$out/tmp"
out=$(CDPATH='' cd -- "$out" && pwd -P)
printf 'Linux theme proof logs: %s\n' "$out"
docker_cmd=(docker --context rancher-desktop)
container=$("${docker_cmd[@]}" run -d --rm fedora:44 sleep infinity)
cleanup() {
  "${docker_cmd[@]}" cp "$container:/proof-home/overlay.log" "$out/" 2>/dev/null || :
  "${docker_cmd[@]}" cp "$container:/proof-home/sway.log" "$out/" 2>/dev/null || :
  "${docker_cmd[@]}" cp "$container:/picker-home/events" "$out/picker-events.log" 2>/dev/null || :
  "${docker_cmd[@]}" cp "$container:/picker-home/screenshots/." "$out/" 2>/dev/null || :
  "${docker_cmd[@]}" stop "$container" >/dev/null
}
trap cleanup EXIT
arch=$("${docker_cmd[@]}" exec "$container" uname -m)
case $arch in aarch64) arch=arm64;; x86_64) arch=amd64;; *) exit 1;; esac
# shellcheck disable=SC2016 # DNF expands the release and architecture variables.
"${docker_cmd[@]}" exec "$container" dnf -y --setopt=install_weak_deps=False --disable-repo=fedora-cisco-openh264 \
  --setopt=fedora.metalink= --setopt=updates.metalink= \
  --setopt='fedora.baseurl=https://dl.fedoraproject.org/pub/fedora/linux/releases/$releasever/Everything/$basearch/os/' \
  --setopt='updates.baseurl=https://dl.fedoraproject.org/pub/fedora/linux/updates/$releasever/Everything/$basearch/' \
  install quickshell qt6-qtdeclarative-devel qt6-qtshadertools-devel mesa-dri-drivers sway grim python3-pillow jq make gcc-c++ uv tar >"$out/packages.log" 2>&1
build() {
  HOME="$out/home" TMPDIR="$out/tmp" GOCACHE="$out/go-cache" GOMODCACHE="$out/go-mod" \
    GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -o "$out/$1" "./cmd/$1"
}
build cantrip
build glow-shader
"${docker_cmd[@]}" cp "$out/glow-shader" "$container:/glow-shader"
"${docker_cmd[@]}" exec "$container" /glow-shader /packaged.qsb
"${docker_cmd[@]}" exec "$container" setcap -r /usr/bin/sway
"${docker_cmd[@]}" exec "$container" install -d -o 65534 -g 65534 -m 700 /proof-runtime /proof-home
"${docker_cmd[@]}" exec "$container" mkdir -p /proof /cantrip-fixture-checkout/bin
"${docker_cmd[@]}" cp "$out/cantrip" "$container:/cantrip-fixture-checkout/bin/cantrip"
"${docker_cmd[@]}" cp overlay/tests/theme-swap/check.py "$container:/proof/check.py"
"${docker_cmd[@]}" cp overlay/tests/theme-swap/thumbnail.py "$container:/proof/thumbnail.py"
tar -cf - Makefile LICENSE THIRD_PARTY_NOTICES.md overlay/{shell.qml,GlowEffect.qml,cantrip-theme-render.cpp} omarchy-plugin/{manifest.json,*.qml} local-asr/{server.py,pyproject.toml,uv.lock} scripts/{linux,render-unit}.sh systemd packaging/linux/cantrip.{desktop,png} |
  "${docker_cmd[@]}" exec -i "$container" tar -xf - -C /cantrip-fixture-checkout
"${docker_cmd[@]}" exec -e BUILD_CHECKOUT="$PWD" "$container" sh -ec '
  install -m 644 /packaged.qsb /cantrip-fixture-checkout/bin/edge-glow.frag.qsb
  timeout 60s make -C /cantrip-fixture-checkout linux-renderer
  make -C /cantrip-fixture-checkout install DESTDIR=/stage PREFIX=/usr
  test -x /stage/usr/lib/cantrip/cantrip-theme-render
  mv /cantrip-fixture-checkout /moved-checkout
  ! grep -aF -e /cantrip-fixture-checkout -e "$BUILD_CHECKOUT" /stage/usr/bin/cantrip /stage/usr/lib/systemd/user/*.service >/dev/null'
isolated=("${docker_cmd[@]}" exec -u 65534:65534 -e THEME_PROOF_FIXTURE=1 -e HOME=/proof-home
  -e XDG_CONFIG_HOME=/proof-home/.config -e XDG_STATE_HOME=/proof-home/.local/state
  -e 'XDG_CACHE_HOME=/proof-home/cache #1' -e XDG_RUNTIME_DIR=/proof-runtime -e WAYLAND_DISPLAY=wayland-1)
"${docker_cmd[@]}" exec "$container" install -d -o 65534 -g 65534 -m 700 /fork-home
"${isolated[@]}" -e HOME=/fork-home -e XDG_CACHE_HOME=/fork-home/.cache -e XDG_CONFIG_HOME=/fork-home/.config \
  -e XDG_STATE_HOME=/fork-home/.local/state "$container" bash -e -o pipefail -c '
  cli=/stage/usr/bin/cantrip
  ids=$("$cli" theme list --json | jq -er ".builtin_styles[] | select(.thumbnail).id")
  for id in $ids; do
    "$cli" theme fork "$id" "$id"
    "$cli" theme check "custom/$id"
  done' 2>&1 | tee "$out/forks.log"
reject_helper() {
  local result
  if result=$("$@" 2>&1) || [[ "$result" != *'requires disposable fixture roots'* ]]; then
    printf 'expected fixture refusal, got: %s\n' "$result" >&2
    return 1
  fi
  printf '%s\n' "$result" | tee -a "$out/fixture-guards.log"
}
"${docker_cmd[@]}" exec "$container" install -d -o 65534 -g 65534 -m 700 /thumbnail-home /thumbnail-home/runtime
"${docker_cmd[@]}" exec -u 65534:65534 -e THEME_PROOF_FIXTURE=1 -e HOME=/thumbnail-home \
  -e XDG_RUNTIME_DIR=/thumbnail-home/runtime -e XDG_STATE_HOME=/thumbnail-home/state \
  -e XDG_CONFIG_HOME=/thumbnail-home/config -e XDG_CACHE_HOME=/thumbnail-home/cache \
  -e LIBGL_ALWAYS_SOFTWARE=1 -e GALLIUM_DRIVER=llvmpipe \
  "$container" env -u DISPLAY -u WAYLAND_DISPLAY -u WAYLAND_SOCKET python3 /proof/thumbnail.py | tee "$out/thumbnails.log"
reject_helper "${isolated[@]}" "$container" env -u THEME_PROOF_FIXTURE python3 /proof/check.py
reject_helper "${isolated[@]}" "$container" env HOME=/tmp python3 /proof/check.py
"${isolated[@]}" -d -e WLR_BACKENDS=headless -e WLR_RENDERER=pixman -e WLR_LIBINPUT_NO_DEVICES=1 \
  "$container" sh -c 'exec sway -c /dev/null >"$HOME/sway.log" 2>&1'
"${isolated[@]}" "$container" timeout 30s sh -ec '
  while :; do
    for ipc in "$XDG_RUNTIME_DIR"/sway-ipc.*.sock; do
      if [ -S "$ipc" ] && swaymsg -q -s "$ipc" output HEADLESS-1 mode 128x96; then exit 0; fi
    done
    sleep .05
  done' || { echo 'Sway IPC did not accept the proof output mode' >&2; exit 1; }
"${isolated[@]}" "$container" /stage/usr/bin/cantrip setup --prepare
"${isolated[@]}" -d -e QT_QPA_PLATFORM=wayland -e QSG_RHI_BACKEND=opengl -e LIBGL_ALWAYS_SOFTWARE=1 \
  "$container" sh -c 'exec quickshell -p /stage/usr/share/cantrip/overlay/shell.qml >"$HOME/overlay.log" 2>&1'
"${isolated[@]}" "$container" timeout 90s python3 /proof/check.py | tee "$out/pixels.log"

"${docker_cmd[@]}" cp omarchy-plugin/tests/theme-picker "$container:/picker"
"${docker_cmd[@]}" exec "$container" install -d -o 65534 -g 65534 -m 700 /picker-home /picker-home/state/cantrip /picker-home/screenshots
"${docker_cmd[@]}" exec "$container" install -m 644 /thumbnail-home/still.png /picker-home/still.png
"${docker_cmd[@]}" exec "$container" ln -s /stage/usr/share/cantrip/omarchy-plugin /picker/Cantrip
"${docker_cmd[@]}" exec "$container" install -m 755 /picker/fixture.py /stage/usr/bin/cantrip-picker-fixture
"${isolated[@]}" "$container" sh -ec '
  swaymsg -s /proof-runtime/sway-ipc.*.sock output HEADLESS-1 mode 1024x768
  swaymsg -s /proof-runtime/sway-ipc.*.sock "for_window [title=\"^Cantrip — Glow themes$\"] floating enable"'
picker=("${isolated[@]}" -e HOME=/picker-home -e XDG_CONFIG_HOME=/picker-home/.config
  -e XDG_STATE_HOME=/picker-home/state -e XDG_CACHE_HOME=/picker-home/.cache)
reject_helper "${picker[@]}" "$container" env -u THEME_PROOF_FIXTURE /stage/usr/bin/cantrip-picker-fixture fixture init
reject_helper "${isolated[@]}" -e HOME=/tmp "$container" /stage/usr/bin/cantrip-picker-fixture fixture init
"${picker[@]}" "$container" /stage/usr/bin/cantrip-picker-fixture fixture init
"${picker[@]}" -e QT_QPA_PLATFORM=wayland -e LIBGL_ALWAYS_SOFTWARE=1 \
  "$container" timeout 360s quickshell -p /picker/shell.qml 2>&1 | tee "$out/picker.log"
