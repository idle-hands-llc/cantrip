#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=scripts/release/common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

prepare_aur() (
  if (($# != 1)); then
    release_error 'usage: prepare-aur.sh TAG'
    return 2
  fi
  local tag=$1 scratch source_sha placeholder image
  release_tag "$tag"
  image=$(release_arch_image)
  if [[ $candidate == true ]]; then
    release_error 'AUR publication is only for stable releases'
    return 1
  fi
  : "${GITHUB_OUTPUT:?}"
  scratch=$(mktemp -d)
  trap 'rm -rf -- "$scratch"' EXIT
  source_sha=$(release_source_sha256 "$tag" "$scratch")
  printf -v placeholder '%064d' 0
  release_render "$tag" "$placeholder" "$source_sha" "$scratch"
  tar -C "$scratch" -cf - PKGBUILD cantrip.install |
    docker run --rm -i --platform linux/amd64 "$image" bash -euc '
      useradd --create-home builder
      tar -xf - -C /home/builder
      chown -R builder:builder /home/builder
      cd /home/builder
      exec runuser -u builder -- makepkg --printsrcinfo
    ' > "$scratch/.SRCINFO"
  {
    printf 'source_sha=%s\n' "$source_sha"
    printf 'pkgbuild=%s\n' "$(base64 < "$scratch/PKGBUILD" | tr -d '\n')"
    printf 'srcinfo=%s\n' "$(base64 < "$scratch/.SRCINFO" | tr -d '\n')"
  } >> "$GITHUB_OUTPUT"
)

prepare_aur "$@"
