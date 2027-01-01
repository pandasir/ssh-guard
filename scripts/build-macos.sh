#!/usr/bin/env bash
set -euo pipefail

arch="${1:-$(go env GOHOSTARCH)}"
out="${2-bin}"
case "$arch" in
  arm64) machine=arm64 ;;
  amd64) machine=x86_64 ;;
  *) echo "Unsupported macOS architecture: $arch" >&2; exit 2 ;;
esac

args=(-platform "darwin/$arch" -sign "${CODESIGN_IDENTITY:--}")
if [[ "${SKIP_DMG:-0}" == 1 ]]; then
  args+=(-skip-dmg)
fi
CGO_ENABLED=0 go run ./scripts/with-mygo-patch tool mygo build "${args[@]}"

stage="dist/mygo/darwin-$arch"
app="$stage/SSH-Guard.app"
exe="$app/Contents/MacOS/SSH-Guard"
lib="$app/Contents/Resources/libghostty-vt.dylib"
test "$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$app/Contents/Info.plist")" = 13.0
lipo "$exe" -verify_arch "$machine"
lipo "$lib" -verify_arch "$machine"
go version -m "$exe" | grep -F 'CGO_ENABLED=0'
codesign --verify --strict "$lib"
codesign --verify --deep --strict --verbose=2 "$app"

if [[ "${SKIP_DMG:-0}" == 1 ]]; then
  exit 0
fi

slug=$(plutil -extract slug raw -o - mygo.json)
version=$(plutil -extract version raw -o - mygo.json)
dmg="$stage/$slug-$version-$arch.dmg"
hdiutil verify -quiet "$dmg"
if [[ -n "$out" ]]; then
  mkdir -p "$out"
  cp "$dmg" "$out/SSH-Guard-macOS-$arch.dmg"
fi
