#!/usr/bin/env bash

swift_has_required_version() {
  local version
  version=$(swift --version 2>/dev/null) &&
    [[ $version =~ Swift[[:space:]]version[[:space:]]([0-9]+)\.([0-9]+) ]] &&
    ((BASH_REMATCH[1] > 6 || (BASH_REMATCH[1] == 6 && BASH_REMATCH[2] >= 2)))
}

bundle() {
  local root mac_dir build_dir swift_dir identity keychain version=0.1.0 build=1
  local cli_version='' # Empty for source builds, which take the version from Git.
  local app new_app swift_bin shader
  local -a signing=(--force --options runtime --timestamp=none)
  root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
  mac_dir="$root/macos"
  if (($# == 0)); then
    # The pre-pull updater calls this helper without arguments and opens the app itself.
    # shellcheck source=macos/scripts/setup.sh
    source "$mac_dir/scripts/setup.sh"
    mac_setup legacy-update
    return
  fi
  case "$1:$#" in
    --ad-hoc:2|--ad-hoc:4)
      identity=-
      build_dir=$2
      swift_dir="$build_dir/swift"
      if (($# == 4)); then version=$3; build=$4; cli_version=$version; fi
      ;;
    --identity:3)
      identity=$2
      build_dir=$3
      swift_dir="$mac_dir/.build"
      ;;
    --release:6)
      identity=$2
      keychain=$3
      build_dir=$4
      swift_dir="$build_dir/swift"
      version=$5
      build=$6
      cli_version=$version
      signing=(--force --options runtime --timestamp --keychain "$keychain")
      ;;
    *)
      echo 'Use make setup to install Cantrip or make check-mac for isolated verification.' >&2
      return 2
      ;;
  esac
  if [[ $build_dir != /* || ( $1 != --ad-hoc && ! $identity =~ ^[[:xdigit:]]{40}$ ) ||
    ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ || ! $build =~ ^[1-9][0-9]*$ ]]; then
    echo 'cantrip: invalid bundle identity, build path or version' >&2
    return 2
  fi
  if ! swift_has_required_version; then
    echo 'cantrip: Swift 6.2 or newer is required to build without unused FluidAudio components; select Xcode 26 or newer' >&2
    return 1
  fi
  app="$build_dir/Cantrip.app"
  if [[ -e $app || -L $app ]]; then
    echo "[cantrip] refusing to build over $app" >&2
    return 1
  fi
  # Construct the bundle only in the caller's scratch directory.
  new_app="$build_dir/new/Cantrip.app"

  echo '[cantrip] building Go daemon (darwin/arm64)...'
  (cd "$root" && GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$cli_version" -o "$build_dir/cantrip" ./cmd/cantrip)

  echo '[cantrip] building Swift host (release)...'
  local -a swift_build=(swift build --package-path "$mac_dir" --scratch-path "$swift_dir" -c release)
  swift_bin="$swift_dir/release"
  if [[ $1 == --release || $# == 4 ]]; then
    swift_build+=(--arch arm64 --only-use-versions-from-resolved-file)
    swift_bin=$("${swift_build[@]}" --show-bin-path)
  fi
  "${swift_build[@]}" -Xswiftc -file-prefix-map -Xswiftc "$root=." -Xswiftc -debug-prefix-map -Xswiftc "$root=."

  echo '[cantrip] assembling Cantrip.app...'
  mkdir "$build_dir/new"
  mkdir -p "$new_app/Contents/MacOS" "$new_app/Contents/Resources"

  cp "$swift_bin/CantripApp" "$new_app/Contents/MacOS/CantripApp"
  cp "$build_dir/cantrip" "$new_app/Contents/MacOS/cantrip"
  chmod +x "$new_app/Contents/MacOS/CantripApp" "$new_app/Contents/MacOS/cantrip"
  cp "$root/LICENSE" "$root/THIRD_PARTY_NOTICES.md" "$mac_dir/Resources/Cantrip.icns" "$new_app/Contents/Resources/"

  # The persistent SwiftPM build directory can retain unused dependency bundles.
  cp -R "$swift_bin/CantripApp_CantripApp.bundle" "$new_app/Contents/Resources/"
  # Command Line Tools put the shader at the top of the bundle; Xcode puts it in Contents/Resources.
  shader=$(find "$new_app/Contents/Resources/CantripApp_CantripApp.bundle" -type f -name EdgeGlow.metal)
  if ! cmp -s "$mac_dir/Sources/CantripApp/EdgeGlow.metal" "$shader"; then
    echo '[cantrip] EdgeGlow.metal is missing or differs from source in the SwiftPM resource bundle' >&2
    return 1
  fi

  cat > "$new_app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleName</key>
    <string>Cantrip</string>
    <key>CFBundleDisplayName</key>
    <string>Cantrip</string>
    <key>CFBundleIdentifier</key>
    <string>dev.idlehands.cantrip</string>
    <key>CFBundleVersion</key>
    <string>$build</string>
    <key>CFBundleShortVersionString</key>
    <string>${version%%-*}</string>
    <key>CFBundleExecutable</key>
    <string>CantripApp</string>
    <key>CFBundleIconFile</key>
    <string>Cantrip</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>LSMinimumSystemVersion</key>
    <string>14.0</string>
    <key>LSUIElement</key>
    <true/>
    <key>NSMicrophoneUsageDescription</key>
    <string>Cantrip captures your microphone while dictating so it can transcribe speech locally or via your configured ASR server.</string>
</dict>
</plist>
PLIST

  echo '[cantrip] signing Cantrip.app...'
  codesign "${signing[@]}" --sign "$identity" "$new_app/Contents/MacOS/cantrip"
  # Signing the app signs its main executable (the Swift host) and seals the bundle.
  codesign "${signing[@]}" --entitlements "$mac_dir/Resources/Cantrip.entitlements" --sign "$identity" "$new_app"
  codesign --verify --deep --strict "$new_app"
  mv "$new_app" "$app"

  printf '[cantrip] built %s\n' "$app"
}

# Legacy updates source setup.sh, which sources this file for the Swift version check.
if [[ ${BASH_SOURCE[0]} == "$0" && ${#BASH_SOURCE[@]} -eq 1 ]]; then
  set -euo pipefail
  bundle "$@"
fi
