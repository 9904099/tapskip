# TapSkip 技术架构

[项目入口](../README.md) · [产品文档](product.md) · [PadRelay 协议](padrelay-protocol.md) · [开发指南](development.md)

v1.0 · 2026-12-19。描述当前主链路：**PadRelay 1.x 中继 + Android 客户端 + TapSkip Windows 客户端**。此前的自建 TapSkip Hub、Vue 工作台、Android 调试包和 M0 离线演练已删除，代码存档在 git tag `archive/pre-cleanup-2026-12-19`。

## 1. 系统总览

```mermaid
flowchart LR
  subgraph PadRelay["PadRelay 1.x 中继（Go，独立仓库）"]
    API["HTTP API"]
    DEV["设备通道 ws/device"]
    CTL["控制通道 ws/control"]
    CON["Web 控制台"]
  end
  subgraph PC["TapSkip Windows 客户端（本仓库）"]
    UI["WebView2 界面 cmd/desktop/ui"]
    GO["Go 进程 cmd/desktop"]
    PR["internal/padrelay"]
    NI["internal/native SendInput"]
  end
  AND["PadRelay Android App（独立仓库）"]
  BR["浏览器"]

  UI -- "Wails 绑定" --> GO --> PR
  PR -- "登录 / 设备列表" --> API
  UI -- "iframe 控制台" --> CON --> CTL
  PR -- "被控：注册、视频、接收输入" --> DEV
  PR --> NI
  AND -- "被控" --> DEV
  AND -- "控制" --> CTL
  BR --> CON
```

## 2. 仓库与组件

| 仓库 / 目录 | 职责 | 状态 |
| --- | --- | --- |
| `github.com/9904099/padrelay` `server/` | 中继：账号、设备注册、视频转发、IDR 缓存、Web 控制台 | 1.3.28，2.0 不要求修改 |
| `github.com/9904099/padrelay` `android/` | Android 被控端与控制端 | 1.3.28，按需升级 |
| 本仓库 [cmd/desktop](../cmd/desktop/main_windows.go) | Wails 应用入口；把 `Desktop` 绑定到窗口；管理 PadRelay 会话和被控连接 | Windows 专用 |
| 本仓库 [cmd/desktop/ui](../cmd/desktop/ui/index.html) | 原生 HTML/JS 界面：登录、设备列表、内嵌控制台、被控设置、屏幕采集与编码 | 没有构建步骤，直接嵌入 |
| 本仓库 [internal/padrelay](../internal/padrelay/client.go) | PadRelay 客户端：REST 登录 / 设备列表 / 控制台 URL；[host.go](../internal/padrelay/host.go) 负责设备通道 | 跨平台，可在 Linux 测试 |
| 本仓库 [internal/native](../internal/native/native.go) | 系统输入：Windows `SendInput`（键鼠、滚轮、Unicode）；Linux 用 xdotool 后端做测试 | 跨平台接口 |

## 3. 关键流程

### 3.1 控制其他设备

1. 界面调用 `PadRelayLogin(server, user, pass)`。Go 调 `/api/login`，把会话保存在进程内，窗口只拿到用户名和设备摘要。
2. `PadRelayDevices()` 调 `/api/devices`；界面每 5 秒刷新一次。
3. 打开设备时调 `PadRelayConsole(id, snapshot)`，得到 `/console?s=…&device=…`，在窗口内的 iframe 中打开。设备没有 `h264` 能力时追加 `mode=snap`。
4. 画面与操作都由 PadRelay 控制台完成（`/ws/control`，JMuxer 播放 H.264）。2.1 再换成 TapSkip 原生控制界面。

### 3.2 允许控制本机（被控）

```mermaid
sequenceDiagram
  participant UI as WebView2 界面
  participant Go as Go Desktop / Host
  participant R as PadRelay 设备通道
  participant C as 控制端
  UI->>UI: getDisplayMedia 选择屏幕
  UI->>Go: PadRelayHostStart(w, h, h264)
  Go->>R: register caps=[h264,h264-au,touch,snapshot]
  R-->>Go: registered
  C->>R: attach
  R->>Go: start / keyframe
  Go-->>UI: 事件 padrelay:host {watching, key}
  UI->>UI: VideoEncoder(H.264 annexb) 编码
  UI->>Go: PadRelayHostVideo(base64)
  Go->>R: 二进制帧（完整访问单元）
  R->>C: 转发
  C->>R: touch / key / text / scroll2
  R->>Go: 转发
  Go->>Go: native.Apply → SendInput
  C->>R: detach（最后一个观看者）
  R->>Go: stop → 停止编码，释放输入
```

- **编码**：WebCodecs `VideoEncoder`，codec `avc1.42E028`（Constrained Baseline，Level 4.0），`avc.format = "annexb"`（关键帧自带 SPS/PPS），长边不超过 1920（`quality.max` 可以调低，最低 360，变化时发 `meta`），码率与帧率跟随 `quality` 档位（low 1.2 Mbps / 20 fps，mid 3 Mbps / 24 fps，high 6 Mbps / 30 fps）。关键帧间隔 2 秒；收到 `start` / `keyframe` 时用当前画面立即补一个 IDR，因为静止画面不会产生新帧。
- **取帧**：
  - **整个屏幕**：通过 `getDisplayMedia` 选择显示器，优先用 `MediaStreamTrackProcessor` 读采集帧（窗口在后台时不受定时器节流影响）；尺寸与编码尺寸一致时直接编码，不经过画布。
  - **单个应用**：不调用 WebView2 `getDisplayMedia`（规避 WebView2 系统弹窗与 `displaySurface` 元数据缺陷），由界面通过 `HostWindows` 直接列出运行中的应用窗口（含最小化窗口），调用 `PrepareHostWindow` 恢复窗口后，通过 Wails 进程内二进制通道 `/__tapskip/window-frame` 调用 Win32 `PrintWindow(PW_RENDERFULLCONTENT)` + `DWMWA_EXTENDED_FRAME_BOUNDS` 无阴影裁剪（不可用时回退桌面 `BitBlt`）输出不透明 `BGRA` 帧，直接封装为 WebCodecs `VideoFrame(BGRA)` 送入 `VideoEncoder`；窗口缩放时实时发送 `meta` 重配编码器，窗口关闭返回 `410` 自动停止被控。
- **发送**：每个访问单元转成 base64，串行调用 `PadRelayHostVideo`，保证顺序；积压超过 6 帧时丢帧，直到下一个关键帧。
- **回退**：`VideoEncoder` 不存在或不支持该配置时，注册时不带 `h264`，回退到 JPEG 快照（约 450 ms 一张）。
- **按需采集**：收到 `start` 才开始编码，收到 `stop` 就停止；`getDisplayMedia` 流保持打开，以便下一次立即开始。
- **缩略图**：H.264 模式下仍响应 `cmd snapshot`，用当前画面生成一张 JPEG。
- **后台运行**：启动时通过 `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` 关闭 WebView2 的后台节流，窗口最小化或被遮挡时仍能持续采集。
- **实测**（`make measure`，8 核虚拟机、Chrome headless shell、1080p 动态画面）：high 30.2 fps，mid 24.1 fps，low 20.2 fps。

### 3.3 每场确认与提示画面

`start` 到达后，如果开启了确认，界面弹窗并启动提示画面：H.264 模式下每 2 秒把「等待对方电脑确认…」编码成一个 IDR，JPEG 模式下发送同样内容的快照。这样不需要修改协议，控制端也能看到当前状态。本机点「允许」后调用 `PadRelayHostAllow(true)`，Go 开始放行输入，界面立即编码一个真实画面的 IDR；拒绝或超时则调用 `PadRelayHostAllow(false)`，提示文字改成「本机已拒绝本次控制请求」。

### 3.4 输入执行

`host.go` 把 PadRelay 消息转换为 `native.Apply` 事件：`touch` → 指针（0–1 归一化坐标映射到虚拟桌面）；`text` → Unicode 文本（每 256 个字符一段，换行转成 Enter）；`scroll2` → 滚轮（限幅 ±2000）；`key` → 按键（`back`→Esc，`home`→Win，`recents`→Alt+Tab，`power` 忽略）。停止、断线、退出时调用 `native.Release()`。

## 4. 安全边界

| 项 | 规则 |
| --- | --- |
| 凭据 | 密码只在登录时经过 Go 进程；被控注册使用会话参数 `/ws/device?s=`，内存里不保留密码；窗口和 localStorage 只保存服务器地址与用户名 |
| 会话令牌 | PadRelay 会话是签名令牌，有效期 10 年，`/api/logout` 只清除 Cookie，令牌本身不会作废。控制台 URL 也带着它，不要外泄；令牌吊销需要服务端支持（见待办） |
| 被控默认关闭 | 必须本机点击「允许被控」，并在系统选择器中选屏幕 |
| 每场确认 | 默认开启。每次有控制端连入（`start`）都弹窗，30 秒未处理即拒绝；批准前 Go 侧丢弃全部远程输入，界面只编码提示画面，缩略图也是提示画面；`stop`、断线重连都会撤销授权。用户可以在本机取消勾选，改为无人值守 |
| 指针与输入范围 | **整个屏幕**：只映射到被共享的那块显示器（按原始分辨率匹配）；**单个应用**：1:1 映射到该应用 `DWMWA_EXTENDED_FRAME_BOUNDS` 窗口矩形（实时跟随窗口移动与缩放，远端点击可唤醒已最小化目标窗口），仅当该应用或其从属弹窗处于前台时注入按键，并拦截 `Win` / `Alt+Tab` / `Alt+Esc` / `Ctrl+Esc`。EXE 内嵌 Per-Monitor-V2 DPI 清单，坐标统一为物理像素 |
| 断线 | 设备通道断开后保留屏幕共享并退避重连（1→30 秒）；注册被拒或会话失效时停止 |
| 危险按键 | `power` 永不执行；其他按键使用白名单 |
| 释放 | 停止、断线、退出、窗口关闭都会释放按住的键和按钮 |
| 传输 | 生产环境中继必须用 HTTPS / WSS；HTTP 只用于本机测试 |

## 5. 技术选型

| 选择 | 原因 |
| --- | --- |
| Go + Wails 2 + WebView2 | 单 EXE（约 10 MB），系统自带 WebView2；Go 侧可以交叉编译，和 PadRelay 服务端语言一致 |
| 界面用原生 HTML/JS，不用框架 | 界面小，没有构建步骤，嵌入简单；2.1 做原生控制界面时再评估要不要引入框架 |
| WebCodecs 编码，不用原生 MediaFoundation | WebView2 原生支持，不需要 cgo，可以在 Linux 上用 Chromium 测试；性能不够时再评估原生编码器 |
| 复用 PadRelay 控制台 | 2.0 先交付端到端可用，原生控制界面放到 2.1 |

**后续候选**（2.1 及以后按实测再定）：Windows 采集用 Windows.Graphics.Capture 或 DXGI，硬件编码评估 NVENC / AMF / Quick Sync；macOS 用 ScreenCaptureKit + VideoToolbox；Linux 用 Desktop Portal + PipeWire；直连用 Pion WebRTC。

## 6. 测试分层

| 层 | 内容 | 命令 |
| --- | --- | --- |
| Go 单元测试 | 协议解析、输入映射、Windows 键码表、host 消息处理 | `make test` |
| X11 实测 | 在 Xvfb 中用 xev 窗口验证真实键鼠事件与释放 | `make test-x11` |
| 界面测试 | Chromium 加载 `cmd/desktop/ui`，用假 Wails 绑定走登录 / 设备 / 控制台 / 被控流程 | `make test-ui` |
| PadRelay 联测 | 构建并启动未修改的 PadRelay 服务端：Go 客户端真实走登录、会话注册、快照、H.264 转发、attach、touch；界面编码的 H.264 在 PadRelay 网页控制台里真实播放（检查尺寸、持续播放、画面颜色），离开后停止发送 | `make compat` |
| Windows 交叉编译 | `GOOS=windows` vet 与构建 | `make vet desktop` |
| 真机验收 | Windows、Android 真机，见[验收计划](acceptance.md) | 人工 |
