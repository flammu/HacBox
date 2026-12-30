#!/usr/bin/env bash
# Check one native ZIP/DMG pair built from the current checkout. No installation.
set -euo pipefail

if [[ $# -ne 1 || "$1" != *-macos-arm64.zip ]]; then
  echo 'Usage: scripts/test_macos_distribution.sh desktop/dist/HacBox-vX.Y.Z-macos-arm64.zip' >&2
  exit 2
fi
if [[ "$(uname -s)-$(uname -m)" != Darwin-arm64 ]]; then
  echo 'Run the macOS distribution tests on Apple Silicon.' >&2
  exit 1
fi
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ZIP="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
DMG="${ZIP%.zip}.dmg"
cd "$ROOT"
for package in "$ZIP" "$DMG"; do
  # Check this exact file even when other versions are present.
  (cd "$(dirname "$package")" && shasum -a 256 "$(basename "$package")") | diff - "$package.sha256"
done

WORK="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/HacBox check.XXXXXXXX")"
volume="$WORK/volume"
mounted=0
cleanup() {
  if [[ "$mounted" == 1 ]]; then
    diskutil eject "$volume" || return 1
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT
mkdir "$volume"
ditto -x -k "$ZIP" "$WORK/extracted"
app="$WORK/extracted/HacBox.app"
codesign --verify --deep --strict --verbose=2 "$app"
hdiutil verify -quiet "$DMG"
hdiutil attach -readonly -nobrowse -noautoopen -mountpoint "$volume" "$DMG"
mounted=1
test "$(readlink "$volume/Applications")" = /Applications
codesign --verify --deep --strict "$volume/HacBox.app"
diff -qr "$volume/HacBox.app" "$app"
diskutil eject "$volume"
mounted=0
echo 'ARM64 checksums, signatures and ZIP/DMG contents match.'

export HACBOX_TEST_MACOS_ZIP="$ZIP" HACBOX_TEST_MACOS_APP="$app" RUNE_LOGIN_ITEM=memory
(cd core-daemon && go test -mod=readonly -count=1 ./cmd/hacbox-update)
node scripts/test_desktop_macos.mjs "$app"
node scripts/test_macos_network.mjs "$app/Contents/MacOS/hacbox-core"
(
  cd desktop
  # Give the non-isolated core a clean user-wide proxy journal.
  export CARGO_HOME="${CARGO_HOME:-$HOME/.cargo}" RUSTUP_HOME="${RUSTUP_HOME:-$HOME/.rustup}"
  export HOME="$WORK/home"
  mkdir "$HOME"
  # Match the workspace test feature set so Cargo reuses the same Rune build.
  cargo test --locked --workspace packaged_macos_background
  test ! -e "$HOME/Library/Application Support/HacBox/macos-proxy.json"
)
