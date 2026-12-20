#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=scripts/release/common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

publish_channel() (
  local remote=$1 branch=$2 hostname=$3 fingerprint=$4 key=$5; shift 5
  local scratch=$1 tag=$2 output=$3; shift 3
  local clone="$scratch/checkout" known="$scratch/known_hosts" identity="$scratch/channel.key" file got
  trap 'rm -rf -- "$clone" "$known" "$identity"' EXIT
  printf '%s\n' "$key" > "$identity"
  ssh-keyscan -T 10 -t ed25519 "$hostname" > "$known"
  got=$(ssh-keygen -lf "$known" | awk '{print $2}' | sort -u)
  if [[ $got != "$fingerprint" ]]; then
    release_error "unexpected SSH host key for $hostname"
    return 1
  fi
  export GIT_SSH_COMMAND="ssh -F /dev/null -i '$identity' -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes -o StrictHostKeyChecking=yes -o HostKeyAlgorithms=ssh-ed25519 -o GlobalKnownHostsFile=/dev/null -o UserKnownHostsFile='$known'"
  git clone -- "$remote" "$clone"
  for file in "$@"; do
    mkdir -p -- "$(dirname "$clone/$file")"
    cp -- "$output/${file##*/}" "$clone/$file"
  done
  git -C "$clone" add -- "$@"
  git -C "$clone" -c user.name='Cantrip Release' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
    commit -m "Release $tag"
  git -C "$clone" push origin "HEAD:refs/heads/$branch"
)

publish_release() (
  local dry_run=false
  if [[ ${1:-} == --dry-run ]]; then dry_run=true; shift; fi
  if (($# != 2)); then
    release_error 'usage: publish.sh [--dry-run] TAG OUTPUT_DIR'
    return 2
  fi
  local tag=$1 output=$2 scratch file
  release_tag "$tag"
  output=$(cd "$output" && pwd -P)
  local -a files=(notes.md "$asset" "$asset.sha256" "$linux_asset" "$linux_asset.sha256" cantrip.rb PKGBUILD cantrip.install)
  if [[ $candidate == false && $dry_run == false ]]; then files+=(.SRCINFO); fi
  for file in "${files[@]}"; do
    if [[ ! -s $output/$file ]]; then
      release_error "release artifact missing or empty: $file"
      return 1
    fi
  done
  (cd "$output" && shasum -a 256 -c "$asset.sha256" "$linux_asset.sha256")
  if [[ $dry_run == true ]]; then
    if [[ $candidate == true ]]; then
      printf 'Would create GitHub prerelease %s (no channel updates).\n' "$tag"
    else
      printf 'Would publish GitHub release %s, verify the uploaded zip, then update the tap and AUR.\n' "$tag"
    fi
    return
  fi
  local tap_key aur_key checkout_commit remote_commit tag_ref="refs/tags/$tag"
  if [[ $candidate == false ]]; then
    tap_key=${RELEASE_TAP_SSH_KEY:?}
    # No AUR key means no AUR account yet: publish the release and tap, and say the AUR was skipped.
    aur_key=${RELEASE_AUR_SSH_KEY:-}
    unset RELEASE_TAP_SSH_KEY RELEASE_AUR_SSH_KEY
  fi
  checkout_commit=$(git rev-parse --verify HEAD)
  remote_commit=$(git ls-remote origin "$tag_ref" "$tag_ref^{}" | awk -v ref="$tag_ref" '
    $2 == ref { direct = $1 }
    $2 == ref "^{}" { peeled = $1 }
    END { print (peeled != "" ? peeled : direct) }
  ')
  if [[ $remote_commit != "$checkout_commit" ]]; then
    release_error "remote tag $tag points to ${remote_commit:-no commit}, expected $checkout_commit"
    return 1
  fi

  if [[ $candidate == true ]]; then
    gh release create "$tag" --verify-tag --prerelease --title "$tag" --notes-file "$output/notes.md" \
      "$output/$asset" "$output/$asset.sha256" "$output/$linux_asset" "$output/$linux_asset.sha256" \
      "$output/cantrip.rb" "$output/PKGBUILD" "$output/cantrip.install"
    return
  fi

  umask 077
  scratch=$(mktemp -d)
  trap 'rm -rf -- "$scratch"' EXIT
  gh release create "$tag" --verify-tag --draft --title "$tag" --notes-file "$output/notes.md"
  # The channel files ride along so a failed tap or AUR push can be finished by hand from the
  # release itself; a rerun would rebuild and re-sign a zip with a different checksum.
  gh release upload "$tag" "$output/$asset" "$output/$asset.sha256" "$output/$linux_asset" "$output/$linux_asset.sha256" \
    "$output/cantrip.rb" "$output/PKGBUILD" "$output/.SRCINFO" "$output/cantrip.install"
  mkdir "$scratch/verify"
  gh release download "$tag" --pattern "$asset" --dir "$scratch/verify"
  (cd "$scratch/verify" && shasum -a 256 -c "$output/$asset.sha256")
  gh release edit "$tag" --draft=false
  unset GH_TOKEN

  # Ed25519 fingerprints published by docs.github.com and aur.archlinux.org.
  publish_channel git@github.com:idle-hands-llc/homebrew-tap.git main github.com \
    'SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU' "$tap_key" \
    "$scratch" "$tag" "$output" Casks/cantrip.rb
  if [[ -z $aur_key ]]; then
    printf 'Skipped the AUR: the release environment has no RELEASE_AUR_SSH_KEY.\n' |
      tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
    return
  fi
  publish_channel ssh://aur@aur.archlinux.org/cantrip.git master aur.archlinux.org \
    'SHA256:RFzBCUItH9LZS0cKB5UE6ceAYhBD5C8GeOBip8Z11+4' "$aur_key" \
    "$scratch" "$tag" "$output" PKGBUILD .SRCINFO cantrip.install
)

publish_release "$@"
