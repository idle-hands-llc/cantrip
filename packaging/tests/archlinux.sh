#!/usr/bin/env bash
set -euo pipefail

check_installed_renderer() (
  local src=$1 qsb=/usr/lib/qt6/bin/qsb
  # qsb is a build dependency, not required for built-in renders. Hide just
  # the tool in this disposable container; keep Qt's runtime libraries intact.
  mv -- "$qsb" "$qsb.cantrip-proof"
  trap 'mv -- "$qsb.cantrip-proof" "$qsb"' EXIT
  timeout 240s runuser -u builder -- env -i PATH=/usr/bin HOME=/home/builder \
    python3 "$src/overlay/tests/offscreen/installed.py" /usr/bin/cantrip "$qsb.cantrip-proof"
)

check_package() {
  local package path notice private_theme=/home/builder/.config/cantrip/themes/local.frag
  local -a new_paths=()

  # pacman's downloader seccomp sandbox does not work under x86 emulation on Apple Silicon.
  case $HOST_ARCH in
    arm64|aarch64) sed -i '/^\[options\]/a DisableSandboxSyscalls' /etc/pacman.conf ;;
  esac
  pacman -Syu --noconfirm base-devel namcap python-pillow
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
  for path in /usr/bin/cantrip /usr/lib/cantrip/cantrip-theme-render /usr/share/cantrip/overlay/GlowEffect.qml; do
    grep -Fxq "$path" /tmp/cantrip-paths
  done
  while IFS= read -r path; do
    if [[ ! -e $path && ! -L $path ]]; then new_paths+=("$path"); fi
  done < /tmp/cantrip-paths

  pacman -U --noconfirm "$package" | tee /tmp/cantrip-install.log
  grep -F 'first-run setup' /tmp/cantrip-install.log
  [[ $(runuser -u builder -- cantrip --version) == "cantrip $(sed -n 's/^_version=//p' PKGBUILD)" ]]
  for notice in LICENSE THIRD_PARTY_NOTICES.md; do
    cmp "src/"cantrip-*/"$notice" "/usr/share/licenses/cantrip/$notice"
  done
  runuser -u builder -- install -D -m 600 /dev/null "$private_theme"
  printf '%s\n' 'user theme fixture' | runuser -u builder -- tee "$private_theme" >/dev/null
  pacman -U --noconfirm "$package" | tee /tmp/cantrip-upgrade.log
  grep -F 'cantrip restart' /tmp/cantrip-upgrade.log
  check_installed_renderer "src/"cantrip-*
  pacman -R --noconfirm cantrip | tee /tmp/cantrip-remove.log
  grep -F 'cantrip setup --remove' /tmp/cantrip-remove.log
  grep -Fxq 'user theme fixture' "$private_theme"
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
