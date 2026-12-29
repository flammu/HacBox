#!/usr/bin/env bash
# build.sh --check [arm64]
# build.sh <staged HacBox.app> arm64 <output host entitlements>
set -euo pipefail

BASE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$BASE/../../../.." && pwd)"
EXT=com.hacrubin.hacbox.transparent
ARCH="${2:-}"
if [[ "$1" == --check && -z "$ARCH" ]]; then ARCH="$(uname -m)"; fi
if [[ "$ARCH" != arm64 || "$(uname -m)" != arm64 ]]; then
  echo "HacBox Network Extension requires Apple Silicon (arm64)." >&2
  exit 1
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/hacbox-transparent.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
if [[ "$1" == --check ]]; then
  MODE=check
  python3 -B "$BASE/test_prepare.py"
  APP="$WORK/HacBox.app"
  HOST="$WORK/host.entitlements"
  mkdir -p "$APP/Contents"
  cp "$BASE/../Info.plist" "$APP/Contents/"
else
  MODE=release
  APP="$1"
  HOST="${3:-}"
  if [[ -z "$HOST" ]]; then echo "Missing output host entitlements" >&2; exit 1; fi
  if [[ -z "${HACBOX_MACOS_APP_PROFILE:-}" && -z "${HACBOX_MACOS_TRANSPARENT_PROFILE:-}" ]]; then
    cp "$BASE/../HacBox.entitlements" "$HOST"
    echo "HacBox Network Extension omitted (no Developer ID provisioning profiles)."
    exit 0
  fi
  if [[ -z "${HACBOX_MACOS_APP_PROFILE:-}" || -z "${HACBOX_MACOS_TRANSPARENT_PROFILE:-}" ]]; then
    echo "Set both Developer ID provisioning profiles." >&2
    exit 1
  fi
  if [[ "${HACBOX_MACOS_SIGN_IDENTITY:--}" == - ]]; then
    echo "A Developer ID signing identity is required for the Network Extension." >&2
    exit 1
  fi
  security cms -D -i "$HACBOX_MACOS_APP_PROFILE" -o "$WORK/app.plist"
  security cms -D -i "$HACBOX_MACOS_TRANSPARENT_PROFILE" -o "$WORK/extension.plist"
fi

BUNDLE="$APP/Contents/Library/SystemExtensions/$EXT.systemextension"
BIN="$BUNDLE/Contents/MacOS/$EXT"
mkdir -p "$(dirname "$BIN")"
python3 "$BASE/prepare.py" "$APP/Contents" "$BUNDLE/Contents" "$WORK" "$HOST" "$MODE"
plutil -lint "$BUNDLE/Contents/Info.plist" "$HOST" "$WORK/extension.entitlements"

export MACOSX_DEPLOYMENT_TARGET=13.0
CLANG=(xcrun clang -arch "$ARCH" -mmacosx-version-min=13.0 -O2 -Wall -Werror -fobjc-arc -fmodules -fblocks
  -fmodules-cache-path="$WORK/modules" -I"$WORK")
(
  cd "$ROOT/core-daemon"
  env GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 go build -tags=hacbox_transparent -trimpath \
    -buildmode=c-archive -o "$WORK/hbflow.a" ./internal/winbridge/macprovider
)
"${CLANG[@]}" "$BASE/Provider.m" "$WORK/hbflow.a" -framework Foundation -framework CoreFoundation \
  -framework NetworkExtension -framework Network -framework Security -lbsm -lresolv -o "$BIN"
lipo "$BIN" -verify_arch "$ARCH"
if [[ "$MODE" == check ]]; then
  "${CLANG[@]}" "$BASE/NativeTests.m" "$WORK/hbflow.a" -framework AppKit -framework Foundation -framework CoreFoundation \
    -framework SystemExtensions -framework NetworkExtension -framework Network -framework Security -lbsm -lresolv -o "$WORK/check"
  "$WORK/check"
  exit 0
fi

cp "$HACBOX_MACOS_APP_PROFILE" "$APP/Contents/embedded.provisionprofile"
cp "$HACBOX_MACOS_TRANSPARENT_PROFILE" "$BUNDLE/Contents/embedded.provisionprofile"
codesign --force --sign "$HACBOX_MACOS_SIGN_IDENTITY" --options runtime --timestamp \
  --entitlements "$WORK/extension.entitlements" "$BUNDLE"
codesign --verify --strict --verbose=2 "$BUNDLE"
