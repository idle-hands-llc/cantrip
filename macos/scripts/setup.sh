#!/usr/bin/env bash
# Shared by make setup and the checkout updater. Paths refer to this persistent checkout.
# shellcheck source=macos/scripts/make-signing-cert.sh
source "$(dirname "${BASH_SOURCE[0]}")/make-signing-cert.sh"
# shellcheck source=macos/scripts/bundle.sh
source "$(dirname "${BASH_SOURCE[0]}")/bundle.sh"

MAC_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
MAC_BUILD="$MAC_DIR/build"
MAC_APP="$MAC_BUILD/Cantrip.app"
MAC_CLI="$MAC_APP/Contents/MacOS/cantrip"
MAC_LINK="$HOME/.local/bin/cantrip"
MAC_REQUIREMENT='identifier "dev.idlehands.cantrip"'

mac_error() { printf 'cantrip: %s\n' "$*" >&2; return 1; }

mac_prerequisites() {
  local os sdk tool missing=()
  [[ $(uname -s) == Darwin && $(uname -m) == arm64 ]] ||
    { mac_error 'setup requires macOS on Apple Silicon; use a native arm64 terminal, not Rosetta'; return 1; }
  os=$(sw_vers -productVersion) || return 1
  [[ $os =~ ^[0-9]+\.[0-9]+ && ${os%%.*} -ge 14 ]] ||
    { mac_error 'Cantrip requires macOS 14 or later'; return 1; }
  for tool in go git jq swift xcrun codesign security; do
    command -v "$tool" >/dev/null || missing+=("$tool")
  done
  if ((${#missing[@]})); then
    mac_error "missing prerequisites: ${missing[*]}. Install Go from https://go.dev/dl/ (see go.mod for the required version) and jq, for example with 'brew install jq'. For Apple build tools, install and select Command Line Tools or Xcode."
    return 1
  fi
  swift_has_required_version ||
    { mac_error 'Swift 6.2 or newer is required; check swift --version and select Xcode 26 or newer'; return 1; }
  sdk=$(xcrun --sdk macosx --show-sdk-path 2>/dev/null) && [[ $sdk == /* && -d $sdk ]] ||
    { mac_error 'a usable macOS SDK is required; check xcrun --sdk macosx --show-sdk-path and update or select Command Line Tools or Xcode'; return 1; }
}

mac_check_link() {
  local parent=${MAC_LINK%/*}
  if [[ ! -d $parent && ( -e $parent || -L $parent ) ]]; then
    mac_error "CLI link parent is not a directory: $parent; inspect it before retrying"
    return 1
  fi
  if [[ -e $MAC_LINK || -L $MAC_LINK ]]; then
    [[ -L $MAC_LINK && $(readlink "$MAC_LINK") == "$MAC_CLI" ]] ||
      mac_error "refusing to overwrite unrelated CLI path $MAC_LINK; inspect and move it yourself before retrying"
  fi
}

mac_check_targets() {
  local identity=$1
  mac_check_link || return 1
  if [[ -L $MAC_BUILD || -L $MAC_APP ]] || { [[ -e $MAC_BUILD ]] && [[ ! -d $MAC_BUILD ]]; }; then
    mac_error "refusing to use an unrelated build path for $MAC_APP"
    return 1
  fi
  if [[ -e $MAC_APP ]]; then
    if [[ ! -d $MAC_APP || ! -x $MAC_CLI ]]; then
      mac_error "refusing to replace an unrecognized app at $MAC_APP; inspect and move it yourself"
    elif [[ -z $identity ]] || ! codesign --verify -R "=$MAC_REQUIREMENT and certificate leaf = H\"$identity\"" "$MAC_APP"; then
      mac_error 'cannot verify the existing Cantrip.app with the login keychain identity. Restore the original identity. For a deliberate migration from an old ad-hoc build, quit Cantrip, move that bundle aside yourself, then rerun make setup. You may need to grant Microphone and Accessibility permissions again.'
    fi
  fi
}

# A reported idle phase counts only from the child of this checkout's running app.
# Without a running app/daemon, require no live state or leftover daemon socket.
mac_require_idle() {
  local cli=$1 app_pid daemon_pid status paths phase parent
  local unknown='daemon status is unknown; finish or cancel dictation if possible, then quit Cantrip from the menu bar before retrying. Inspect any remaining Cantrip process and only remove a stale socket after confirming no daemon is running'
  local sock=${CANTRIP_SOCK:-${XDG_RUNTIME_DIR:-${TMPDIR:-/tmp}/cantrip-$UID}/cantrip.sock}
  app_pid=$(pgrep -u "$UID" -x CantripApp) || [[ $? == 1 ]] || { mac_error "$unknown"; return 1; }
  daemon_pid=$(pgrep -u "$UID" -f '(^|/)cantrip serve( |$)') || [[ $? == 1 ]] || { mac_error "$unknown"; return 1; }
  if [[ -x $cli ]]; then
    status=$("$cli" status --json --no-health) || { mac_error "$unknown"; return 1; }
    if [[ $app_pid =~ ^[0-9]+$ && $daemon_pid =~ ^[0-9]+$ ]] &&
      [[ $(ps -ww -p "$app_pid" -o command=) == "$MAC_APP/Contents/MacOS/CantripApp" ]] &&
      parent=$(ps -p "$daemon_pid" -o ppid=) && [[ ${parent//[[:space:]]/} == "$app_pid" ]] &&
      phase=$(jq -er --arg pid "$daemon_pid" 'select(.daemon_running == true and (.state.pid | tostring) == $pid) | .state.phase' <<<"$status"); then
      case "$phase" in
        idle) printf '%s\n' "$app_pid"; return 0 ;;
        listening|transcribing|pasting|preview) mac_error "daemon is $phase; finish, cancel or stop preview before retrying"; return 1 ;;
      esac
    fi
    if ! jq -e '.daemon_running == false and .state == null' >/dev/null <<<"$status" ||
      ! paths=$("$cli" paths --json) || ! sock=$(jq -er '.daemon_sock | strings | select(length > 0)' <<<"$paths"); then
      mac_error "$unknown"
      return 1
    fi
  fi
  [[ -z $app_pid && -z $daemon_pid && ! -e $sock && ! -L $sock ]] || mac_error "$unknown"
}

mac_preflight() {
  mac_prerequisites || return 1
  MAC_IDENTITY=$(mac_signing_identity) || { mac_error 'cannot read the login keychain signing identity'; return 1; }
  mac_check_targets "$MAC_IDENTITY" || return 1
  mac_require_idle "$MAC_CLI" >/dev/null
}

mac_setup() {
  local mode=$1 identity expected pid cli i branch
  echo 'cantrip: keep this checkout in place. Do not dictate during setup or updates.'
  mac_preflight
  if [[ $mode == legacy-update && ! -d $MAC_APP ]]; then
    mac_error 'no existing Cantrip.app to update; run make setup for a first install'
    exit 1
  fi
  if [[ $mode == setup ]]; then
    branch=$(git -C "$MAC_DIR/.." symbolic-ref --quiet --short HEAD) || branch=
    if [[ $branch != main ]]; then
      echo 'cantrip: this checkout is not on main. The CLI links here, and make update requires main.' >&2
    fi
  fi
  identity=$MAC_IDENTITY
  if [[ -z $identity ]]; then
    if [[ $mode != setup ]]; then
      mac_error 'no signing identity found; run make setup for a first install'
      exit 1
    fi
    bash "$MAC_DIR/scripts/make-signing-cert.sh"
    identity=$(mac_signing_identity)
    [[ -n $identity ]] || { mac_error 'the new login keychain signing identity was not found'; exit 1; }
  fi

  mkdir -p "$MAC_BUILD"
  stage=$(mktemp -d "$MAC_BUILD/.setup.XXXXXX")
  trap mac_restore_previous_app EXIT
  bash "$MAC_DIR/scripts/bundle.sh" --identity "$identity" "$stage"
  cli="$stage/Cantrip.app/Contents/MacOS/cantrip"
  codesign --verify -R "=$MAC_REQUIREMENT and certificate leaf = H\"$identity\"" "$stage/Cantrip.app"
  mac_check_targets "$identity"

  if [[ ! -L $MAC_LINK ]]; then
    mkdir -p "${MAC_LINK%/*}"
    ln -s "$MAC_CLI" "${MAC_LINK%/*}" # No force; never treat the CLI path itself as a directory.
    trap 'mac_restore_previous_app remove-link' EXIT
  fi

  mac_require_idle "$cli" >/dev/null
  if [[ $mode == setup ]]; then
    expected=$("$cli" config init-local)
    if jq -e '.bundled == true' >/dev/null <<<"$expected"; then
      echo 'cantrip: first launch needs internet to download and compile Parakeet. Wait for READY in the menu before trying the shortcut.'
    else
      echo 'cantrip: keeping the configured recognizer and cleanup settings; setup does not check your provider.'
    fi
  fi

  # A setup-state write can fail; prepare before quitting or replacing the installed app.
  "$cli" setup --prepare
  pid=$(mac_require_idle "$cli")
  if [[ -n $pid ]]; then
    # Ask the verified AppKit process to quit normally, without Apple Events/Automation authorization.
    if ! osascript -l JavaScript -e 'function run(argv) {
      ObjC.import("AppKit");
      if (!$.NSRunningApplication.runningApplicationWithProcessIdentifier(Number(argv[0])).terminate) {
        throw Error("Cantrip did not accept the quit request");
      }
    }' "$pid"; then
      mac_error 'Quit Cantrip from the menu bar, then retry while idle'
      exit 1
    fi
    for ((i=0; i<20; i++)); do
      pgrep -u "$UID" -x CantripApp >/dev/null || break
      sleep 0.5
    done
  fi

  mac_check_targets "$identity"
  # Last live check after staging and any quit. A relaunch must not be mistaken for stopped.
  pid=$(mac_require_idle "$cli")
  [[ -z $pid ]] || { mac_error 'Quit Cantrip from the menu bar, then retry while idle'; exit 1; }
  if [[ -d $MAC_APP ]]; then mv "$MAC_APP" "$stage/previous.app"; fi
  mv "$stage/Cantrip.app" "$MAC_BUILD/"
  trap 'rm -rf "$stage"' EXIT

  # shellcheck disable=SC2016 # Print the PATH expression to add to the user's shell profile.
  echo 'cantrip: to use the CLI by name, add export PATH="$HOME/.local/bin:$PATH" to ~/.zprofile if needed.'
  if [[ $mode == setup ]]; then
    printf '%s\n' \
      'cantrip: allow Microphone (recording) and Accessibility (global shortcut and paste) in System Settings → Privacy & Security. If denied, enable them there, then quit and reopen Cantrip. Try the shortcut shown in the menu (default Control+Space) in a disposable text field.' \
      'cantrip: to uninstall, quit Cantrip, remove the CLI symlink if it points into this checkout, then remove macos/build/Cantrip.app. Config, recordings, cached models and the local signing identity are not removed automatically.'
  fi
  if [[ $mode != legacy-update ]] && ! open "$MAC_APP"; then
    mac_error "Cantrip.app was installed but did not open; try: open \"$MAC_APP\""
  fi
}

mac_restore_previous_app() {
  local keep_stage=
  if [[ -d $stage/previous.app ]]; then
    if [[ -e $MAC_APP || -L $MAC_APP ]] || ! mv "$stage/previous.app" "$MAC_APP"; then
      printf 'cantrip: previous app kept at %s/previous.app; restore it manually\n' "$stage" >&2
      keep_stage=1
    fi
  fi
  if [[ ${1:-} == remove-link && -L $MAC_LINK && $(readlink "$MAC_LINK") == "$MAC_CLI" ]]; then
    rm -f "$MAC_LINK"
  fi
  if [[ -z $keep_stage ]]; then rm -rf "$stage"; fi
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  set -euo pipefail
  case "$#:${1:-}" in
    0:) mac_setup setup ;;
    1:update) mac_setup update ;;
    *) mac_error 'run make setup or make update' ;;
  esac
fi
