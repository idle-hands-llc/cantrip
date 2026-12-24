#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=scripts/release/common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"
# shellcheck source=macos/scripts/bundle.sh
source "$release_root/macos/scripts/bundle.sh"

release_xcode() {
  local app candidate version
  if swift_has_required_version; then return; fi
  while IFS=$'\t' read -r version candidate; do
    if DEVELOPER_DIR="$candidate" swift_has_required_version; then
      export DEVELOPER_DIR="$candidate"
      return
    fi
  done < <(
    for app in /Applications/Xcode*.app; do
      if version=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist" 2>/dev/null); then
        printf '%s\t%s\n' "$version" "$app/Contents/Developer"
      fi
    done | sort -Vr
  )
  release_error 'no installed Xcode with Swift 6.2 or newer; install Xcode 26 or newer'
  return 1
}

verify_release_app() {
  local app=$1 scratch=$2 tag=$3 notice excluded reported
  for notice in LICENSE THIRD_PARTY_NOTICES.md; do
    cmp "$release_root/$notice" "$app/Contents/Resources/$notice"
  done
  reported=$("$app/Contents/MacOS/cantrip" --version)
  if [[ $reported != "cantrip ${tag#v}" ]]; then
    release_error "app reports '$reported', expected 'cantrip ${tag#v}'"
    return 1
  fi
  excluded=$(find "$app" \( -iname '*lexicon*' -o -iname '*tts*.bundle' -o -iname '*diariz*' -o -iname '*nemotextprocessing*' -o -iname '*text_processing_rs*' \) -print)
  xcrun nm -j "$app/Contents/MacOS/CantripApp" > "$scratch/host-symbols"
  if [[ -n $excluded ]] || grep -q '^_nemo_' "$scratch/host-symbols"; then
    release_error 'app contains excluded TTS, diarization or NeMo text-processing components'
    return 1
  fi
}

release_sign() (
  local scratch=$1 output=$2 number=$3 tag=$4 password keychain identity list entry
  local -a search=()
  keychain="$scratch/signing.keychain-db"
  password=$(openssl rand -hex 24)
  printf '%s' "$RELEASE_DEVELOPER_ID_P12" | base64 -D > "$scratch/developer-id.p12"
  security create-keychain -p "$password" "$keychain"
  # codesign --keychain finds the identity, but builds its certificate chain from the user's keychain search list.
  # Deleting the keychain on exit also removes it from that list.
  list=$(security list-keychains -d user)
  while IFS= read -r entry; do
    [[ $entry == *\"* ]] || continue
    entry=${entry#*\"}
    search+=("${entry%\"}")
  done <<< "$list"
  security list-keychains -d user -s "$keychain" ${search[@]+"${search[@]}"}
  security set-keychain-settings -lut 3600 "$keychain"
  security unlock-keychain -p "$password" "$keychain"
  security import "$scratch/developer-id.p12" -k "$keychain" -P "$RELEASE_DEVELOPER_ID_PASSWORD" -T /usr/bin/codesign
  security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$keychain"
  identity=$(security find-identity -v -p codesigning "$keychain" |
    awk '/"Developer ID Application:/ { identity = $2; count++ } END { if (count == 1) print identity; else exit 1 }')
  unset RELEASE_DEVELOPER_ID_P12 RELEASE_DEVELOPER_ID_PASSWORD RELEASE_NOTARY_KEY_BASE64 RELEASE_NOTARY_KEY_ID RELEASE_NOTARY_ISSUER_ID
  bash "$release_root/macos/scripts/bundle.sh" --release "$identity" "$keychain" "$output" "${tag#v}" "$number"
)

release_notarize() {
  local scratch=$1 app=$2
  printf '%s' "$RELEASE_NOTARY_KEY_BASE64" | base64 -D > "$scratch/notary.p8"
  ditto -c -k --keepParent "$app" "$scratch/notarize.zip"
  xcrun notarytool submit "$scratch/notarize.zip" --key "$scratch/notary.p8" \
    --key-id "$RELEASE_NOTARY_KEY_ID" --issuer "$RELEASE_NOTARY_ISSUER_ID" \
    --wait --timeout 25m --output-format json > "$scratch/notary.json"
  if ! jq -e '.status == "Accepted"' "$scratch/notary.json" >/dev/null; then
    cat "$scratch/notary.json" >&2
    release_error 'notarization was not accepted'
    return 1
  fi
  xcrun stapler staple "$app"
  xcrun stapler validate "$app"
}

build_release() (
  local dry_run=false
  if [[ ${1:-} == --dry-run ]]; then dry_run=true; shift; fi
  if (($# != 4)); then
    release_error 'usage: build.sh [--dry-run] TAG RUN_NUMBER CHANGELOG OUTPUT_DIR'
    return 2
  fi
  local tag=$1 number=$2 changelog=$3 output=$4 scratch source_sha zip_sha
  release_tag "$tag"
  if [[ ! $number =~ ^[1-9][0-9]*$ ]]; then
    release_error "invalid workflow run number: $number"
    return 2
  fi
  release_xcode
  mkdir -p -- "$output"
  output=$(cd "$output" && pwd -P)
  release_notes "$base_version" "$changelog" > "$output/notes.md"
  scratch=$(mktemp -d)
  trap 'if [[ -f $scratch/signing.keychain-db ]]; then security delete-keychain "$scratch/signing.keychain-db" || true; fi; rm -rf -- "$scratch"' EXIT
  # mktemp protects credentials; the distributed bundle must be readable by other users.
  umask 022
  if [[ $dry_run == true ]]; then
    bash "$release_root/macos/scripts/bundle.sh" --ad-hoc "$output" "${tag#v}" "$number"
    git -C "$release_root" archive HEAD | gzip -n > "$scratch/source.tar.gz"
    source_sha=$(release_sha256 "$scratch/source.tar.gz")
  else
    : "${RELEASE_DEVELOPER_ID_P12:?}" "${RELEASE_DEVELOPER_ID_PASSWORD:?}"
    : "${RELEASE_NOTARY_KEY_BASE64:?}" "${RELEASE_NOTARY_KEY_ID:?}" "${RELEASE_NOTARY_ISSUER_ID:?}"
    source_sha=${SOURCE_SHA256:-}
    if [[ -z $source_sha ]]; then source_sha=$(release_source_sha256 "$tag" "$scratch"); fi
    release_sign "$scratch" "$output" "$number" "$tag"
  fi
  verify_release_app "$output/Cantrip.app" "$scratch" "$tag"
  if [[ $dry_run != true ]]; then release_notarize "$scratch" "$output/Cantrip.app"; fi
  ditto -c -k --sequesterRsrc --keepParent "$output/Cantrip.app" "$output/$asset"
  (cd "$output" && shasum -a 256 "$asset" > "$asset.sha256")
  read -r zip_sha _ < "$output/$asset.sha256"
  release_render "$tag" "$zip_sha" "$source_sha" "$output"
)

build_release "$@"
