#!/usr/bin/env bash
set -euo pipefail

arch=$(uname -m)
if [[ "$arch" == x86_64 ]]; then
  arch=amd64
fi
APP_PATH="${1:-dist/mygo/darwin-$arch/SSH-Guard.app}"

if [ ! -d "$APP_PATH" ]; then
  echo "未找到应用包: $APP_PATH"
  echo "用法: ./scripts/fix-mac-gatekeeper.sh /路径/到/SSH-Guard.app"
  exit 1
fi

echo "=== 正在清除 macOS Quarantine 隔离属性 ==="
xattr -cr "$APP_PATH"

SIGN_ID="${CODESIGN_IDENTITY:--}"
echo "=== 正在进行本地签名 (Identity: ${SIGN_ID}) ==="
if [ -d "$APP_PATH/Contents/Resources" ]; then
  while IFS= read -r -d '' dylib; do
    echo "  - 签名动态库: ${dylib}"
    codesign --force --sign "$SIGN_ID" "$dylib"
  done < <(find "$APP_PATH/Contents/Resources" -maxdepth 2 -name "*.dylib" -print0)
fi
codesign --force --deep --sign "$SIGN_ID" "$APP_PATH"

echo "=== 校验签名完整性 ==="
codesign --verify --deep --strict --verbose=2 "$APP_PATH"

echo "✅ 处理完成！现在可直接双击打开或执行: open \"$APP_PATH\""
