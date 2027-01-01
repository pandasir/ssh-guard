#!/usr/bin/env bash
set -euo pipefail

arch="${1:-$(go env GOHOSTARCH)}"
out="release-mac/$arch"
CODESIGN_IDENTITY=- SKIP_DMG=0 bash scripts/build-macos.sh "$arch" "$out"

target="darwin-$arch"
stage="dist/mygo/$target"
version=$(jq -er .version mygo.json)
slug=$(jq -er .slug mygo.json)
archive="$stage/$slug-$version-$target.tar.gz"

shopt -s nullglob
cp "$archive" "$stage/update-$target.json" "$stage"/*.delta "$out/"
go run scripts/verify-release-assets.go mygo.json "$out" "v$version" "$target"
