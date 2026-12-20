#!/usr/bin/env bash

release_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
release_repo=https://github.com/idle-hands-llc/cantrip

release_error() { printf 'cantrip: %s\n' "$*" >&2; return 1; }

# These variables are consumed by scripts that source this file.
# shellcheck disable=SC2034
release_tag() {
  local tag=$1
  if [[ ! $tag =~ ^v([0-9]+\.[0-9]+\.[0-9]+)(-rc\.[0-9]+)?$ ]]; then
    release_error "invalid release tag: $tag"
    return 1
  fi
  base_version=${BASH_REMATCH[1]}
  candidate=false
  pkgver=$base_version
  if [[ -n ${BASH_REMATCH[2]} ]]; then
    candidate=true
    pkgver+=rc${tag##*.}
  fi
  asset="Cantrip-${tag#v}-arm64.zip"
  # makepkg names the package from the PKGBUILD's pkgname, pkgver, pkgrel and arch.
  linux_asset="cantrip-$pkgver-1-x86_64.pkg.tar.zst"
}

release_notes() {
  local version=$1 changelog=$2
  if ! awk -v heading="## $version" '
    /^##[[:space:]]/ {
      if (found) exit
      if ($0 == heading) found = 1
      next
    }
    found { print }
    END { exit !found }
  ' "$changelog"; then
    release_error "missing changelog section for $version in $changelog"
  fi
}

# Prints the digest-pinned Arch image that builds and checks the release package.
release_arch_image() {
  local image
  image=$(sed -n 's/^FROM //p' "$release_root/packaging/arch/Dockerfile")
  if [[ ! $image =~ ^archlinux:[^@[:space:]]+@sha256:[a-f0-9]{64}$ ]]; then
    release_error "packaging/arch/Dockerfile must pin one archlinux image by digest"
    return 1
  fi
  printf '%s\n' "$image"
}

release_render() {
  bash "$release_root/packaging/render.sh" "$@"
}

release_sha256() {
  local digest
  digest=$(shasum -a 256 "$1") || return
  printf '%s\n' "${digest%% *}"
}

release_source_url() {
  printf '%s/archive/refs/tags/%s.tar.gz\n' "$release_repo" "$1"
}

release_source_sha256() (
  set -e
  local tag=$1 scratch=$2 url
  url=$(release_source_url "$tag")
  curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --output "$scratch/source.tar.gz" "$url"
  release_sha256 "$scratch/source.tar.gz"
)
