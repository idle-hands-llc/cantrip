#!/usr/bin/env bash
set -euo pipefail

check_package() {
  local package path notice
  local -a new_paths=()

  # pacman's downloader seccomp sandbox does not work under x86 emulation on Apple Silicon.
  case $HOST_ARCH in
    arm64|aarch64) sed -i '/^\[options\]/a DisableSandboxSyscalls' /etc/pacman.conf ;;
  esac
  pacman -Syu --noconfirm base-devel namcap
  useradd --create-home builder
  printf '%s\n' 'builder ALL=(root) NOPASSWD: /usr/bin/pacman' > /etc/sudoers.d/makepkg
  cp /input/PKGBUILD /input/cantrip.install /input/cantrip-*.tar.gz /home/builder/
  chown -R builder:builder /home/builder
  cd /home/builder
  runuser -u builder -- makepkg --syncdeps --noconfirm
  # makepkg may also emit a separate cantrip-debug package.
  package=$(runuser -u builder -- makepkg --packagelist | grep -E '/cantrip-[0-9]')
  namcap PKGBUILD "$package" 2>&1 | tee /tmp/namcap.log
  if grep -E ' E: |^Error:' /tmp/namcap.log; then return 1; fi

  pacman -Qlpq "$package" > /tmp/cantrip-paths
  grep -Fxq '/usr/bin/cantrip' /tmp/cantrip-paths
  while IFS= read -r path; do
    if [[ ! -e $path && ! -L $path ]]; then new_paths+=("$path"); fi
  done < /tmp/cantrip-paths

  pacman -U --noconfirm "$package" | tee /tmp/cantrip-install.log
  grep -F 'first-run setup' /tmp/cantrip-install.log
  for notice in LICENSE THIRD_PARTY_NOTICES.md; do
    cmp "src/"cantrip-*/"$notice" "/usr/share/licenses/cantrip/$notice"
  done
  pacman -U --noconfirm "$package" | tee /tmp/cantrip-upgrade.log
  grep -F 'cantrip restart' /tmp/cantrip-upgrade.log
  pacman -R --noconfirm cantrip | tee /tmp/cantrip-remove.log
  grep -F 'cantrip setup --remove' /tmp/cantrip-remove.log
  for path in "${new_paths[@]}"; do
    if [[ -e $path || -L $path ]]; then
      printf 'cantrip: path remains after package removal: %s\n' "$path" >&2
      return 1
    fi
  done
  # The release build ships only a package that passed every check above.
  if [[ -n ${EXPORT_DIR:-} ]]; then
    mkdir -p -- "$EXPORT_DIR"
    cp -- "$package" "$EXPORT_DIR/"
  fi
}

check_package
