#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=scripts/release/common.sh
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

preflight() {
  if (($# != 2)); then
    release_error 'usage: preflight.sh TAG CHANGELOG'
    return 2
  fi
  local tag=$1 changelog=$2 commit main tags earlier previous='' range changed=no
  local commits pr prs='' seen=false
  release_tag "$tag"
  commit=$(git rev-parse --verify "refs/tags/$tag^{commit}")
  main=$(git rev-parse --verify refs/remotes/origin/main)
  if ! git merge-base --is-ancestor "$commit" "$main"; then
    release_error "$tag ($commit) is not on main"
    return 1
  fi
  if [[ $(git rev-parse HEAD) != "$commit" ]]; then
    release_error "checkout does not match $tag ($commit)"
    return 1
  fi
  release_notes "$base_version" "$changelog" >/dev/null

  tags=$(git -c versionsort.suffix=-rc. tag --list --merged "$commit" --sort=-version:refname 'v*')
  while IFS= read -r earlier; do
    if [[ $earlier == "$tag" ]]; then
      seen=true
    elif [[ $seen == true ]] && (release_tag "$earlier" 2>/dev/null); then
      previous=$earlier
      break
    fi
  done <<< "$tags"
  range=$commit
  if [[ -n $previous ]]; then range="refs/tags/$previous..$commit"; fi
  if [[ -n $(git log -1 --format=%H "$range" -- .github/workflows/release.yml scripts/release/ macos/scripts/ packaging/) ]]; then
    changed=yes
  fi

  if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
    commits=$(git rev-list --first-parent --reverse "$range")
    while IFS= read -r pr; do
      [[ -n $pr ]] || continue
      pr=$(gh api "repos/${GITHUB_REPOSITORY:?}/commits/$pr/pulls" --paginate \
        --jq '.[] | select(.merged_at != null and .base.ref == "main") | "- #\(.number) \(.title)"')
      if [[ -n $pr ]]; then prs+="$pr"$'\n'; fi
    done <<< "$commits"
    {
      # shellcheck disable=SC2016 # Literal Markdown backticks.
      printf '## Release preflight: `%s`\n\nCommit: `%s`\n\n' "$tag" "$commit"
      printf 'Previous release tag: %s\n\nRelease procedure changed: %s\n\n' "${previous:-none}" "$changed"
      printf '### PRs merged since the previous release tag\n\n%s\n' "${prs:-None.}"
    } >> "$GITHUB_STEP_SUMMARY"
  else
    printf '%s %s\n' "$tag" "$commit"
  fi
  if [[ -n ${GITHUB_OUTPUT:-} ]]; then
    printf 'commit=%s\ncandidate=%s\n' "$commit" "$candidate" >> "$GITHUB_OUTPUT"
  fi
}

preflight "$@"
