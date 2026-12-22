#!/usr/bin/env bash
set -euo pipefail

# Run from the worktree root. Build only a disposable app, never run setup.
for key in $(env | sed -nE 's/^(CANTRIP_[^=]*)=.*/\1/p'); do unset "$key"; done
scratch=$(mktemp -d /tmp/cantrip-render.XXXXXX)
trap 'chmod -R u+w "$scratch"; rm -rf "$scratch"' EXIT
mkdir -m 700 "$scratch/home" "$scratch/run" "$scratch/artifacts"
export HOME="$scratch/home" XDG_RUNTIME_DIR="$scratch/run"
export XDG_CACHE_HOME="$HOME/cache" XDG_CONFIG_HOME="$HOME/config" XDG_STATE_HOME="$HOME/state"
bash macos/scripts/bundle.sh --ad-hoc "$scratch"
app="$scratch/Cantrip.app"
CANTRIP_RENDER_PROOF_APP="$app" go test ./cmd/cantrip -run '^TestBundledThemeRender$' -count=1 -timeout=3m -v

host="$app/Contents/MacOS/CantripApp"
request=internal/themes/testdata/render-v1.json
expect_status() {
    local status=0
    "$2" --render-theme < "$3" > "$scratch/stdout" 2> "$scratch/stderr" || status=$?
    if [[ $status != "$1" || -s "$scratch/stdout" || ! -s "$scratch/stderr" ]]; then
        printf 'renderer exit %s, expected %s with stderr only\n' "$status" "$1" >&2
        cat "$scratch/stderr" >&2
        return 1
    fi
}
jq '.schema = 2' "$request" > "$scratch/invalid.json"
expect_status 1 "$host" "$scratch/invalid.json"
cp "$host" "$scratch/CantripApp"
expect_status 2 "$scratch/CantripApp" "$request"
leaf=rejected.ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff.msl
(umask 077; printf 'this is not Metal;\n' > "$scratch/artifacts/$leaf")
jq --arg root "$scratch/artifacts" --arg leaf "$leaf" \
    'del(.builtin_index) | .custom = {cache_root: $root, leaf: $leaf}' "$request" > "$scratch/rejected.json"
expect_status 3 "$host" "$scratch/rejected.json"
# A broken packaged shader is our fault, so it must not reject the custom theme.
cp -R "$app" "$scratch/Broken.app"
find "$scratch/Broken.app" -name EdgeGlow.metal -exec sh -c 'printf "this is not Metal;\n" > "$1"' _ {} \;
expect_status 2 "$scratch/Broken.app/Contents/MacOS/CantripApp" "$scratch/rejected.json"

cli="$app/Contents/MacOS/cantrip"
sources=$("$cli" theme path)
install -m 600 internal/themes/testdata/portable-pixels.frag "$sources/portable-pixels.frag"
"$cli" paths --json > "$scratch/paths.json"
swiftc -swift-version 5 -parse-as-library macos/Sources/CantripApp/ThemePicker.swift \
    macos/Tests/ThemePickerProof.swift -o "$scratch/picker-proof"
"$scratch/picker-proof" "$cli" "$scratch/paths.json"
