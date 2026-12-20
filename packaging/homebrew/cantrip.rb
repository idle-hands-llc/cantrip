cask "cantrip" do
  version "@VERSION@"
  sha256 "@ZIP_SHA256@"

  url "@ZIP_URL@"
  name "Cantrip"
  desc "Voice-to-text dictation with local speech recognition"
  homepage "https://github.com/idle-hands-llc/cantrip"

  depends_on arch: :arm64
  depends_on macos: :sonoma

  app "Cantrip.app"
  binary "#{appdir}/Cantrip.app/Contents/MacOS/cantrip"

  uninstall quit: "dev.idlehands.cantrip"

  zap trash: [
    "~/.cache/cantrip",
    "~/.config/cantrip",
    "~/.local/state/cantrip",
  ]

  caveats <<~EOS
    Open Cantrip to complete first-run setup.
    Before uninstalling, run `cantrip setup --remove` to undo per-user setup.
  EOS
end
