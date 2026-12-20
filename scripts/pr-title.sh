#!/usr/bin/env bash
set -euo pipefail
# [A-Z] below means ASCII uppercase only.
export LC_ALL=C

# Checks a PR title against the Conventional Commits shape `type(scope)!: subject`. Squash
# merges use the PR title as the commit summary on `main`. The title arrives in $TITLE, never
# interpolated into the workflow script.
check_title() {
  local types='feat|fix|chore|docs|refactor|test|perf|build|ci|style|revert'
  local pattern="^($types)(\\([^()]+\\))?!?: (.+)$"
  : "${TITLE?}"
  if [[ ! $TITLE =~ $pattern ]]; then
    printf 'The PR title must look like "type(scope): subject", with an optional scope and "!",\n' >&2
    printf 'and a type from: %s.\n' "${types//|/, }" >&2
    return 1
  fi
  if [[ ${BASH_REMATCH[3]} =~ ^[A-Z] ]]; then
    printf 'The subject must not start with an uppercase letter, for example "fix(config): reject stale input".\n' >&2
    return 1
  fi
}

check_title
