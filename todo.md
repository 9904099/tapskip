# TapSkip 待办

[项目入口](README.md) · [产品文档](docs/product.md) · [验收计划](docs/acceptance.md) · [开发指南](docs/development.md)

规则：从「进行中」的第一项开始；完成后勾选，并写上验证方式（命令或证据）。需要真机或用户决定的项标 **〔需用户〕**。

## 进行中 · 2.0 核心（P0）

- [ ] **T1 PC 被控端 H.264 实时画面**（替换约 450 ms 一张的 JPEG 快照）
  - [ ] `internal/padrelay/host.go`：注册时按编码能力声明 `h264`、`h264-au`；发送二进制访问单元；处理 `start` / `stop` / `keyframe` / `quality` / `cmd snapshot`，并通过回调通知界面
  - [ ] `cmd/desktop`：`PadRelayHostStart(w, h, h264)`、`PadRelayHostVideo(base64)`，用 Wails 事件 `padrelay:host` 推送观看状态与关键帧请求
  - [ ] `cmd/desktop/ui`：WebCodecs `VideoEncoder`（`avc1.42E028`，annexb）；无人观看时不编码；按档位调整码率与帧率；编码器不可用时回退 JPEG
  - [ ] 测试：Go 单测；`make compat` 断言被控端 H.264 经未修改的 PadRelay 送达控制通道（SPS/PPS/IDR）；界面测试覆盖 H.264 与回退
- [ ] **T2 被控注册改用会话**：`/ws/device?s=<session>`，`Client` 不再在内存里保留密码；联测覆盖
- [ ] **T3 被控连接状态与自动重连**：设备通道断开时通知界面；退避重连（1 s → 30 s），恢复后重新注册；释放输入
- [ ] **T4 多显示器坐标**：触控坐标目前映射到整个虚拟桌面，而共享的可能只是其中一块屏幕。把归一化坐标映射到被选中显示器的范围（Go 侧枚举显示器，按采集尺寸和界面上报的信息匹配；无法确定时提示用户共享主屏）
- [ ] **T5 每场本机确认**：收到 `start` 时弹出确认（显示控制端信息、超时自动拒绝）；拒绝或未确认前不编码、不执行输入。先调研能否通过 `event` 通知 PadRelay 控制台，不行就在 padrelay 仓库加最小改动，并保证旧控制台兼容
- [ ] **T6 本机不出现在自己的可控列表**：被控中时，设备列表里本机标记为「本机」并禁用打开，避免画面无限嵌套
- [ ] **T7 Windows 真机冒烟** 〔需用户〕：启动、登录、内嵌控制台（iframe / Cookie / JMuxer）、允许被控、getDisplayMedia、SendInput、DPI。按 [验收计划](docs/acceptance.md) A1、A3 记录

## 待开始 · 2.0 收尾（P1）

- [ ] **T8 Android 端确认**：PadRelay 1.3.28 Android App 控制 `pc-*` 设备（触控板模式、键盘、导航键映射）〔需用户真机〕
- [ ] **T9 EXE 元数据**：图标、版本号、产品名（Wails Windows 资源），关于页显示版本
- [ ] **T10 CI**：GitHub Actions 跑 `make check`（检出 padrelay 仓库用于联测）
- [ ] **T11 2.0 验收** 〔需用户〕：[验收计划](docs/acceptance.md) A1～A13 全部记录；24 小时连续运行
- [ ] **T12 基线版本确认** 〔需用户〕：旧文档写的是 PadRelay 1.3.30（49），公开仓库是 1.3.28（47），确认现网版本以及两者的差异
- [ ] **T13 发布准备** 〔需用户〕：代码签名、名称与商标核查、分发渠道

## 规划 · 2.1 及以后（P2）

- [ ] TapSkip 原生控制界面（替换内嵌旧控制台）：直接连 `/ws/control`、WebCodecs 解码、触控板 / 直触模式、快捷键栏
- [ ] WebRTC 直连（PadRelay 已有 `rtc2` / `dc`）、EasyTier 私网优选、路径与延迟显示
- [ ] 动态码率、1080p60、静止降帧
- [ ] 双向剪贴板、文件拖放、Opus 系统音频、多屏切换
- [ ] macOS / Linux 桌面端（2.2）、iPhone / iPad 浏览器体验与 PWA
- [ ] 4K60、HEVC / AV1、虚拟显示器与平板扩展屏（3.0）

## 已完成

- [x] **2026-12-14** 定名 TapSkip，建立独立项目
- [x] **2026-12-15** 路线调整：2.0 以 PadRelay 1.x 为基础，新增 Windows PC 客户端
- [x] PC 控制端：登录 PadRelay（`/api/login`、`/api/devices`）、设备列表、窗口内打开旧控制台、退出登录（`make test-ui`、`make compat`）
- [x] PC 被控端首版：「允许被控」、getDisplayMedia、约 450 ms JPEG 快照、接收 `touch / text / scroll2 / key` 并执行系统输入，停止 / 断线时释放（`make compat`）
- [x] Windows 原生输入：鼠标、竖直 / 横向滚轮、键盘（扩展键、长按重复）、Unicode 文本、释放；键码映射单测；X11 实测（`make test`、`make test-x11`）
- [x] **2026-12-19** 开发环境：Go 1.24.13、Node 24、Chromium（Playwright 1.58.2）、Xvfb / xev / xdotool、JDK 17、Android SDK 34；`scripts/setup-dev.sh` 可以重复执行
- [x] **2026-12-19** 项目整理：删除 M0、自建 Hub、Vue 工作台、Android 调试包和旧设备清单导入（存档在 tag `archive/pre-cleanup-2026-12-19`）；目录调整为 `cmd/desktop`、`internal/{padrelay,native}`、`tests/`；文档合并为 product / architecture / padrelay-protocol / development / acceptance；`make check` 全部通过
- [x] **2026-12-19** 拉取 PadRelay 源码（`github.com/9904099/padrelay` 1.3.28）到 `../padrelay`，联测默认使用它
