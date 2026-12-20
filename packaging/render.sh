#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=scripts/release/common.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/../scripts/release/common.sh"

render() {
  if (($# != 4)); then
    printf 'usage: %s TAG ZIP_SHA256 SOURCE_SHA256 OUTPUT_DIR\n' "$0" >&2
    return 2
  fi
  local tag=$1 zip_sha=$2 source_sha=$3 output=$4
  local version templates source_url
  # Set by release_tag; candidate and linux_asset are unused here.
  # shellcheck disable=SC2034
  local base_version candidate pkgver asset linux_asset
  templates=$(dirname -- "${BASH_SOURCE[0]}")
  release_tag "$tag" || return 2
  version=${tag#v}
  source_url=$(release_source_url "$tag")
  if [[ ! $zip_sha =~ ^[a-f0-9]{64}$ || ! $source_sha =~ ^[a-f0-9]{64}$ ]]; then
    printf 'cantrip: expected lowercase SHA-256 checksums for zip and source tarball\n' >&2
    return 2
  fi

  mkdir -p -- "$output"
  sed -e "s|@VERSION@|$version|g" \
    -e "s|@ZIP_URL@|$release_repo/releases/download/$tag/$asset|g" \
    -e "s|@ZIP_SHA256@|$zip_sha|g" "$templates/homebrew/cantrip.rb" > "$output/cantrip.rb"
  sed -e "s|@PKGVER@|$pkgver|g" -e "s|@VERSION@|$version|g" \
    -e "s|@SOURCE_URL@|$source_url|g" \
    -e "s|@SOURCE_SHA256@|$source_sha|g" "$templates/aur/PKGBUILD" > "$output/PKGBUILD"
  cp -- "$templates/aur/cantrip.install" "$output/cantrip.install"
}

render "$@"
