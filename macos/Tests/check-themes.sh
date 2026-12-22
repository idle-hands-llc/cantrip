#!/usr/bin/env bash
set -euo pipefail

# Run from the repository root. Never connect to a live socket.
for key in $(env | sed -nE 's/^(CANTRIP_[^=]*)=.*/\1/p'); do unset "$key"; done
scratch=$(mktemp -d /tmp/mm5.XXXXXX)
trap 'rm -rf "$scratch"' EXIT
mkdir -m 700 "$scratch/h" "$scratch/t"
export HOME="$scratch/h" TMPDIR="$scratch/t" XDG_RUNTIME_DIR="$scratch/t"
export XDG_CACHE_HOME="$HOME/cache" XDG_CONFIG_HOME="$HOME/config" XDG_STATE_HOME="$HOME/state"
export GOCACHE="$scratch/go-cache" GOMODCACHE="$scratch/go-mod" CLANG_MODULE_CACHE_PATH="$scratch/modules"
go build -modcacherw -o "$scratch/cantrip" ./cmd/cantrip
sources=$("$scratch/cantrip" theme path)
"$scratch/cantrip" paths --json > "$scratch/paths.json"
cache=$(plutil -extract themes_cache_dir raw -o - "$scratch/paths.json")
prepare() {
    local name=$1
    "$scratch/cantrip" config set glow_style "custom/$name"
    cp "$cache/$name".*.msl "$scratch/$name.frag.msl"
}
for name in portable-guide portable-pixels; do
    install -m 600 "internal/themes/testdata/$name.frag" "$sources/$name.frag"
    prepare "$name"
done
builtins=$("$scratch/cantrip" theme list --json | jq -er '.builtin_styles[] | select(.thumbnail).id')
forks=()
while IFS= read -r id; do
    "$scratch/cantrip" theme fork "$id" "$id"
    prepare "$id"
    forks+=("$id")
done <<< "$builtins"
swiftc -swift-version 5 -parse-as-library -D THEME_SWAP_PROOF macos/Sources/CantripApp/{GlowPipeline,OverlayThemes}.swift \
    macos/Tests/{PortableFragmentProof,ThemeSwapProof}.swift -o "$scratch/metal-proof"
"$scratch/metal-proof" macos/Sources/CantripApp/EdgeGlow.metal "$scratch" internal/themes/testdata/portable-pixels.tsv --hot-swap "${forks[@]}"
swiftc -swift-version 5 -parse-as-library macos/Sources/CantripApp/ThemePicker.swift \
    macos/Tests/ThemePickerProof.swift -o "$scratch/picker-proof"
"$scratch/picker-proof" "$scratch/cantrip" "$scratch/paths.json"
