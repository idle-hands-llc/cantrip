#!/usr/bin/env bash
set -euo pipefail

check_render() {
  local renderer=$1 output=$2 tag=$3 version=$4 asset=$5 pkgver=$6
  local zip_sha=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  local source_sha=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  local repo=https://github.com/idle-hands-llc/cantrip
  bash "$renderer" "$tag" "$zip_sha" "$source_sha" "$output"
  grep -F "version \"$version\"" "$output/cantrip.rb"
  grep -F "sha256 \"$zip_sha\"" "$output/cantrip.rb"
  grep -F "url \"$repo/releases/download/$tag/$asset\"" "$output/cantrip.rb"

  bash -euo pipefail -c '
    source "$1"
    [[ $pkgver == "$2" ]] || { printf "unexpected pkgver: %s\n" "$pkgver" >&2; exit 1; }
    [[ ${source[0]} == "cantrip-${3#v}.tar.gz::$4/archive/refs/tags/$3.tar.gz" ]]
    [[ ${sha256sums[0]} == "$5" ]]
    [[ -f ${1%/*}/$install ]]
  ' _ "$output/PKGBUILD" "$pkgver" "$tag" "$repo" "$source_sha"
}

main() (
  local renderer scratch
  renderer=$(dirname -- "${BASH_SOURCE[0]}")/../render.sh
  scratch=$(mktemp -d)
  trap 'rm -rf -- "$scratch"' EXIT
  check_render "$renderer" "$scratch/rc/Casks" v0.1.0-rc.1 0.1.0-rc.1 Cantrip-0.1.0-rc.1-arm64.zip 0.1.0rc1
  check_render "$renderer" "$scratch/stable/Casks" v0.1.0 0.1.0 Cantrip-0.1.0-arm64.zip 0.1.0
  if [[ ${1:-} == --brew-style ]]; then
    brew style "$scratch/rc/Casks/cantrip.rb" "$scratch/stable/Casks/cantrip.rb"
  fi
)

main "$@"
