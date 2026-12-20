#!/usr/bin/env bash
# Update cantrip from this checkout: fast-forward main, rebuild, and restart it.
set -euo pipefail

# Everything runs inside functions, so bash has read the whole script before `git pull` can
# change it.
main() {
  cd "$(dirname "${BASH_SOURCE[0]}")/.."

  local branch
  branch="$(git symbolic-ref --quiet --short HEAD || true)"
  if [ "$branch" != main ]; then
    echo "cantrip: $PWD is on ${branch:-a detached HEAD}, not main; switch it to main to update" >&2
    exit 1
  fi
  if [ -n "$(git status --porcelain)" ]; then
    echo "cantrip: $PWD has uncommitted changes; commit or stash them to update" >&2
    exit 1
  fi

  local platform
  platform=$(uname -s)
  echo 'cantrip: do not dictate during the update'
  case "$platform" in
    Darwin)
      # shellcheck source=macos/scripts/setup.sh
      source macos/scripts/setup.sh
      mac_preflight ;;
    Linux)
      # shellcheck source=scripts/linux.sh
      source scripts/linux.sh
      linux_require_idle "${1:-}" ;;
    *)
      echo "cantrip: can't update on $platform" >&2
      exit 1 ;;
  esac

  git pull --ff-only --quiet
  if [ "$(git rev-parse HEAD)" != "$(git rev-parse '@{u}')" ]; then
    echo "cantrip: $PWD has commits on main that aren't upstream; push or drop them to update" >&2
    exit 1
  fi

  echo "cantrip: building $(git rev-parse --short HEAD)"
  case "$platform" in
    Darwin) bash macos/scripts/setup.sh update ;;
    Linux) update_linux ;;
  esac
}

update_linux() {
  make build
  make install-built
  restart_bar_for_new_panel
  if systemctl --user is-enabled --quiet cantrip-asr.service 2>/dev/null; then
    make install-local-asr
  fi
}

# The Omarchy bar keeps the panel it loaded at startup, even across plugin reloads, so restart it
# when the panel differs from the one the last restart loaded.
restart_bar_for_new_panel() {
  command -v omarchy-restart-shell >/dev/null || return 0
  local stamp="${XDG_STATE_HOME:-$HOME/.local/state}/cantrip/bar-panel" panel
  panel="$(git rev-parse HEAD:omarchy-plugin)"
  [ "$(cat "$stamp" 2>/dev/null)" != "$panel" ] || return 0
  echo "cantrip: restarting the Omarchy bar to load the new panel"
  if omarchy-restart-shell; then
    { mkdir -p "$(dirname "$stamp")" && echo "$panel" >"$stamp"; } ||
      echo "cantrip: couldn't record the bar restart in $stamp" >&2
  else
    echo "cantrip: run omarchy-restart-shell to see the new panel" >&2
  fi
}

main "$@"
