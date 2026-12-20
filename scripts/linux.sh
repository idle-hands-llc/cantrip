#!/usr/bin/env bash
# Shared session setup for an installed layout, plus the source-build entry points.

linux_error() { printf 'cantrip: %s\n' "$*" >&2; return 1; }

linux_require_idle() {
  local unit cli=${1:-bin/cantrip} status phase pid paths sock
  local unknown='daemon status is unknown; inspect systemctl --user status cantrip.service. If it is restarting, confirm no dictation is active, run systemctl --user stop cantrip.service, then retry. Only remove a stale socket after confirming no daemon is running'
  command -v jq >/dev/null || { linux_error 'jq is required to check daemon status safely'; return 1; }
  unit=$(timeout 5s systemctl --user show -p ActiveState --value cantrip.service) || { linux_error "$unknown"; return 1; }
  [[ -x $cli ]] || cli=bin/cantrip
  sock=${CANTRIP_SOCK:-${XDG_RUNTIME_DIR:-/tmp/cantrip-$(id -u)}/cantrip.sock}
  if [[ -x $cli ]]; then
    status=$("$cli" status --json --no-health) || { linux_error "$unknown"; return 1; }
    if jq -e '.daemon_running == true' >/dev/null <<<"$status"; then
      phase=$(jq -r '.state.phase' <<<"$status")
      case "$phase" in
        listening|transcribing|pasting|preview) linux_error "daemon is $phase; finish or cancel, then retry"; return 1 ;;
        idle) ;;
        *) linux_error "$unknown"; return 1 ;;
      esac
      case "$unit" in
        active)
          pid=$(timeout 5s systemctl --user show -p MainPID --value cantrip.service) &&
            jq -e --arg pid "$pid" '(.state.pid | tostring) == $pid and .state.pid > 0' >/dev/null <<<"$status" && return 0 ;;
        inactive|failed) linux_error 'a daemon is running outside cantrip.service; stop it before retrying'; return 1 ;;
      esac
      linux_error "$unknown"
      return 1
    fi
    if ! jq -e '.daemon_running == false and .state == null' >/dev/null <<<"$status" ||
      ! paths=$("$cli" paths --json) || ! sock=$(jq -er '.daemon_sock | select(length > 0)' <<<"$paths"); then
      linux_error "$unknown"
      return 1
    fi
  fi
  if [[ ( $unit == inactive || $unit == failed ) && ! -e $sock && ! -L $sock ]]; then return 0; fi
  linux_error "$unknown"
}

# Use the user manager's environment, like the installed services, not an interactive PATH.
linux_in_user_manager() { timeout 15s systemd-run --user --quiet --collect --pipe --wait -- "$@"; }

linux_service_tools=(hyprctl quickshell pactl parec paplay wl-copy wl-paste wtype notify-send)

linux_require_tools() {
  local tool missing=()
  for tool; do command -v "$tool" >/dev/null || missing+=("$tool"); done
  if ((${#missing[@]})); then linux_error "missing prerequisites: ${missing[*]}"; fi
}

linux_desktop() {
  local display
  linux_require_tools jq Hyprland systemctl systemd-run timeout "${linux_service_tools[@]}"
  display=${WAYLAND_DISPLAY:-}
  [[ $display == /* ]] || display=${XDG_RUNTIME_DIR:-}/$display
  if [[ -z ${HYPRLAND_INSTANCE_SIGNATURE:-} || -z ${WAYLAND_DISPLAY:-} || -z ${XDG_RUNTIME_DIR:-} || ! -S $display ]]; then
    linux_error 'no Hyprland Wayland session found; run cantrip setup from a terminal inside your Hyprland Lua session, not SSH or sudo'
    return 1
  fi
  [[ -w $display ]] || { linux_error 'Wayland socket permission denied; run as the logged-in desktop user'; return 1; }
  if ! timeout 5s hyprctl -j monitors | jq -e 'type == "array" and length > 0' >/dev/null; then
    linux_error 'cannot query Hyprland; check the compositor socket permissions and run in the active desktop session'
    return 1
  fi
}

linux_check_user_manager() {
  local cli=$1 manager source mute shell_paths manager_paths
  manager=$(timeout 5s systemctl --user show-environment) || { linux_error 'cannot reach user systemd; check your user session and D-Bus permissions'; return 1; }
  if ! grep -Fxq "WAYLAND_DISPLAY=$WAYLAND_DISPLAY" <<<"$manager" ||
    ! grep -Fxq "HYPRLAND_INSTANCE_SIGNATURE=$HYPRLAND_INSTANCE_SIGNATURE" <<<"$manager"; then
    linux_error 'user systemd does not have this session; run systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE, then retry cantrip setup'
    return 1
  fi
  if ! shell_paths=$("$cli" paths --setup) || ! manager_paths=$(linux_in_user_manager "$cli" paths --setup) ||
    ! jq -en --argjson shell "$shell_paths" --argjson manager "$manager_paths" \
      '$shell == $manager and ($shell | all(.[]; startswith("/")))' >/dev/null; then
    linux_error 'Cantrip paths must match in this shell and user systemd. Check XDG_STATE_HOME, CANTRIP_CONFIG, CANTRIP_HYPR_LUA and socket overrides. Remove shell-only overrides or set the same absolute paths in both environments, then retry cantrip setup'
    return 1
  fi
  # shellcheck disable=SC2016 # expanded by the shell in the user manager
  if ! linux_in_user_manager /bin/bash -c 'for tool; do command -v "$tool" >/dev/null || { echo "missing on user systemd PATH: $tool" >&2; exit 1; }; done' bash "${linux_service_tools[@]}"; then
    linux_error 'check the user systemd PATH and permissions; put required tools on that PATH and retry cantrip setup'
    return 1
  fi
  if ! linux_in_user_manager pactl info >/dev/null 2>&1; then
    linux_error 'user systemd cannot connect to PipeWire/PulseAudio; check pipewire-pulse and audio socket permissions, then retry cantrip setup'
    return 1
  fi
  source=$(linux_in_user_manager pactl get-default-source) || source=
  if [[ -z $source || $source == *.monitor || $source == auto_null* ]]; then
    linux_error 'no default microphone; connect your microphone and select it as the default input, then retry cantrip setup'
    return 1
  fi
  mute=$(linux_in_user_manager env LC_ALL=C pactl get-source-mute "$source") || mute=
  case "$mute" in
    'Mute: no') ;;
    'Mute: yes') linux_error 'default microphone is muted; run pactl set-source-mute @DEFAULT_SOURCE@ 0, then retry cantrip setup'; return 1 ;;
    *) linux_error 'cannot verify microphone mute state; check pactl get-source-mute @DEFAULT_SOURCE@ and retry setup'; return 1 ;;
  esac
}

linux_model_invocation() { timeout 5s systemctl --user show -p InvocationID --value cantrip-asr.service; }

linux_model_stage() {
  local invocation=$1 journal
  [[ -n $invocation ]] || return 1
  journal=$(timeout 5s journalctl --user --no-pager -o cat -n 1 --grep='^\[cantrip-asr\] (loading |ready on )' "_SYSTEMD_INVOCATION_ID=$invocation" 2>/dev/null) || journal=
  case "$journal" in
    '[cantrip-asr] ready on http://127.0.0.1:8786'*) echo ready ;;
    '[cantrip-asr] loading '*) echo loading ;;
    *) echo starting ;;
  esac
}

linux_wait_for_model() {
  local started=$SECONDS unit invocation stage progress='starting dependencies'
  local logs='journalctl --user -u cantrip-asr.service -n 50 --no-pager'
  echo 'cantrip: starting the CPU recognizer; first run needs internet for dependencies and model weights'
  while :; do
    unit=$(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service) || break
    case "$unit" in
      inactive|failed) linux_error "local recognizer failed to start; inspect $logs, fix the model/dependency, permission or port error, then retry cantrip setup"; return 1 ;;
    esac
    invocation=$(linux_model_invocation) || invocation=
    stage=$(linux_model_stage "$invocation") || stage=starting
    if [[ $stage == loading ]]; then
      if [[ $progress != 'still loading the model' ]]; then echo 'cantrip: downloading or loading the local model'; fi
      progress='still loading the model'
    elif [[ $unit == active && -n $invocation ]]; then
      if [[ $stage == ready ]]; then progress='started but local health is not ready'; fi
      # A healthy listener must belong to the active invocation even if its journal is unavailable.
      if curl --fail --silent --max-time 2 --noproxy '*' http://127.0.0.1:8786/health |
        jq -e --arg invocation "$invocation" '.message == "OK" and .model == "nemo-parakeet-tdt-0.6b-v3" and .invocation_id == $invocation' >/dev/null &&
        [[ $(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service) == active &&
           $(linux_model_invocation) == "$invocation" ]]; then return 0; fi
    fi
    # Give a downloading model up to 20 minutes, but do not wait that long
    # on a unit that never reaches model loading or starts without health.
    if ((SECONDS - started >= 1200)) || { [[ $stage != loading ]] && ((SECONDS - started >= 90)); }; then break; fi
    sleep 1
  done
  linux_error "local recognizer not verified ($progress). Inspect $logs. If it is still downloading, let it finish. Only if the logs confirm it has stalled and no dictation is active, run systemctl --user restart cantrip-asr.service. Then retry cantrip setup"
}

linux_binding_state() {
  local hotkey=$1 binds
  if [[ -z $hotkey || ${hotkey,,} == none ]]; then echo disabled; return; fi
  # Hyprland reports the action differently by version (__lua, HL.Dispatcher(exec_cmd)),
  # so match the generated description and chord in the default submap, and refuse
  # duplicate bindings.
  binds=$(timeout 5s hyprctl -j binds) || return 1
  jq -er --arg hotkey "$hotkey" '
    if type != "array" then error("invalid bindings") else . end |
    ($hotkey | ascii_upcase | split("+") | map(gsub("^\\s+|\\s+$"; ""))) as $parts |
    $parts[-1] as $key |
    {SHIFT:1, CAPS:2, CTRL:4, CONTROL:4, ALT:8, MOD2:16, MOD3:32, SUPER:64, MOD4:64, MOD5:128} as $mods |
    (reduce $parts[:-1][] as $m (0; . + ($mods[$m] // error("unknown modifier")))) as $mask |
    map(select((.submap // "") == "" and .modmask == $mask and
      (((.key // "") | ascii_upcase) == $key or ("CODE:" + (.keycode | tostring)) == $key))) |
    if length > 1 then "conflict"
    elif any(.[]; .description == "Cantrip (toggle)") then "loaded"
    elif length == 1 then "conflict"
    else "missing" end' <<<"$binds" 2>/dev/null
}

linux_check_conflict() {
  local result
  result=$(linux_binding_state "$1") || { linux_error 'cannot verify the Cantrip chord with hyprctl -j binds'; return 1; }
  if [[ $result == conflict ]]; then
    linux_error "hotkey conflict for $1; keep your existing shortcut and choose another hotkey in config.toml, or remove the other binding yourself. Inspect hyprctl -j binds."
  fi
}

linux_ask() {
  local answer
  while :; do
    printf 'cantrip: %s [y/N] ' "$1"
    if ! IFS= read -r answer; then
      linux_error 'setup needs a response; use a terminal to continue'
      return 1
    fi
    case ${answer,,} in
      y|yes) return 0 ;;
      n|no|'') return 2 ;;
    esac
  done
}

linux_dofile() { printf 'dofile(%s)' "$(jq -Rn --arg path "$1" '$path')"; }

linux_offer_dofile() {
  local hotkey=$1 lua=$2 result reload config_errors line hypr_config rc
  result=$(linux_binding_state "$hotkey") || return 1
  line=$(linux_dofile "$lua") || return 1
  hypr_config=${XDG_CONFIG_HOME:-$HOME/.config}/hypr/hyprland.lua
  case "$result" in
    loaded|disabled) return 0 ;;
  esac
  if ! grep -Fxq -- "$line" "$hypr_config" 2>/dev/null; then
    rc=0; linux_ask "Add Cantrip's dofile line to $hypr_config?" || rc=$?
    if ((rc != 0)); then
      if ((rc == 2)); then
        printf 'cantrip: to load your hotkey later, add this line to your Hyprland Lua config and run hyprctl reload:\n  %s\n' "$line"
      fi
      return "$rc"
    fi
    if [[ ! -f $hypr_config ]] || ! printf '\n%s\n' "$line" >>"$hypr_config"; then
      linux_error "cannot edit $hypr_config; add $line to your active Hyprland Lua config manually"
      return 1
    fi
  fi
  if ! reload=$(timeout 5s hyprctl reload) || [[ $reload != ok ]] ||
    ! config_errors=$(timeout 5s hyprctl configerrors) || [[ -n $config_errors ]]; then
    [[ -z ${config_errors:-} ]] || printf '%s\n' "$config_errors" >&2
    linux_error 'Hyprland reload not verified; fix errors shown by hyprctl configerrors'
    return 1
  fi
  result=$(linux_binding_state "$hotkey") || return 1
  if [[ $result != loaded ]]; then
    linux_error "hotkey not verified ($result); check that your active Hyprland Lua config loads $line"
    return 1
  fi
  printf 'cantrip: hotkey %s is loaded\n' "$hotkey"
}

linux_fragment() { timeout 5s systemctl --user show -p FragmentPath --value "$1"; }

linux_setup_model() {
  local unit=$1 expected=$2 state fragment
  if ! jq -e '.bundled' <<<"$expected" >/dev/null; then
    echo 'cantrip: keeping the configured recognizer; setup does not contact that provider'
    return
  fi
  linux_require_tools uv curl journalctl
  fragment=$(linux_fragment cantrip-asr.service)
  if [[ -z $fragment ]]; then
    timeout 20s systemctl --user link "$unit"
  elif [[ ! $fragment -ef $unit ]]; then
    linux_error "cantrip-asr.service is loaded from $fragment, not $unit"
    return 1
  fi
  state=$(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service)
  case "$state" in
    active|activating) ;;
    *)
      timeout 5s systemctl --user reset-failed cantrip-asr.service 2>/dev/null || :
      # Setup may have just replaced the unit file.
      timeout 20s systemctl --user daemon-reload
      timeout 20s systemctl --user restart cantrip-asr.service ;;
  esac
  linux_wait_for_model
  echo 'cantrip: bundled local recognizer is ready'
}

linux_verify_services() {
  local cli=$1 expected=$2 pid status i
  for ((i=0; i<15; i++)); do
    status=$("$cli" status --json --no-health) || break
    pid=$(timeout 5s systemctl --user show -p MainPID --value cantrip.service) || break
    if jq -e --arg pid "$pid" '.daemon_running and .overlay_running and (.state.pid | tostring) == $pid and .state.pid > 0' >/dev/null <<<"$status" &&
      timeout 5s systemctl --user is-active --quiet cantrip-overlay.service; then
      if jq -se '.[0] as $expected | .[1].state |
          {asr_mode, asr_prefer, local_endpoint, local_model, postprocess_enabled} as $actual |
          ($actual | del(.asr_prefer)) == ($expected | del(.bundled, .asr_prefer)) and
          ($expected.asr_mode != "auto" or $actual.asr_prefer == $expected.asr_prefer)' >/dev/null 2>&1 <<<"$expected"$'\n'"$status"; then
        return 0
      fi
      linux_error 'daemon recognition or cleanup settings differ from setup. Inspect cantrip.service overrides with systemctl --user cat cantrip.service; reconcile routing, cleanup and CANTRIP_CONFIG'
      return 1
    fi
    sleep 1
  done
  linux_error 'daemon or glow not ready; inspect journalctl --user -u cantrip.service -u cantrip-overlay.service'
}

linux_bar_widget_enabled() {
  timeout 5s omarchy plugin list --json | jq -r 'any(.[]; .id == "idlehands.cantrip" and .enabled)'
}

linux_offer_bar() {
  command -v omarchy >/dev/null || return 3
  local enabled
  timeout 5s omarchy-shell shell rescanPlugins >/dev/null 2>&1 || :
  enabled=$(linux_bar_widget_enabled) || enabled=unknown
  if [[ $enabled == true ]]; then return 3; fi # Do not take ownership of an existing widget.
  linux_ask 'Put Cantrip on the Omarchy bar?' || return $?
  if [[ $enabled == false ]] && timeout 30s omarchy bar put idlehands.cantrip &&
     [[ $(linux_bar_widget_enabled) == true ]]; then return 0; fi
  echo 'cantrip: Cantrip was not added to the Omarchy bar; run omarchy bar put idlehands.cantrip' >&2
  return 3
}

linux_write_lua() (
  local lua=$1 binding=$2 tmp
  if cmp -s -- "$lua" <(printf '%s' "$binding"); then return 0; fi
  mkdir -p -- "$(dirname -- "$lua")"
  # Do not expose a partially written Lua file to the compositor.
  tmp=$(mktemp "$lua.XXXXXX")
  trap 'rm -f -- "$tmp"' EXIT
  printf '%s' "$binding" >"$tmp"
  mv -fT -- "$tmp" "$lua"
)

linux_session_setup() {
  local cli=$1 units=$2 plugin=$3 mode=$4 hotkey=$5 lua=$6 binding=$7 owner=$8 status step outcome expected='' rc
  local link=$HOME/.config/omarchy/plugins/idlehands.cantrip
  local -a enable=("$units/cantrip-overlay.service" "$units/cantrip.service")
  linux_desktop
  linux_check_conflict "$hotkey"
  linux_check_user_manager "$cli"
  linux_require_idle "$cli"
  status=$("$cli" setup --status --json)
  if [[ $mode == explicit ]] && jq -e 'any(.outcomes[]; . == "declined")' >/dev/null <<<"$status"; then
    linux_in_user_manager "$cli" setup --prepare --explicit
  elif jq -e '.next_step == "config" or (.kind | startswith("older_"))' >/dev/null <<<"$status"; then
    linux_in_user_manager "$cli" setup --prepare
  fi
  if jq -e '.outcomes["hypr-lua"] == "completed"' >/dev/null <<<"$status"; then
    linux_write_lua "$lua" "$binding"
  fi
  while :; do
    status=$("$cli" setup --status --json)
    step=$(jq -r '.next_step' <<<"$status")
    outcome=completed
    case "$step" in
      model)
        expected=$(linux_in_user_manager "$cli" config init-local)
        linux_setup_model "$units/cantrip-asr.service" "$expected"
        ;;
      units)
        if [[ -z $expected ]]; then expected=$(linux_in_user_manager "$cli" config init-local); fi
        if jq -e '.bundled' >/dev/null <<<"$expected"; then enable+=("$units/cantrip-asr.service"); fi
        timeout 20s systemctl --user enable "${enable[@]}"
        ;;
      hypr-lua)
        linux_write_lua "$lua" "$binding"
        # Keep the actual destination with the setup state, not the removal environment.
        ln -sfnT -- "$lua" "$owner"
        ;;
      dofile)
        rc=0; linux_offer_dofile "$hotkey" "$lua" || rc=$?
        case $rc in 0) ;; 2) outcome=declined ;; *) return 1 ;; esac
        ;;
      plugin)
        if [[ -e $link && ! -L $link ]] || [[ -L $link && ! $link -ef $plugin ]]; then
          linux_error "cannot install the plugin over $link; move the existing plugin out of the way and retry"
          return 1
        fi
        if [[ ! -L $link ]]; then
          mkdir -p -- "$(dirname -- "$link")"
          ln -sT -- "$plugin" "$link"
        fi
        ;;
      bar)
        rc=0; linux_offer_bar || rc=$?
        case $rc in 0) ;; 2) outcome=declined ;; 3) outcome=not_applicable ;; *) return 1 ;; esac
        ;;
      '') break ;;
      *) linux_error "unknown setup step: $step"; return 1 ;;
    esac
    "$cli" setup --record-step "$step" "$outcome"
  done
  if jq -e '.activation_pending' >/dev/null <<<"$status"; then
    if [[ -z $expected ]]; then expected=$(linux_in_user_manager "$cli" config init-local); fi
    linux_require_idle "$cli"
    if jq -e '.bundled' >/dev/null <<<"$expected" && ! timeout 5s systemctl --user is-active --quiet cantrip-asr.service; then
      linux_setup_model "$units/cantrip-asr.service" "$expected"
    fi
    timeout 20s systemctl --user restart cantrip-overlay.service cantrip.service
    linux_verify_services "$cli" "$expected"
    if ! timeout 5s systemctl --user is-active --quiet graphical-session.target; then
      echo 'cantrip: graphical-session.target is inactive. For login autostart, use a Hyprland session manager such as UWSM.'
    fi
  fi
}

# Stop and disable only the units loaded from this install's unit directory.
linux_disable_units() {
  local units=$1 unit fragment
  local -a disable=()
  for unit in cantrip.service cantrip-overlay.service cantrip-asr.service; do
    fragment=$(linux_fragment "$unit")
    if [[ -n $fragment && $fragment -ef $units/$unit ]]; then disable+=("$unit"); fi
  done
  if ((${#disable[@]})); then timeout 20s systemctl --user disable --now "${disable[@]}"; fi
}

linux_session_remove() {
  local cli=$1 units=$2 plugin=$3 lua=$4 bar=$5
  local link=$HOME/.config/omarchy/plugins/idlehands.cantrip
  linux_require_idle "$cli"
  linux_disable_units "$units"
  if [[ $bar == completed ]]; then timeout 30s omarchy plugin disable idlehands.cantrip; fi
  if [[ -L $link && $link -ef $plugin ]]; then rm -- "$link"; fi
  if [[ -n $lua ]]; then
    rm -f -- "$lua"
    printf 'cantrip: remove this line from your Hyprland Lua config, then run hyprctl reload:\n  %s\n' "$(linux_dofile "$lua")"
  fi
}

linux_session_restart() {
  local cli=$1
  linux_require_idle "$cli"
  # An upgrade may have replaced the unit files.
  timeout 20s systemctl --user daemon-reload
  if timeout 5s systemctl --user is-enabled --quiet cantrip-asr.service; then
    timeout 20s systemctl --user restart cantrip-asr.service
  fi
  timeout 20s systemctl --user restart cantrip-overlay.service cantrip.service
  if command -v omarchy-restart-shell >/dev/null; then timeout 30s omarchy-restart-shell; fi
}

linux_stage_source() {
  local prefix=$1 uv_bin
  uv_bin=$(type -P uv) || uv_bin=/usr/bin/uv
  make install DESTDIR= PREFIX="$prefix" UV_BIN="$uv_bin"
}

# If source setup replaces a project while it is still downloading, the next
# model step must start the new project rather than wait on the old invocation.
linux_stop_changed_source_model() {
  local prefix=$1 unit source project=$1/lib/cantrip/local-asr fragment
  unit=$prefix/lib/systemd/user/cantrip-asr.service
  [[ -f $unit ]] || return 0
  fragment=$(linux_fragment cantrip-asr.service)
  [[ -n $fragment && $fragment -ef $unit ]] || return 0
  if [[ $(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service) != active ]]; then return 0; fi
  if [[ $(linux_model_stage "$(linux_model_invocation)") == ready ]]; then return 0; fi
  for source in local-asr/{server.py,pyproject.toml,uv.lock}; do
    if ! cmp -s "$source" "$project/${source##*/}"; then
      timeout 20s systemctl --user stop cantrip-asr.service
      return
    fi
  done
  if ! cmp -s "$unit" <(bash scripts/render-unit.sh systemd/cantrip-asr.service "$prefix"); then
    timeout 20s systemctl --user stop cantrip-asr.service
  fi
}

linux_source_setup() {
  local qsb=$1 cli=$2 prefix qsb_path=$1 branch status hotkey
  prefix=$(dirname -- "$(dirname -- "$cli")")
  linux_require_tools make go git
  if [[ $qsb != */* ]]; then qsb_path=$(type -P -- "$qsb") || qsb_path=; fi
  [[ -f $qsb_path && -x $qsb_path ]] || { linux_error "missing prerequisite: $qsb (qt6-shadertools)"; return 1; }
  linux_desktop
  branch=$(git symbolic-ref --quiet --short HEAD) || branch=
  if [[ $branch != main ]]; then
    printf 'cantrip: warning: this checkout is on %s, not main. make update requires main.\n' "${branch:-a detached HEAD}" >&2
  fi
  linux_require_idle "$cli"
  make build
  linux_require_idle "$cli"
  status=$(bin/cantrip status --json --no-health)
  hotkey=$(jq -er '.hotkey' <<<"$status")
  linux_check_conflict "$hotkey"
  linux_check_user_manager "$PWD/bin/cantrip"
  if jq -e '.setup.next_step == "model"' >/dev/null <<<"$status"; then
    linux_stop_changed_source_model "$prefix"
  fi
  linux_stage_source "$prefix"
  "$cli" setup
  if ! command -v cantrip >/dev/null; then echo 'cantrip: add ~/.local/bin to PATH to run cantrip by name'; fi
}

linux_main() {
  local action=$1; shift
  case "$action" in
    source-setup) linux_source_setup "$@" ;;
    stage-source) linux_stage_source "$@" ;;
    idle) linux_require_idle "${1:-}" ;;
    session-setup) linux_session_setup "$@" ;;
    session-remove) linux_session_remove "$1" "$2" "$3" "$4" "$5" ;;
    session-restart) linux_session_restart "$1" ;;
    disable-units) linux_disable_units "$1" ;;
    *) return 2 ;;
  esac
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  set -euo pipefail
  linux_main "$@"
fi
