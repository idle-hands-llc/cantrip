#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=scripts/release/common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

# Builds the release's Arch package from the tag's source archive with the published PKGBUILD,
# and keeps it only if the package checks in packaging/tests/archlinux.sh pass.
build_linux() (
  local source=''
  if [[ ${1:-} == --source ]]; then
    source=${2:?}
    shift 2
  fi
  if (($# != 2)); then
    release_error 'usage: build-linux.sh [--source ARCHIVE] TAG OUTPUT_DIR'
    return 2
  fi
  local tag=$1 output=$2 scratch archive source_sha placeholder image
  release_tag "$tag"
  image=$(release_arch_image)
  mkdir -p -- "$output"
  output=$(cd "$output" && pwd -P)
  scratch=$(mktemp -d)
  trap 'rm -rf -- "$scratch"' EXIT
  # makepkg expects the source under the name the PKGBUILD gives it.
  archive="$scratch/cantrip-${tag#v}.tar.gz"
  if [[ -n $source ]]; then
    cp -- "$source" "$archive"
    source_sha=$(release_sha256 "$archive")
  else
    source_sha=$(release_source_sha256 "$tag" "$scratch")
    mv -- "$scratch/source.tar.gz" "$archive"
  fi
  # The package does not depend on the Mac zip's checksum.
  printf -v placeholder '%064d' 0
  release_render "$tag" "$placeholder" "$source_sha" "$scratch"
  cp -- "$release_root/packaging/tests/archlinux.sh" "$scratch/"
  mkdir "$scratch/package"
  tar -C "$scratch" -cf - PKGBUILD cantrip.install archlinux.sh "${archive##*/}" |
    docker run --rm -i --platform linux/amd64 -e "HOST_ARCH=$(uname -m)" -e EXPORT_DIR=/export "$image" \
      bash -c 'mkdir /input && tar -xf - -C /input && bash /input/archlinux.sh >&2 && tar -C /export -cf - .' |
    tar -xf - -C "$scratch/package"
  if [[ ! -s $scratch/package/$linux_asset ]]; then
    release_error "makepkg did not produce $linux_asset: $(ls -- "$scratch/package")"
    return 1
  fi
  mv -- "$scratch/package/$linux_asset" "$output/"
  (cd "$output" && shasum -a 256 "$linux_asset" > "$linux_asset.sha256")
)

build_linux "$@"
