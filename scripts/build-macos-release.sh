#!/usr/bin/env bash
set -euo pipefail

export CGO_ENABLED=0
go run ./scripts/with-mygo-patch tool mygo build -platform darwin/arm64 -sign -

stage=dist/mygo/darwin-arm64
version=$(jq -er .version mygo.json)
slug=$(jq -er .slug mygo.json)
app="$stage/SSH-Guard.app"
dmg="$stage/$slug-$version-arm64.dmg"
archive="$stage/$slug-$version-darwin-arm64.tar.gz"

test "$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' "$app/Contents/Info.plist")" = 13.0
test -f "$app/Contents/Resources/libghostty-vt.dylib"
go version -m "$app/Contents/MacOS/SSH-Guard" | grep -F 'CGO_ENABLED=0'
codesign --verify --deep --strict --verbose=2 "$app"
hdiutil verify "$dmg"

mkdir -p release-mac
cp "$dmg" release-mac/SSH-Guard-macOS-arm64.dmg
shopt -s nullglob
cp "$archive" "$stage/update-darwin-arm64.json" "$stage"/*.delta release-mac/
go run scripts/verify-release-assets.go mygo.json release-mac "v$version" darwin-arm64
