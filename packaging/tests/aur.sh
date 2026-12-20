#!/usr/bin/env bash
set -euo pipefail

check_aur() (
  local scratch sha
  local tag=v0.1.0 version=0.1.0
  scratch=$(mktemp -d /tmp/cantrip-packaging.XXXXXX)
  trap 'rm -rf -- "$scratch"' EXIT

  git archive --format=tar --prefix="cantrip-$version/" HEAD | gzip -n > "$scratch/cantrip-$version.tar.gz"
  sha=$(shasum -a 256 "$scratch/cantrip-$version.tar.gz")
  # The cask is not installed here; only the source checksum is exercised.
  bash packaging/render.sh "$tag" "${sha%% *}" "${sha%% *}" "$scratch"
  cp packaging/tests/archlinux.sh "$scratch/"
  tar -C "$scratch" -cf - . | docker run --rm -i --platform linux/amd64 -e "HOST_ARCH=$(uname -m)" \
    archlinux bash -c 'mkdir /input && tar -xf - -C /input && exec bash /input/archlinux.sh'
)

check_aur
