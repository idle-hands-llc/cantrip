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

# Prints the one image in packaging/arch/Dockerfile that matches the version pattern.
release_image() {
  local pattern=$1 image
  image=$(sed -n 's/^FROM \([^ ]*\).*/\1/p' "$release_root/packaging/arch/Dockerfile" | grep -E -x "$pattern") || true
  if [[ -z $image || $image == *$'\n'* ]]; then
    release_error "packaging/arch/Dockerfile must name one image matching $pattern"
    return 1
  fi
  printf '%s\n' "$image"
}

# Pulls the Arch image that builds and checks the release package, checks that Arch's release
# pipeline signed it, and prints it by digest so later runs use exactly the verified image.
release_arch_image() {
  local image cosign ref
  # A dated build tag names one image; base and latest move with every build.
  image=$(release_image 'ghcr\.io/archlinux/archlinux:base-[0-9]{8}\.[0-9]+\.[0-9]+') || return
  cosign=$(release_image 'ghcr\.io/sigstore/cosign/cosign:v[0-9]+\.[0-9]+\.[0-9]+') || return
  docker pull --quiet --platform linux/amd64 "$image" > /dev/null || return
  ref=$(docker image inspect --format '{{index .RepoDigests 0}}' "$image") || return
  if ! docker run --rm "$cosign" verify "$ref" --certificate-oidc-issuer=https://gitlab.archlinux.org \
    --certificate-identity-regexp='^https://gitlab\.archlinux\.org/archlinux/archlinux-docker//\.gitlab-ci\.yml@refs/tags/v[0-9]+\.0\.[0-9]+$' \
    > /dev/null; then
    release_error "$ref is not signed by Arch's release pipeline"
    return 1
  fi
  printf 'cantrip: using %s\n' "$ref" >&2
  printf '%s\n' "$ref"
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

# Downloads the tag's source archive and prints its checksum, after checking that GitHub built it
# from the checked-out commit, so a tag moved after preflight cannot change the source.
release_source_sha256() (
  set -e
  local tag=$1 scratch=$2 url commit archived
  url=$(release_source_url "$tag")
  curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --output "$scratch/source.tar.gz" "$url"
  commit=$(git -C "$release_root" rev-parse HEAD)
  # git archive, which GitHub uses, records the commit an archive was made from. get-tar-commit-id stops reading
  # after the first header, so gzip's broken-pipe complaint is noise; a corrupt archive still fails the check.
  archived=$(gzip -dc "$scratch/source.tar.gz" 2>/dev/null | git get-tar-commit-id) || true
  if [[ $archived != "$commit" ]]; then
    release_error "the $tag source archive is from ${archived:-an unknown commit}, not $commit"
    return 1
  fi
  release_sha256 "$scratch/source.tar.gz"
)
