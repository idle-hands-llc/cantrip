#!/usr/bin/env bash
set -euo pipefail

# Runs the release's Arch package build against this checkout instead of a tag's source archive.
check_aur() (
  local scratch version=0.1.0
  scratch=$(mktemp -d /tmp/cantrip-packaging.XXXXXX)
  trap 'rm -rf -- "$scratch"' EXIT

  git archive --format=tar --prefix="cantrip-$version/" HEAD | gzip -n > "$scratch/cantrip-$version.tar.gz"
  bash scripts/release/build-linux.sh --source "$scratch/cantrip-$version.tar.gz" "v$version" "$scratch/out"
  (cd "$scratch/out" && shasum -a 256 -c "cantrip-$version-1-x86_64.pkg.tar.zst.sha256")
)

check_aur
