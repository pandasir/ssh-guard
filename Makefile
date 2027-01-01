BUILD_DIR=bin
MAC_ARCH ?= $(shell go env GOHOSTARCH)
export GOPROXY ?= https://proxy.golang.org,https://goproxy.cn,direct

.PHONY: tidy test vet dev-desktop build-desktop-mac build-desktop-mac-m4 build-desktop-mac-intel build-desktop-linux build-desktop-win build-desktop-win-nsis fix-mac-sign clean

tidy:
	go mod tidy

test:
	go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -run '^TestSSHGuardSearch'
	go run ./scripts/with-mygo-patch test -v -race ./...

vet:
	go run ./scripts/with-mygo-patch tool mygo vet .

# --- Desktop Edition (MyGo Pure-Go Native UI + Ghostty libghostty-vt, Zero WebView) ---

dev-desktop:
	go run ./scripts/with-mygo-patch tool mygo dev

build-desktop-mac-m4: MAC_ARCH = arm64
build-desktop-mac-intel: MAC_ARCH = amd64
build-desktop-mac build-desktop-mac-m4 build-desktop-mac-intel:
	bash scripts/build-macos.sh "$(MAC_ARCH)" "$(BUILD_DIR)"

build-desktop-linux:
	CGO_ENABLED=0 go run ./scripts/with-mygo-patch tool mygo build -platform linux/amd64,linux/arm64

fix-mac-sign:
	./scripts/fix-mac-gatekeeper.sh "dist/mygo/darwin-$(MAC_ARCH)/SSH-Guard.app"

build-desktop-win: build-desktop-win-nsis

build-desktop-win-nsis:
	@set -euo pipefail; \
	cleanup() { rm -rf internal/desktopui/nativeembed dist/mygo-portable; }; \
	trap cleanup EXIT; \
	GOFLAGS=-tags=mygo_nowebview go run ./scripts/with-mygo-patch tool mygo build -platform windows/amd64; \
	mkdir -p internal/desktopui/nativeembed; \
	cp dist/mygo/windows-amd64/ghostty-vt.dll internal/desktopui/nativeembed/ghostty-vt.dll; \
	GOFLAGS=-tags=mygo_nowebview,portable go run ./scripts/with-mygo-patch tool mygo build -platform windows/amd64 -skip-installer -o dist/mygo-portable; \
	cp dist/mygo-portable/windows-amd64/SSH-Guard.exe dist/mygo/windows-amd64/SSH-Guard-Windows-amd64-portable.exe

clean:
	rm -rf $(BUILD_DIR) dist .mygo internal/desktopui/nativeembed
