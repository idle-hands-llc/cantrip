#!/usr/bin/env bash
set -euo pipefail

# Keep substituted values literal in both sed and systemd unit files. Spaces
# are supported by the quotes in the templates and % is escaped. systemd keeps
# an escaped $ as $$ in the executable path, so paths cannot contain $.
unit_value() {
  local value=$1
  case "$value" in
    /*) ;;
    *) printf 'cantrip: expected an absolute path: %s\n' "$value" >&2; return 1 ;;
  esac
  case "$value" in
    *[[:cntrl:]\\\"\$]*) printf 'cantrip: unsupported characters in unit path: %s\n' "$value" >&2; return 1 ;;
  esac
  value=${value//%/%%}
  value=${value//&/\\&}
  printf '%s' "${value//|/\\|}"
}

render_unit() {
  local template=$1 prefix uv_bin='' uv_path
  prefix=$(unit_value "$2")
  if [[ $template == */cantrip-asr.service ]]; then
    if (($# >= 3)); then
      uv_path=$3
    else
      uv_path=$(type -P uv) || { echo 'cantrip: uv is required on PATH to install the local recognizer' >&2; return 1; }
      uv_path=$(CDPATH='' cd -- "$(dirname "$uv_path")" && pwd -P)/${uv_path##*/}
    fi
    uv_bin=$(unit_value "$uv_path")
  fi
  sed -e "s|@PREFIX@|$prefix|g" -e "s|@UV_BIN@|$uv_bin|g" "$template"
}

render_unit "$@"
