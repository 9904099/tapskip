# TapSkip 开发指南

[项目入口](../README.md) · [技术架构](architecture.md) · [PadRelay 协议](padrelay-protocol.md) · [待办](../todo.md)

## 1. 接手须知

1. 先读 [README](../README.md) → [产品文档](product.md) → [技术架构](architecture.md) → [待办](../todo.md)。
2. **每轮工作从 [todo.md](../todo.md) 里第一个未完成项开始**；完成后勾选，并写上验证方式（命令或证据）。
3. 产品范围以 [product.md](product.md) 为准，协议以 [padrelay-protocol.md](padrelay-protocol.md) 为准；改了行为就同步更新文档。
4. 本仓库已统一融合 TapSkip Windows 客户端与 `padrelay/`（中继服务端 + Web 控制台 + Android 客户端），改动服务端或协议时需保持对旧客户端兼容。
5. 被删除的旧代码（自建 Hub、Vue 工作台、Android 调试包、M0）都在 tag `archive/pre-cleanup-2026-12-19`，需要时用 `git show archive/pre-cleanup-2026-12-19:<path>` 取回。

## 2. 目录结构

```
tapskip/
├── README.md                  项目入口
├── todo.md                    任务与进度（唯一的进度来源）
├── Makefile                   构建与测试入口
├── go.mod / go.sum            Go 模块 tapskip.local/client
├── cmd/desktop/               Windows 客户端（Wails）
│   ├── main_windows.go        应用入口与窗口绑定（Desktop）
│   ├── identity.go            设备标识、WebView2 启动参数（跨平台，可测试）
│   └── ui/                    嵌入的界面：index.html / launcher.css / launcher.js
├── internal/
│   ├── padrelay/              PadRelay 1.x 客户端：client.go（REST）、host.go（设备通道）
│   └── native/                系统输入：Windows SendInput、Linux xdotool（测试用）
├── padrelay/                  融合后的 PadRelay 中继服务端、Web 控制台、Android 客户端与 Docker 部署文件
├── tests/                     Node 端到端测试（playwright-core）
│   ├── desktop-ui.mjs         界面测试（假 Wails 绑定）
│   ├── measure-host.mjs       被控端编码吞吐量测量
│   └── compat-padrelay.mjs    对未修改的 PadRelay 服务端联测
├── scripts/setup-dev.sh       一键配置开发环境
├── scripts/release.sh         打包三端发布产物（本地 / CI 共用）
├── release/                   发布说明模板、Android 测试签名
├── .github/                   CI、Release 工作流、PR 模板
└── docs/
    ├── product.md             产品文档
    ├── architecture.md        技术架构
    ├── padrelay-protocol.md   PadRelay 协议参考
    ├── acceptance.md          2.0 真机验收计划
    ├── development.md         本文
    └── archive/               历史资料（立项原始方案）
```

`make compat` 与 `scripts/release.sh` 默认直接使用仓库内的 `./padrelay`（可通过 `PADRELAY_SERVER` / `PADRELAY_DIR` 覆盖）。

## 3. 开发环境

已验证环境：Ubuntu 24.04 x86-64。用 root 执行一次即可：

```bash
sudo bash scripts/setup-dev.sh        # SKIP_ANDROID=1 可跳过 Android SDK
. /etc/profile.d/tapskip-dev.sh       # 或新开一个终端
```

| 组件 | 版本 / 位置 | 用途 |
| --- | --- | --- |
| Go | 1.24.x，`/usr/local/go` | 构建、测试；`-race` 需要 gcc |
| go-winres | v0.3.3，`~/go/bin` | 生成 Windows 图标、版本信息、DPI 清单 |
| Node.js / npm | 24 / 11 | 端到端测试 |
| Chromium | Playwright 1.58.2 自带的 Chrome headless shell，`/usr/bin/chromium` 为软链接 | 界面测试（支持 H.264 WebCodecs）。可以用 `CHROMIUM_PATH` 换成别的浏览器 |
| Xvfb、xev、xdotool | apt | X11 输入实测 |
| JDK 17、Android SDK 34、Build Tools 34.0.0 | `~/Android/Sdk` | 构建 PadRelay Android App（`padrelay/android/`） |

> [!NOTE]
> 测试默认用 headless shell 而不是完整版 Chrome for Testing：在这台 8 核虚拟机上，1080p H.264 编码时完整版只有约 18 fps，headless shell 约 30 fps，更接近真实桌面性能。

## 4. 常用命令

| 命令 | 作用 |
| --- | --- |
| `make deps` | 安装 npm 测试依赖并下载 Go 模块 |
| `make check` | 完整回归：vet、Go 单测、X11 实测、界面测试、PadRelay 联测、Windows 构建 |
| `make test` | Go 单测（`-race`） |
| `make test-x11` | Xvfb 中的真实 X11 输入测试 |
| `make test-ui` | 界面测试 |
| `make compat` | PadRelay 联测（Go 客户端 + 控制台真实播放）；`PADRELAY_SERVER=/path/to/padrelay/server` 可以覆盖默认路径 |
| `make measure` | 被控端编码吞吐量（1080p 动态画面，输出 fps 与码率） |
| `make desktop` | 生成 `out/TapSkip-Desktop-x64.exe` |
| `make clean` | 删除 `build/`、`out/` |

本地手动联调（不需要 Windows）：

```bash
cd padrelay/server && go build -o /tmp/padrelay . && \
  PADRELAY_ADDR=127.0.0.1:8095 PADRELAY_ACCOUNTS=/tmp/pr-accounts.json \
  PADRELAY_WEB_DIR=$PWD/web PADRELAY_SECRET=dev /tmp/padrelay
# 浏览器打开 http://127.0.0.1:8095/ 注册账号
```

## 5. 代码约定

- Go：`gofmt`、`go vet` 必须干净；对外可见的错误信息用中文，日志用英文。
- 与 Windows 相关的代码放在 `_windows.go` 文件里；可以测试的逻辑放在跨平台文件，便于在 Linux CI 上跑。
- 界面不引入构建步骤；需要测试的逻辑写成可以在浏览器里单独加载的函数。
- 改动 PadRelay 协议用法时，先更新 [padrelay-protocol.md](padrelay-protocol.md)，并在 `tests/compat-padrelay.mjs` 增加对应断言。
- 提交信息：`feat: / fix: / docs: / chore: / test:` 前缀，正文说明验证方式。

## 6. 发布与真机测试

流程见 [CONTRIBUTING](../CONTRIBUTING.md)。要点：

- 推送 `v*` 标签后，[release.yml](../.github/workflows/release.yml) 会跑 `make check`，然后执行 [scripts/release.sh](../scripts/release.sh) 打包三端，并发布 GitHub Release。本地也可以运行同一个脚本：`VERSION=2.0.0-beta.1 bash scripts/release.sh`，产物在 `out/release/`。
- Windows EXE 未签名，目标机需要 WebView2 Runtime（Windows 11 自带）。
- PadRelay Android APK 使用 [release/android-test-signing](../release/android-test-signing) 中的**测试密钥**签名：测试版之间可以覆盖安装，但和官方 PadRelay 签名不同，已装官方版的设备要先卸载。正式发布必须换成官方密钥，并且不能把正式密钥放进仓库。
- 每次 CI / Release 的结果写入 `ci-status` 分支（`git fetch origin ci-status && git show FETCH_HEAD:ci.md`）。
- 测试结论以 `docs/test-reports/` 下的文件为准；PR 里的分支可以用 `git fetch origin 'refs/pull/*/head:refs/remotes/pr/*'` 拉取。
- 在用户确认之前，不对现网 PadRelay 服务、账号或签名做任何改动。
