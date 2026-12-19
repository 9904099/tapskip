# TapSkip 2.0 — PadRelay 1.x 兼容的 Windows PC 客户端
# 常用：make deps → make check。环境配置见 scripts/setup-dev.sh 与 docs/development.md。

PADRELAY_SERVER ?= $(abspath ../padrelay/server)
export PADRELAY_SERVER

GO_PKGS  := ./internal/... ./cmd/desktop
DESKTOP  := out/TapSkip-Desktop-x64.exe
WIN_TAGS := desktop,production

.PHONY: all deps desktop test test-x11 test-ui compat measure vet check clean

all: desktop

deps:
	npm --prefix tests ci --no-fund --no-audit
	go mod download

# Windows x64 单文件客户端（需目标机安装 WebView2 Runtime）
desktop:
	mkdir -p out
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly -trimpath -buildvcs=false \
	  -tags $(WIN_TAGS) -ldflags='-s -w -H windowsgui' -o $(DESKTOP) ./cmd/desktop
	sha256sum $(DESKTOP)

# Go 单元测试（竞态检测）
test:
	go test -race -count=1 -cover $(GO_PKGS)

# 原生输入在真实 X11 窗口中的回归（Xvfb + xev + xdotool）
test-x11:
	xvfb-run -a -s "-screen 0 640x360x24" go test -count=1 -run X11 -v ./internal/native

# 桌面界面（假 Wails 绑定 + Chromium）
test-ui:
	node tests/desktop-ui.mjs

# 对未修改的 PadRelay 1.x 服务端做隔离联测（默认读取 ../padrelay/server）：
# Go 客户端链路 + 界面编码的 H.264 在 PadRelay 网页控制台真实播放
compat:
	node tests/compat-padrelay.mjs
	node tests/console-playback.mjs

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
	rm -rf build out
