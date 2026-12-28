# TapSkip 待办

[项目入口](README.md) · [产品文档](docs/product.md) · [验收计划](docs/acceptance.md) · [开发指南](docs/development.md)

规则：从「进行中」的第一项开始；完成后勾选，并写上验证方式（命令或证据）。需要真机或用户决定的项标 **〔需用户〕**。

## 进行中 · 2.0 核心（P0）

（当前 P0 项已完成，见下方「已完成」记录）

## 待开始 · 2.0 收尾（P1）

- [ ] **T8 Android 端确认**：PadRelay 1.3.28 Android App 控制 `pc-*` 设备（触控板模式、键盘、导航键映射）〔需用户真机〕
- [ ] **T11 2.0 验收** 〔需用户〕：[验收计划](docs/acceptance.md) A1～A13 全部记录；24 小时连续运行
- [ ] **T12 基线版本确认** 〔需用户〕：旧文档写的是 PadRelay 1.3.30（49），公开仓库是 1.3.28（47），确认现网版本以及两者的差异
- [ ] **T13 发布准备** 〔需用户〕：代码签名、名称与商标核查、分发渠道
- [ ] **T14 会话令牌吊销**：PadRelay 会话是 10 年有效的签名令牌，注销后仍然有效。在 padrelay 仓库评估服务端吊销或缩短有效期（需兼容旧客户端）

## 规划 · 2.1 及以后（P2）

- [ ] TapSkip 原生控制界面（替换内嵌旧控制台）：直接连 `/ws/control`、WebCodecs 解码、触控板 / 直触模式、快捷键栏
- [ ] WebRTC 直连（PadRelay 已有 `rtc2` / `dc`）、EasyTier 私网优选、路径与延迟显示
- [ ] 动态码率、1080p60、静止降帧
- [ ] 双向剪贴板、文件拖放、Opus 系统音频、多屏切换
- [ ] macOS / Linux 桌面端（2.2）、iPhone / iPad 浏览器体验与 PWA
- [ ] 4K60、HEVC / AV1、虚拟显示器与平板扩展屏（3.0）

## 已完成

- [x] **2026-12-25 T7 Windows 实机环境冒烟（Windows Server 2025 Standard Build 26100 / WebView2 143.0.3650.66）**：
  - 在本地 KVM Windows Server 2025 测试环境（8 vCPU / 16 GiB RAM）针对 PadRelay HTTPS 服务端完成全链路实测：客户端启动与元数据（`v2.0.0-beta.3`）、登录设备清单与退出登录会话失效（A1）、内嵌控制台 `<iframe>` Cookie 交换与 JMuxer/MSE H.264 实时解码播放（`320×240` `readyState=4`）、原生「单个应用」直选（`PrintWindow` BGRA → WebCodecs H.264，首帧 `46 ms`，本机标记禁用自连 T6、`Win` 键防切出隔离）、原生「整个屏幕」WebView2 `getDisplayMedia` + `EnumDisplayMonitors` 主屏匹配（`\\.\DISPLAY1`，首帧 `123 ms`）、`SendInput` 左/右键、拖拽、纵/横双向滚轮、`F5` 功能键与中英文 Unicode 文本输入、**100%（96 DPI）与 150%（144 DPI，`devicePixelRatio=1.5`）两种系统缩放下九宫格 `1..9` 全部 9/9 精准命中**（A3）、每场本机确认弹窗拦截/拒绝零泄漏与重连重询（A6）、停止被控 `< 50 ms` 下线通知与按住键/鼠标零残留释放（A7），结果同步记录至 [验收计划](docs/acceptance.md)。
- [x] **2026-12-19 PC 被控原生「单个应用」直选与 Win32 窗口帧捕获（v2.0.0-beta.3）**：
  - 修复 Windows WebView2 下 `getDisplayMedia` 导致只能控制整个屏幕、无法稳定选择单个应用的问题：切换「单个应用」时在客户端内直接枚举并选择运行中的应用窗口（`EnumWindows` 任务栏规则过滤桌面壳层，支持枚举并自动恢复最小化应用），点击「允许被控」即启动被控，不再弹出浏览器屏幕选择器。
  - 新增 `internal/native/capture*.go` 与进程内二进制帧端点 `/__tapskip/window-frame`：`PrintWindow(PW_RENDERFULLCONTENT)` + `DWMWA_EXTENDED_FRAME_BOUNDS` 阴影裁剪 + GDI `HALFTONE` 偶数尺寸缩放 + `BGRA` 不透明 Alpha 修正（必要时自动回退桌面 `BitBlt`），零拷贝构造 WebCodecs `VideoFrame(BGRA)` 实时编码 H.264（无 WebCodecs 时回退 JPEG），动态跟随窗口缩放（`PadRelayHostMeta`）、最小化提示与点击唤醒、窗口关闭自动停播。
  - 验证：`make check`（含 `capture_test`、`target_test`、`desktop-ui.mjs`、`compat`）与 `scripts/release.sh` 三端打包全部通过。
- [x] **2026-12-19 全端界面焕新 + PC 单窗口被控 + 多指手势 / 放大缩小 / 鼠标操作盘 / 虚拟键盘**：
  - 建立三端统一界面规范 [docs/design.md](docs/design.md)，完成 Windows 客户端、PadRelay 网页（首页与控制台）、Android 客户端（`Ui.java` + DayNight 主题）视觉与交互升级；并将 `padrelay/{server,android}` 纳入本仓库统一构建测试。
  - PC 被控新增**单个窗口**模式（`internal/native/target*.go`、`match_window.go`）：DWM 窗口坐标实时跟踪、前台进程校验与激活、拦截 `Win` / `Alt+Tab` / `Alt+Esc` / `Ctrl+Esc` 等切出窗口按键。
  - 控制台与双端宿主新增：1/2/3 指手势、100%–400% 本地画面缩放平移 + 远端捏合缩放（PC `Ctrl+滚轮` / Android 双指）、可拖动悬浮**鼠标操作盘**（触控板虚拟光标、左右中键、双击、拖拽锁、独立滚轮条）、完整**屏幕虚拟键盘**（粘滞/锁定修饰键、动态上档 QWERTY、长按连发、`F1–F12`、中文上屏栏、物理键盘直通）；修复 Windows 右键与中键 `MOUSEEVENTF_*` 映射顺序。
  - 验证：`make check`（含 `target_test`、`host_test`、`desktop-ui.mjs`、`compat-padrelay.mjs`、`console-playback.mjs`、`console-interactions.mjs`）全部通过；`scripts/release.sh` 三端打包通过。
- [x] **2026-12-19 T10 CI 与发布**：PR / main 上跑 `make check`；推送 `v*` 标签后自动打包 Windows EXE、PadRelay Android 测试版 APK、PadRelay 中继（4 个平台），发布 GitHub Release；结果写入 `ci-status` 分支。测试与开发通过 PR 交互（CONTRIBUTING、PR 模板、测试报告模板）。本地验证：`scripts/release.sh` 产出全部 7 个文件，APK 测试签名校验通过，中继压缩包解开即可运行

- [x] **2026-12-19 T5 每场本机确认**：每次有控制端连入（`start`）都弹窗确认，30 秒不处理自动拒绝；确认前 Go 侧丢弃全部远程输入，界面只发送「等待确认 / 已拒绝」提示画面（缩略图同样处理）；每次 `stop` 或重连都撤销授权；可以在本机取消勾选，改为无人值守。需要确认时窗口会自动弹到前台。验证：`host_test`（批准前输入计数被丢弃、撤销会释放、新场次重新询问）、`make test-ui`、`tests/console-playback.mjs`（批准前 PadRelay 控制台只显示提示画面，批准后显示真实屏幕）
- [x] **2026-12-19 T3 被控端自动重连**：设备通道断开后保留屏幕共享，按 1/2/4/8/16/30 秒退避，用原请求重新注册；注册被拒或会话失效时停止重连并提示。验证：`make test-ui`
- [x] **2026-12-19 T4 多显示器坐标**：Go 侧枚举显示器（`EnumDisplayMonitors`），按共享画面的原始分辨率匹配被共享的屏幕，远程指针只映射到这块屏幕；匹配不唯一时选主屏并在界面提示；要求共享「整个屏幕」。EXE 内嵌 Per-Monitor-V2 DPI 清单，坐标统一为物理像素。验证：`area_test`（负坐标副屏、主屏、拔掉显示器后回退）、Windows 交叉编译。**多屏真机待测**
- [x] **2026-12-19 T6 本机标记**：设备列表里本机显示为「本机」并禁止打开，避免画面无限嵌套。验证：`make test-ui`
- [x] **2026-12-19 T9 EXE 元数据**：go-winres 生成图标、版本信息、DPI 清单；版本号取自 git 标签，界面标题栏显示

- [x] **2026-12-19 T1 PC 被控端 H.264 实时画面**：`host.go` 按编码能力声明 `h264` / `h264-au`，发送二进制访问单元，把 `start` / `stop` / `keyframe` / `quality` / `cmd snapshot` / 断开转成信号；桌面端用 Wails 事件 `padrelay:host` 按顺序推给界面；界面用 WebCodecs 编码（直接编码采集帧、按时间线控速、串行发送、积压时丢到下一个关键帧），无人观看时不编码，不支持时回退 JPEG；关闭 WebView2 后台节流。验证：`make test`（host 单测）、`make compat`（未修改的 PadRelay 1.3.28 把被控端 H.264 转发到控制通道，含 SPS/PPS/IDR）、`make test-ui`（H.264 与回退全流程）、`tests/console-playback.mjs`（界面编码的 H.264 在 PadRelay 网页控制台真实播放，1280×720）、`make measure`（1080p：high 30.2 / mid 24.1 / low 20.2 fps）
- [x] **2026-12-19 T2 被控注册改用会话**：`/ws/device?s=<session>`，`Client` 不再保存密码；单测断言注册消息里没有密码，`make compat` 用未修改的服务端验证通过

- [x] **2026-12-14** 定名 TapSkip，建立独立项目
- [x] **2026-12-15** 路线调整：2.0 以 PadRelay 1.x 为基础，新增 Windows PC 客户端
- [x] PC 控制端：登录 PadRelay（`/api/login`、`/api/devices`）、设备列表、窗口内打开旧控制台、退出登录（`make test-ui`、`make compat`）
- [x] PC 被控端首版：「允许被控」、getDisplayMedia、约 450 ms JPEG 快照、接收 `touch / text / scroll2 / key` 并执行系统输入，停止 / 断线时释放（`make compat`）
- [x] Windows 原生输入：鼠标、竖直 / 横向滚轮、键盘（扩展键、长按重复）、Unicode 文本、释放；键码映射单测；X11 实测（`make test`、`make test-x11`）
- [x] **2026-12-19** 开发环境：Go 1.24.13、Node 24、Chromium（Playwright 1.58.2）、Xvfb / xev / xdotool、JDK 17、Android SDK 34；`scripts/setup-dev.sh` 可以重复执行
- [x] **2026-12-19** 项目整理：删除 M0、自建 Hub、Vue 工作台、Android 调试包和旧设备清单导入（存档在 tag `archive/pre-cleanup-2026-12-19`）；目录调整为 `cmd/desktop`、`internal/{padrelay,native}`、`tests/`；文档合并为 product / architecture / padrelay-protocol / development / acceptance；`make check` 全部通过
- [x] **2026-12-19** 拉取 PadRelay 源码（`github.com/9904099/padrelay` 1.3.28）到 `../padrelay`，联测默认使用它
