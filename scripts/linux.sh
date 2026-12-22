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
  linux_require_tools jq Hyprland systemctl systemd-run timeout "${linux_service_tools[@]}" || return
  linux_session
}

linux_session() {
  local display=${WAYLAND_DISPLAY:-}
  linux_require_tools jq hyprctl timeout || return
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
      if linux_model_health "$invocation"; then return 0; fi
    fi
    # Give a downloading model up to 20 minutes, but do not wait that long
    # on a unit that never reaches model loading or starts without health.
    if ((SECONDS - started >= 1200)) || { [[ $stage != loading ]] && ((SECONDS - started >= 90)); }; then break; fi
    sleep 1
  done
  linux_error "local recognizer not verified ($progress). Inspect $logs. If it is still downloading, let it finish. Only if the logs confirm it has stalled and no dictation is active, run systemctl --user restart cantrip-asr.service. Then retry cantrip setup"
}

linux_model_health() {
  local invocation=$1
  [[ -n $invocation ]] &&
    curl --disable --fail --silent --max-time 2 --noproxy '*' http://127.0.0.1:8786/health |
      jq -e --arg invocation "$invocation" '.message == "OK" and .model == "nemo-parakeet-tdt-0.6b-v3" and .invocation_id == $invocation' >/dev/null &&
    [[ $(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service) == active &&
       $(linux_model_invocation) == "$invocation" ]]
}

linux_check_conflict() {
  local cli=$1 hotkey=$2 result
  result=$(linux_effect binding-state "$hotkey") || return
  if [[ $result == conflict ]]; then
    linux_error "hotkey conflict for $hotkey; keep your existing shortcut and choose another hotkey in config.toml, or remove the other binding yourself. Inspect hyprctl -j binds."
    return 1
  fi
  printf '%s\n' "$result"
}

linux_ask() {
  local answer
  while :; do
    printf 'cantrip: %s [y/N] ' "$1"
    if [[ $legacy_answer_set == true ]]; then
      answer=$legacy_answer legacy_answer_set=false
    elif ! IFS= read -r answer; then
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
  local result line hypr_config rc offered_hotkey=$hotkey offered_lua=$lua
  linux_effect lua-check || return
  result=$(linux_effect binding-state "$hotkey") || return 1
  line=$(linux_dofile "$lua") || return 1
  hypr_config=${XDG_CONFIG_HOME:-$HOME/.config}/hypr/hyprland.lua
  if [[ -n $dofile_pending ]]; then
    if [[ ${hotkey,,} == none || -z $hotkey ]]; then
      linux_error 'dofile repair was accepted for a shortcut; re-enable the hotkey to finish dofile repair'
      return 1
    fi
  elif [[ -z $hotkey || ${hotkey,,} == none ]]; then
    return 3
  elif [[ $result == loaded ]]; then
    return 0
  elif grep -Fxq -- "$line" "$hypr_config" 2>/dev/null; then
    linux_effect lua-activate || return
    printf 'cantrip: hotkey %s is loaded\n' "$hotkey"
    return 0
  else
    rc=0; linux_ask "Add Cantrip's dofile line to $hypr_config?" || rc=$?
    if ((rc != 0)); then
      if ((rc == 2)); then
        printf 'cantrip: to load your hotkey later, add this line to your Hyprland Lua config and run hyprctl reload:\n  %s\n' "$line"
      fi
      return "$rc"
    fi
  fi
  linux_read_checklist || return
  if [[ -n $config_error || $hotkey != "$offered_hotkey" || $lua != "$offered_lua" ]]; then
    linux_error 'Hyprland setup settings changed; review and retry dofile'; return 1
  fi
  linux_setup_guard && linux_effect lua-check || return
  result=$(linux_check_conflict "$cli" "$hotkey") || return
  if [[ -z $dofile_pending ]]; then
    linux_effect dofile-begin "$hypr_config" || return
  elif [[ $result != loaded && $dofile_pending != "$hypr_config" ]]; then
    linux_error "dofile repair was accepted for $dofile_pending; restore that Hyprland config path and retry"; return 1
  fi
  if [[ $result != loaded ]]; then
    if ! grep -Fxq -- "$line" "$hypr_config" 2>/dev/null; then
      if [[ ! -f $hypr_config || -L $hypr_config ]] || ! printf '\n%s\n' "$line" >>"$hypr_config"; then
        linux_error "cannot edit $hypr_config; add $line to your active Hyprland Lua config manually"
        return 1
      fi
    fi
    linux_require_idle "$cli" && linux_effect lua-activate || return
  fi
  linux_effect dofile-verified || return
  printf 'cantrip: hotkey %s is loaded\n' "$hotkey"
}

linux_fragment() { timeout 5s systemctl --user show -p FragmentPath --value "$1"; }

linux_setup_model() {
  local unit=$1 expected=$2 repair=${3:-false} state fragment invocation
  if ! jq -e '.bundled' <<<"$expected" >/dev/null; then
    echo 'cantrip: keeping the configured recognizer; setup does not contact that provider'
    return
  fi
  linux_require_tools uv curl journalctl || return
  fragment=$(linux_require_unit cantrip-asr.service "$(dirname -- "$unit")" allow-missing) || return
  if [[ -z $fragment ]]; then
    timeout 20s systemctl --user link "$unit" || return
  fi
  state=$(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service) || return
  if [[ $repair == true && $state == active ]]; then
    invocation=$(linux_model_invocation) || return
    if linux_model_health "$invocation"; then return 0; fi
    if [[ $(linux_model_stage "$invocation") == ready ]]; then state=failed; fi
  fi
  case "$state" in
    active|activating) ;;
    *)
      timeout 5s systemctl --user reset-failed cantrip-asr.service 2>/dev/null || :
      # Setup may have just replaced the unit file.
      timeout 20s systemctl --user daemon-reload &&
        timeout 20s systemctl --user restart cantrip-asr.service || return ;;
  esac
  linux_wait_for_model || return
  echo 'cantrip: bundled local recognizer is ready'
}

linux_verify_daemon() {
  local status=$1 expected=$2 pid
  pid=$(timeout 5s systemctl --user show -p MainPID --value cantrip.service) || return 1
  jq -e --arg pid "$pid" '.daemon_running and (.state.pid | tostring) == $pid and .state.pid > 0' >/dev/null <<<"$status" || return 1
  if ! jq -se '.[0] as $expected | .[1].state |
      {asr_mode, asr_prefer, local_endpoint, local_model, postprocess_enabled} as $actual |
      ($actual | del(.asr_prefer)) == ($expected | del(.bundled, .asr_prefer)) and
      ($expected.asr_mode != "auto" or $actual.asr_prefer == $expected.asr_prefer)' >/dev/null 2>&1 <<<"$expected"$'\n'"$status"; then
    linux_error 'daemon recognition or cleanup settings differ from setup. Inspect cantrip.service overrides with systemctl --user cat cantrip.service; reconcile routing, cleanup and CANTRIP_CONFIG'
    return 2
  fi
}

linux_verify_overlay() {
  jq -e '.overlay_running == true' >/dev/null <<<"$1" &&
    timeout 5s systemctl --user is-active --quiet cantrip-overlay.service
}

linux_verify_services() {
  local cli=$1 expected=$2 attempts=${3:-15} status i rc
  for ((i=0; i<attempts; i++)); do
    status=$("$cli" status --json --no-health) || break
    rc=0; linux_verify_daemon "$status" "$expected" || rc=$?
    if ((rc == 2)); then return 1; fi
    if ((rc == 0)) && linux_verify_overlay "$status"; then return 0; fi
    if ((i + 1 < attempts)); then sleep 1; fi
  done
  linux_error 'daemon or glow not ready; inspect journalctl --user -u cantrip.service -u cantrip-overlay.service'
}

linux_bar_widget_enabled() {
  timeout 5s omarchy plugin list --json | jq -er '
    if type != "array" then error("invalid plugin list") else . end |
    map(select(.id == "idlehands.cantrip")) |
    if length == 0 then "absent"
    elif length == 1 and (.[0].enabled | type) == "boolean" then .[0].enabled | tostring
    else error("invalid Cantrip plugin entry") end'
}

linux_bar_ambiguous() {
  linux_error 'Omarchy widget ownership is ambiguous after interrupted setup. Keep it as a manually managed widget, or remove it from the bar yourself and retry bar.'
}

linux_offer_bar() {
  command -v omarchy >/dev/null || return 3
  local enabled attempt
  attempt=$(jq -r '.bar_attempt // ""' <<<"$status") || return
  enabled=$(linux_bar_widget_enabled) || { linux_error 'cannot query Omarchy; inspect omarchy plugin list --json and retry bar'; return 1; }
  if [[ $enabled == true ]]; then
    if [[ $attempt == attempted ]]; then linux_bar_ambiguous >&2 || :; return 3; fi
    if [[ $attempt == verified || $(linux_outcome bar) == completed ]]; then return 0; fi
    return 3 # Pre-existing: never adopt it.
  fi
  local rc=0
  linux_ask 'Put Cantrip on the Omarchy bar?' || rc=$?
  if ((rc == 2)); then
    enabled=$(linux_bar_widget_enabled) || return 1
    if [[ $enabled == false || $enabled == absent ]]; then return 2; fi
    linux_error 'Cantrip is now on the bar; widget ownership was not changed'; return 1
  elif ((rc != 0)); then return "$rc"; fi
  linux_setup_guard && linux_check_plugin || return 1
  if [[ -n $next ]]; then linux_check_conflict "$cli" "$hotkey" >/dev/null || return; fi
  if [[ $(linux_bar_widget_enabled) == true ]]; then
    linux_error 'Cantrip is already on the bar; setup did not take ownership'
    return 1
  fi
  timeout 5s omarchy-shell shell rescanPlugins >/dev/null 2>&1 || :
  enabled=$(linux_bar_widget_enabled) || return 1
  if [[ $enabled != false && $enabled != absent ]]; then return 3; fi
  linux_effect bar-begin || return
  if timeout 30s omarchy bar put idlehands.cantrip && [[ $(linux_bar_widget_enabled) == true ]]; then
    linux_effect bar-verified
  else
    case $(linux_bar_widget_enabled) in
      false|absent)
        if [[ $(linux_outcome bar) != completed ]]; then linux_effect bar-clear || return; fi ;;
      true) linux_bar_ambiguous || : ;;
    esac
    echo 'cantrip: Cantrip was not verified on the Omarchy bar; run omarchy bar put idlehands.cantrip' >&2
    return 3
  fi
}

# The checklist and its actions share the current snapshot, refreshed after
# every action/receipt. No probe calls --prepare or changes the session.
linux_effect() { "$cli" setup --linux-effect "$@"; }
linux_outcome() { jq -r --arg id "$1" '.outcomes[$id] // ""' <<<"$status"; }
linux_setup_ids=(config model units hypr-lua dofile plugin bar activation)

linux_read_checklist() {
  local data
  if ! status=$("$cli" setup --status --json) || ! jq -e '
      . as $status |
      type == "object" and (.next_step | type == "string") and (.outcomes | type == "object") and
      (.steps | map(.id) == ["config","model","units","hypr-lua","dofile","plugin","bar"]) and
      (.kind | IN("not_started","incomplete","current","older_compatible","older_incompatible")) and
      (.next_step == ([.steps[] | . as $step | $status.outcomes[$step.id] as $outcome |
        select($outcome != "completed" and ($step.optional != true or ($outcome | IN("declined","not_applicable") | not))) |
        .id][0] // ""))' >/dev/null <<<"$status"; then
    linux_error 'invalid or newer setup status; no actions taken'; return 1
  fi
  next=$(jq -r '.next_step' <<<"$status") || return
  dofile_pending=$(jq -r '.dofile_pending // ""' <<<"$status") || return
  case $next in
    ''|config|model|units|hypr-lua|dofile|plugin|bar) ;;
    *) linux_error "unknown setup step: $next"; return 1 ;;
  esac
  config_error=''
  if data=$(linux_effect config 2>&1) && jq -e '(.expected.bundled | type == "boolean") and
    (.hotkey | type == "string") and (.lua_path | type == "string") and (.config_present | type == "boolean") and
    (.cli_link | type == "string") and (.cli_link_status | IN("ready", "repair", "blocked"))' >/dev/null <<<"$data"; then
    expected=$(jq -c '.expected' <<<"$data") hotkey=$(jq -r '.hotkey' <<<"$data") lua=$(jq -r '.lua_path' <<<"$data")
    config_present=$(jq -r '.config_present' <<<"$data")
    cli_link=$(jq -r '.cli_link' <<<"$data") cli_link_status=$(jq -r '.cli_link_status' <<<"$data")
  else
    config_error=${data:-'cannot read setup configuration; check config.toml and retry'}
  fi
}

linux_bundled() { jq -e '.bundled == true' >/dev/null <<<"$expected"; }

linux_check_manager_config() {
  local manager
  if ! manager=$(linux_in_user_manager "$cli" setup --linux-effect config 2>/dev/null) ||
    ! jq -e --argjson expected "$expected" --arg hotkey "$hotkey" '.expected == $expected and .hotkey == $hotkey' >/dev/null <<<"$manager"; then
    linux_error 'setup settings differ from user systemd or could not be verified; remove shell-only routing, cleanup or hotkey overrides, then retry'
  fi
}

linux_require_unit() {
  local unit=$1 root=$2 mode=${3:-required} fragment
  if ! fragment=$(linux_fragment "$unit"); then
    linux_error "cannot check $unit; check systemctl --user and refresh"; return 5
  fi
  if [[ -z $fragment && $mode == allow-missing && -f $root/$unit ]]; then return 0; fi
  if [[ ! -f $root/$unit || -z $fragment || ! $fragment -ef $root/$unit ]]; then
    linux_error "$unit is not loaded from $root/$unit${fragment:+ (loaded from $fragment)}; reconcile the installed unit before retrying"
    return 1
  fi
  printf '%s\n' "$fragment"
}

linux_setup_units() {
  local apply=$1 unit fragment state
  local -a required=(cantrip-overlay.service cantrip.service) enable=()
  if linux_bundled; then required+=(cantrip-asr.service); fi
  for unit in "${required[@]}"; do
    fragment=$(linux_require_unit "$unit" "$units" allow-missing) || return
    if [[ -z $fragment ]]; then
      enable+=("$units/$unit")
    else
      state=$(timeout 5s systemctl --user is-enabled "$unit") || :
      case $state in
        enabled) ;;
        disabled|linked|linked-runtime|enabled-runtime) enable+=("$units/$unit") ;;
        *) linux_error "cannot verify enablement for $unit; inspect systemctl --user is-enabled $unit before retrying"; return 1 ;;
      esac
    fi
  done
  if ((${#enable[@]} == 0)); then return 0; fi
  if [[ $apply != true ]]; then
    if [[ $(linux_outcome units) == completed ]]; then
      linux_error 'one or more Cantrip units are not enabled; retry units'; return 1
    fi
    printf 'enable the installed Cantrip user units\n'; return 2
  fi
  linux_effect activation-needed && timeout 20s systemctl --user enable "${enable[@]}" && linux_setup_units false
}

linux_check_plugin() {
  if [[ ! -d $plugin ]]; then linux_error "plugin is missing from $plugin; repair the Cantrip installation"; return 1; fi
  if [[ -L $link && $link -ef $plugin ]]; then return 0; fi
  if [[ -e $link || -L $link ]]; then
    linux_error "cannot install the plugin over $link; move the existing plugin out of the way and retry"; return 1
  fi
  printf 'plugin link is missing; retry plugin\n'; return 2
}

linux_setup_guard() {
  linux_desktop && linux_check_user_manager "$cli" && linux_require_idle "$cli"
}

# Probe statuses: 0 verified, 1 blocked/failed, 2 pending, 3 not applicable,
# 4 declined, 5 unavailable. The receipt is used only for choices/ordering.
linux_setup_probe() {
  local step=$1 outcome result invocation line attempt include=false
  outcome=$(linux_outcome "$step") || return
  case $step in
    dofile)
      if [[ -n $dofile_pending ]]; then printf 'accepted dofile repair; continue or retry dofile\n'; return 2; fi
      if [[ $outcome == declined ]]; then printf 'select dofile to offer it again\n'; return 4; fi ;;
  esac
  case $step in
    config|model|dofile|hypr-lua|activation)
      if [[ -n $config_error ]]; then printf '%s\n' "$config_error"; return 5; fi ;;
  esac
  case $step in
    config)
      if [[ $cli_link_status == blocked ]]; then printf 'cannot verify the stable CLI link at %s; move the conflicting entry aside and retry config\n' "$cli_link"; return 1; fi
      if [[ $next == config || $config_present == false ]]; then printf 'create the local setup configuration; retry config\n'; return 2; fi
      if [[ $cli_link_status == repair ]]; then printf 'stable CLI link at %s is missing, broken or starts another Cantrip; retry config\n' "$cli_link"; return 2; fi ;;
    model)
      if ! linux_bundled; then printf 'recognizer is managed separately; no provider was contacted\n'; return 3; fi
      linux_require_tools systemctl timeout curl || return 5
      result=$(linux_require_unit cantrip-asr.service "$units" allow-missing) || return
      if [[ -z $result ]]; then printf 'bundled recognizer not installed; retry model\n'; return 2; fi
      if ! result=$(timeout 5s systemctl --user show -p ActiveState --value cantrip-asr.service); then
        printf 'cannot read recognizer state; inspect systemctl --user status cantrip-asr.service and refresh\n'; return 5
      fi
      if [[ $result == activating ]]; then printf 'local recognizer is starting; refresh after it loads\n'; return 2; fi
      invocation=$(linux_model_invocation) || invocation=''
      if [[ $result == active && -z $invocation ]]; then
        printf 'cannot verify the local invocation; inspect systemctl --user status cantrip-asr.service\n'; return 5
      fi
      if [[ $result == active ]]; then linux_check_manager_config || return 5; fi
      if [[ $result != active ]] || ! linux_model_health "$invocation"; then
        printf 'local readiness not verified; inspect journalctl --user -u cantrip-asr.service, then retry model\n'; return 1
      fi ;;
    units)
      [[ -z $config_error ]] || { printf '%s\n' "$config_error"; return 5; }
      linux_require_tools systemctl timeout || return 5
      linux_setup_units false || return ;;
    hypr-lua)
      result=$(linux_effect lua-status) || return
      if [[ $result == pending ]]; then printf 'Hyprland binding reload pending; retry hypr-lua or activation\n'; return 2; fi ;;
    dofile)
      case "${hotkey,,}" in
        ''|none)
          if [[ $outcome == completed && -z $session_error ]]; then
            result=$(linux_effect binding-state "$hotkey") || return 5
            if [[ $result == still-loaded ]]; then printf 'previous hotkey still loaded; retry hypr-lua and activation\n'; return 1; fi
          fi
          printf 'hotkey disabled in config.toml\n'; return 3 ;;
      esac
      if [[ -n $session_error ]]; then printf '%s\n' "$session_error"; return 5; fi
      result=$(linux_effect binding-state "$hotkey") || return 5
      if [[ $result == conflict ]]; then printf 'hotkey conflict; choose another chord or inspect hyprctl -j binds\n'; return 1; fi
      line=$(linux_dofile "$lua") || return
      if grep -Fxq -- "$line" "${XDG_CONFIG_HOME:-$HOME/.config}/hypr/hyprland.lua" 2>/dev/null; then include=true; fi
      if [[ $result == loaded ]]; then
        linux_effect lua-check || return
        if [[ $include == true ]]; then printf 'dofile present and hotkey loaded\n'
        else printf 'hotkey loaded; no matching dofile in the default Hyprland config\n'; fi
        return 0
      fi
      if [[ $include == true ]]; then printf 'dofile is present but the hotkey is not loaded; retry dofile\n'; return 1; fi
      printf 'hotkey not loaded; retry dofile or add the include to your active Hyprland config\n'
      [[ $outcome != completed ]] && return 2 || return 1 ;;
    plugin) linux_check_plugin || return ;;
    bar)
      attempt=$(jq -r '.bar_attempt // ""' <<<"$status") || return
      if [[ $outcome == declined && -z $attempt ]]; then printf 'select bar to offer it again\n'; return 4; fi
      if ! command -v omarchy >/dev/null; then printf 'Omarchy is not installed\n'; return 3; fi
      result=$(linux_bar_widget_enabled) || { printf 'cannot read the Omarchy widget list; inspect omarchy plugin list --json and refresh\n'; return 5; }
      if [[ $result == true ]]; then
        case $attempt in
          attempted) linux_bar_ambiguous; return 1 ;;
          verified) return 0 ;;
        esac
        if [[ $outcome == completed ]]; then return 0; fi
        printf 'widget already on the bar; managed separately\n'; return 3
      fi
      printf 'widget not on the bar; retry bar to offer it\n'
      [[ $outcome != completed ]] && return 2 || return 1 ;;
    activation)
      if [[ -n $next ]]; then printf 'finish %s before activation\n' "$next"; return 2; fi
      if jq -e '.activation_pending == true' >/dev/null <<<"$status"; then
        printf 'finish activation after setup or repair\n'; return 2
      fi
      result=$(linux_effect lua-status) || return
      if [[ $result == pending ]]; then printf 'Hyprland binding reload pending; retry activation\n'; return 2; fi
      linux_require_tools systemctl timeout || return 5
      linux_verify_services "$cli" "$expected" 1 || return ;;
  esac
}

linux_print_checklist() {
  local id label detail rc mark state i=0 session_error=''
  session_error=$(linux_session 2>&1) || :
  printf '\nCantrip setup\n'
  if [[ -n $session_error ]]; then printf '  Repairs require an active Hyprland session: %s\n' "$session_error"; fi
  for id in "${linux_setup_ids[@]}"; do
    case $id in
      config) label='Configuration' ;; model) label='Bundled model' ;; units) label='User services' ;;
      hypr-lua) label='Generated Hyprland Lua' ;; dofile) label='Hyprland dofile and hotkey' ;;
      plugin) label='Omarchy plugin' ;; bar) label='Omarchy bar widget' ;; activation) label='Activation' ;;
    esac
    rc=0; detail=$(linux_setup_probe "$id" 2>&1) || rc=$?
    state=verified mark=✓
    case $rc in
      0) ;; 2) mark=✗ state=pending ;; 3) state='not applicable' ;; 4) state=declined ;;
      5) mark=✗ state=unavailable ;; *) mark=✗ state=blocked ;;
    esac
    i=$((i+1))
    printf '  %s %d. %s [%s] — %s%s\n' "$mark" "$i" "$label" "$id" "$state" "${detail:+: $detail}"
  done
}

linux_activate() {
  local repair=false result running lua_status
  local -a restart=()
  if jq -e '.activation_repair == true' >/dev/null <<<"$status"; then repair=true; fi
  if [[ -n $next ]]; then linux_error "finish $next before activation"; return 1; fi
  linux_setup_guard && linux_check_manager_config && linux_effect lua-check && linux_setup_units false || return
  lua_status=$(linux_effect lua-status) || return
  # lua-status checks conflicts for pending managed reloads. An accepted or
  # completed dofile can also require binding verification without a marker.
  if [[ $lua_status != pending && ( -n $dofile_pending || $(linux_outcome dofile) == completed ) ]]; then
    linux_check_conflict "$cli" "$hotkey" >/dev/null || return
  fi
  if linux_bundled && ! timeout 5s systemctl --user is-active --quiet cantrip-asr.service; then
    if [[ $repair == true ]]; then linux_error 'bundled recognizer is inactive; retry model before activation'; return 1; fi
    linux_setup_model "$units/cantrip-asr.service" "$expected" || return
  fi
  if [[ -n $dofile_pending ]]; then
    linux_offer_dofile && linux_read_checklist && linux_check_manager_config || return
    lua_status=$(linux_effect lua-status) || return
  fi
  if [[ $lua_status == pending ]]; then
    linux_require_idle "$cli" && linux_effect lua-activate-pending || return
  elif [[ $(linux_outcome dofile) == completed ]] && jq -e '.activation_lua == true' >/dev/null <<<"$status"; then
    linux_require_idle "$cli" && linux_effect lua-activate || return
  elif [[ $(linux_outcome dofile) == completed ]]; then
    result=$(linux_effect binding-state "$hotkey") || return
    if [[ $result != loaded && $result != disabled ]]; then
      linux_error 'hotkey not verified; retry dofile before activation'; return 1
    fi
  fi
  running=$("$cli" status --json --no-health) || return
  if ! linux_verify_overlay "$running"; then restart+=(cantrip-overlay.service); fi
  if ! linux_verify_daemon "$running" "$expected" 2>/dev/null; then restart+=(cantrip.service); fi
  if ((${#restart[@]})); then
    if [[ $repair == false ]]; then restart=(cantrip-overlay.service cantrip.service); fi
    linux_require_idle "$cli" && linux_check_manager_config && linux_setup_units false && linux_effect lua-check &&
      timeout 20s systemctl --user restart "${restart[@]}" || return
  fi
  linux_verify_services "$cli" "$expected" && linux_effect activation-verified || return
  if ! timeout 5s systemctl --user is-active --quiet graphical-session.target; then
    echo 'cantrip: graphical-session.target is inactive. For login autostart, use a Hyprland session manager such as UWSM.'
  fi
}

linux_setup_action() {
  local step=$1 previous outcome=completed rc detail lua_status
  previous=$(linux_outcome "$step") || return
  if [[ $step != activation && $step != config && -z $previous && $step != "$next" ]]; then
    linux_error "finish $next before $step can be recorded"; return 1
  fi
  if [[ -n $config_error ]]; then linux_error "$config_error"; return 1; fi
  if [[ $step == activation ]]; then
    if ! jq -e '.activation_pending == true' >/dev/null <<<"$status"; then
      if [[ -n $next ]]; then linux_error "finish $next before activation"; return 1; fi
      lua_status=$(linux_effect lua-status) || return
      if [[ $lua_status != pending ]] && linux_verify_services "$cli" "$expected" 1 >/dev/null 2>&1; then return 0; fi
      linux_setup_guard && linux_effect activation-needed && linux_read_checklist || return
    fi
    linux_activate
    return
  fi
  # A verified file is a no-op even when the user manages the chord separately.
  if [[ $step == hypr-lua && $previous == completed && $(linux_effect lua-status 2>/dev/null) == current ]]; then return 0; fi
  linux_setup_guard || return
  # Keep first-run preflight strict, but allow an answered dofile to be
  # declined with a manual chord. Accepted repairs check before applying.
  if [[ -n $next && ( $step != dofile || -z $previous ) ]]; then
    linux_check_conflict "$cli" "$hotkey" >/dev/null || return
  fi
  case $step in
    config)
      if [[ $cli_link_status == blocked ]]; then
        linux_error "cannot repair stable CLI link at $cli_link; move the conflicting entry aside and retry config"; return 1
      fi
      if [[ $cli_link_status == repair ]]; then linux_effect activation-needed || return; fi
      if [[ $next == config || $config_present == false || $cli_link_status == repair ]] || jq -e '.kind | startswith("older_")' >/dev/null <<<"$status"; then
        linux_in_user_manager "$cli" setup --prepare || return
      fi
      return 0 ;;
    model)
      linux_check_manager_config || return
      if ! linux_bundled; then echo 'cantrip: keeping the configured recognizer; setup does not contact that provider'
      elif [[ $previous != completed || ${2:-false} == true ]]; then
        linux_setup_model "$units/cantrip-asr.service" "$expected" "${2:-false}" || return
      fi ;;
    units) linux_check_manager_config && linux_setup_units true || return ;;
    hypr-lua) linux_effect lua-install && linux_effect lua-check || return ;;
    dofile)
      rc=0; linux_offer_dofile || rc=$?
      case $rc in
        0) ;;
        2)
          if [[ -n $previous ]]; then linux_effect reconsider dofile declined; return; fi
          outcome=declined ;;
        3) outcome=not_applicable ;;
        *) return 1 ;;
      esac ;;
    plugin)
      rc=0; detail=$(linux_check_plugin 2>&1) || rc=$?
      case $rc in
        0) ;;
        2) mkdir -p -- "$(dirname -- "$link")" && ln -sT -- "$plugin" "$link" && linux_check_plugin || return ;;
        *) printf '%s\n' "$detail" >&2; return 1 ;;
      esac ;;
    bar)
      if command -v omarchy >/dev/null; then linux_check_plugin || return 1; fi
      rc=0; linux_offer_bar || rc=$?
      case $rc in
        0) ;;
        2) linux_effect reconsider bar declined; return ;;
        3) outcome=not_applicable ;;
        *) return 1 ;;
      esac ;;
  esac
  if [[ $previous == completed || $previous == "$outcome" ]]; then
    if [[ $step == bar && $outcome == completed ]]; then
      # Retire verified staged ownership without an additional step receipt.
      linux_effect bar-settle || return
    fi
    return 0
  fi
  if [[ -n $previous ]]; then linux_effect reconsider "$step" "$outcome"
  else "$cli" setup --record-step "$step" "$outcome"; fi
}

linux_setup_continue() {
  local step
  if jq -e '.kind | startswith("older_")' >/dev/null <<<"$status"; then
    linux_setup_action config && linux_read_checklist || return
  fi
  while :; do
    step=$next
    if [[ -n $step && $step != dofile && -n $dofile_pending ]]; then
      linux_setup_action dofile && linux_read_checklist || return
      continue
    fi
    if [[ -z $step ]]; then
      if jq -e '.activation_pending == true' >/dev/null <<<"$status"; then linux_activate; else return 0; fi
      return
    fi
    # A pre-activation edit may make the already recorded generated file stale.
    if [[ $step == dofile ]] && ! linux_effect lua-check >/dev/null 2>&1; then
      linux_setup_action hypr-lua || return
    fi
    linux_setup_action "$step" && linux_read_checklist || return
  done
}

linux_advance_verified() {
  local session_error=''
  # Never infer optional consent from a missing check or create a new owner
  # here. These checks can settle an effect already verified on resume.
  while [[ -n $next && $next != config ]]; do
    if [[ $next == hypr-lua ]]; then
      linux_effect lua-installed >/dev/null 2>&1 || break
    else
      if [[ $next == dofile ]]; then session_error=$(linux_session 2>&1) || :; fi
      linux_setup_probe "$next" >/dev/null 2>&1 || break
    fi
    "$cli" setup --record-step "$next" completed && linux_read_checklist || return
  done
}

linux_session_setup() {
  local cli=$1 units=$2 plugin=$3 mode=$4 status next config_error config_present=false expected='' hotkey='' lua=''
  local cli_link cli_link_status dofile_pending link=$HOME/.config/omarchy/plugins/idlehands.cantrip
  local choice id last=0 first=true legacy=false legacy_answer='' legacy_answer_set=false
  linux_require_tools jq || return
  linux_read_checklist || return
  if [[ $mode == resume ]]; then linux_setup_continue; return; fi
  while :; do
    linux_print_checklist
    if [[ ! -t 0 && -z $next ]] && ! read -t 0 -r; then return "$last"; fi
    printf 'Select a number or ID to retry, c to continue, r to refresh, or q to quit: '
    if ! IFS= read -r choice; then
      printf '\n'
      # Only an empty EOF on first run keeps the legacy ordered default.
      if [[ ! -t 0 && $first == true && -n $next && -z $choice ]]; then
        linux_read_checklist && linux_setup_continue || last=$?
        linux_read_checklist && linux_print_checklist || return 1
      fi
      return "$last"
    fi
    [[ ${choice,,} != q && ${choice,,} != quit ]] || return 0
    linux_read_checklist || return
    last=0
    if [[ ! -t 0 && $first == true && -n $next ]]; then
      # A blank legacy answer means No, not a menu default or missing input.
      case ${choice,,} in
        ''|y|yes|n|no) legacy=true legacy_answer=$choice legacy_answer_set=true choice=c ;;
      esac
    fi
    case ${choice,,} in
      r|refresh) ;;
      ''|c|continue) linux_setup_continue || last=$? ;;
      [1-8]|config|model|units|hypr-lua|dofile|plugin|bar|activation)
        id=${choice,,}
        if [[ $id == [1-8] ]]; then id=${linux_setup_ids[id-1]}; fi
        linux_setup_action "$id" true && linux_read_checklist && linux_advance_verified || last=$? ;;
      *) printf 'Unknown setup selection. Choose a row by number or ID, or enter c, r or q.\n' ;;
    esac
    first=false legacy_answer_set=false
    linux_read_checklist || return
    # Piped answers end with the ordered pass; the rest are not menu choices.
    if [[ $legacy == true ]]; then linux_print_checklist; return "$last"; fi
  done
}

# Stop and disable only the units loaded from this install's unit directory.
linux_disable_units() {
  local units=$1 unit fragment
  local -a disable=()
  for unit in cantrip.service cantrip-overlay.service cantrip-asr.service; do
    if ! fragment=$(linux_fragment "$unit"); then
      linux_error "cannot verify ownership of $unit; check user systemd and retry removal"
      return 1
    fi
    if [[ -n $fragment && $fragment -ef $units/$unit ]]; then disable+=("$unit"); fi
  done
  if ((${#disable[@]})); then timeout 20s systemctl --user disable --now "${disable[@]}"; fi
}

linux_session_remove() {
  local cli=$1 units=$2 plugin=$3 lua status attempt
  local link=$HOME/.config/omarchy/plugins/idlehands.cantrip
  linux_require_idle "$cli" && linux_effect lua-pre-remove || return
  status=$("$cli" setup --status --json) || return
  attempt=$(jq -r '.bar_attempt // ""' <<<"$status") || return
  linux_disable_units "$units" || return
  if [[ $attempt == attempted ]]; then
    if [[ $(linux_bar_widget_enabled) == true ]]; then linux_bar_ambiguous || :; fi
  elif [[ $(linux_outcome bar) == completed || $attempt == verified ]]; then
    timeout 30s omarchy plugin disable idlehands.cantrip || return
  fi
  if [[ -L $link && $link -ef $plugin ]]; then rm -- "$link" || return; fi
  lua=$(linux_effect lua-remove) || return
  if [[ -n $lua ]]; then
    printf 'cantrip: remove this line from your Hyprland Lua config, then run hyprctl reload:\n  %s\n' "$(linux_dofile "$lua")"
  fi
}

linux_session_restart() {
  local cli=$1 units=$2 expected info
  linux_require_idle "$cli" && linux_effect lua-check || return
  linux_require_unit cantrip.service "$units" >/dev/null && linux_require_unit cantrip-overlay.service "$units" >/dev/null || return
  info=$(linux_effect config) && expected=$(jq -ec '.expected' <<<"$info") || return
  # An upgrade may have replaced the unit files.
  timeout 20s systemctl --user daemon-reload || return
  if linux_bundled && timeout 5s systemctl --user is-enabled --quiet cantrip-asr.service; then
    linux_require_unit cantrip-asr.service "$units" >/dev/null && linux_require_idle "$cli" &&
      timeout 20s systemctl --user restart cantrip-asr.service || return
  fi
  linux_require_idle "$cli" && linux_effect lua-check &&
    timeout 20s systemctl --user restart cantrip-overlay.service cantrip.service || return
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
  linux_check_conflict "$PWD/bin/cantrip" "$hotkey" >/dev/null
  linux_check_user_manager "$PWD/bin/cantrip"
  if jq -e '.setup.next_step == "model"' >/dev/null <<<"$status"; then
    linux_stop_changed_source_model "$prefix"
  fi
  linux_stage_source "$prefix"
  # Piped source setup historically runs the ordered flow (including retrying
  # activation). A healthy completed source setup still opens read-only checks.
  if [[ ! -t 0 ]] && jq -e '.setup.next_step != "" or .setup.activation_pending == true' >/dev/null <<<"$status"; then
    "$cli"
  else
    "$cli" setup
  fi
  if ! command -v cantrip >/dev/null; then echo 'cantrip: add ~/.local/bin to PATH to run cantrip by name'; fi
}

linux_main() {
  local action=$1; shift
  case "$action" in
    source-setup) linux_source_setup "$@" ;;
    stage-source) linux_stage_source "$@" ;;
    idle) linux_require_idle "${1:-}" ;;
    session-setup) linux_session_setup "$@" ;;
    session-remove) linux_session_remove "$@" ;;
    session-restart) linux_session_restart "$@" ;;
    disable-units) linux_disable_units "$1" ;;
    *) return 2 ;;
  esac
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  set -euo pipefail
  linux_main "$@"
fi
