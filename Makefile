# TapSkip 2.0 — PadRelay 1.x 兼容的 Windows PC 客户端
# 常用：make deps → make check。环境配置见 scripts/setup-dev.sh 与 docs/development.md。

PADRELAY_SERVER ?= $(abspath padrelay/server)
export PADRELAY_SERVER

# 版本：取最近的 v* 标签（例如 v2.0.0-beta.1），没有标签时为 2.0.0-dev
VERSION     ?= $(shell git describe --tags --match 'v[0-9]*' --dirty 2>/dev/null | sed 's/^v//' || true)
VERSION     := $(if $(VERSION),$(VERSION),2.0.0-dev)
WIN_VERSION := $(shell echo '$(VERSION)' | sed -E 's/^([0-9]+(\.[0-9]+){0,3}).*/\1/')
GOBIN       ?= $(shell go env GOPATH)/bin

GO_PKGS  := ./internal/... ./cmd/desktop
DESKTOP  := out/TapSkip-Desktop-x64.exe
WIN_TAGS := desktop,production

.PHONY: all deps desktop test test-x11 test-ui compat measure vet check clean

all: desktop

deps:
	npm --prefix tests ci --no-fund --no-audit
	go mod download

# Windows x64 单文件客户端（需目标机安装 WebView2 Runtime）。
# go-winres 生成 Per-Monitor-V2 DPI 清单、图标和版本信息（.syso，不入库）。
desktop:
	mkdir -p out
	cd cmd/desktop && $(GOBIN)/go-winres make --in winres/winres.json --out rsrc --arch amd64 \
	  --product-version '$(WIN_VERSION)' --file-version '$(WIN_VERSION)'
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly -trimpath -buildvcs=false \
	  -tags $(WIN_TAGS) -ldflags='-s -w -H windowsgui -X main.version=$(VERSION)' -o $(DESKTOP) ./cmd/desktop
	sha256sum $(DESKTOP)
	@echo "TapSkip Desktop $(VERSION)"

# Go 单元测试（竞态检测 + 内置 PadRelay 服务端单测）
test:
	go test -race -count=1 -cover $(GO_PKGS)
	cd padrelay/server && GOTOOLCHAIN=local go test -count=1 ./...

# 原生输入在真实 X11 窗口中的回归（Xvfb + xev + xdotool）
test-x11:
	xvfb-run -a -s "-screen 0 640x360x24" go test -count=1 -run X11 -v ./internal/native

# 桌面界面（假 Wails 绑定 + Chromium）
test-ui:
	node tests/desktop-ui.mjs

# 对内置 PadRelay 服务端与控制台做隔离联测：
# Go 客户端链路 + 界面编码的 H.264 在网页控制台真实播放 + 缩放/鼠标盘/虚拟键盘端到端测试
compat:
	node tests/compat-padrelay.mjs
	node tests/console-playback.mjs
	node tests/console-interactions.mjs

# 被控端编码吞吐量（1080p 动态画面，输出 fps 与码率；不计入 check）
measure:
	node tests/measure-host.mjs 5 high
	node tests/measure-host.mjs 5 mid

vet:
	go vet $(GO_PKGS)
	GOOS=windows go vet -tags $(WIN_TAGS) $(GO_PKGS)
	go mod verify

check: vet test test-x11 test-ui compat desktop

clean:
	rm -rf build out cmd/desktop/rsrc_*.syso
