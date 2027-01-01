#!/usr/bin/env bash
set -euo pipefail

# 自动启用多级 Go 模块代理（解决直连超时问题；如已自定义 GOPROXY 则沿用）
export GOPROXY="${GOPROXY:-https://proxy.golang.org,https://goproxy.cn,direct}"

chmod +x scripts/fix-mac-gatekeeper.sh

echo "=== [1/2] 运行单元测试与 MyGo UI 静态检查 ==="
go run ./scripts/with-mygo-patch test -v -race ./...
go run ./scripts/with-mygo-patch tool mygo vet .

echo "=== [2/2] 构建并校验 macOS 应用和安装镜像 ==="
out=bin
if [[ "${MAKE_DMG:-1}" != 1 ]]; then
  out=""
fi
bash scripts/build-macos.sh "${MAC_ARCH:-arm64}" "$out"
