# TapSkip 技术方案与兼容性

[项目入口](../README.md) · [产品路线图](../roadmap.md) · [原型验收](../client-plan.md) · [首轮决策表](../todo.md#首轮决策表) · [原始架构](2026-12-14-original-plan.md#四我建议的新技术架构)

设计稿 · 2026-12-15。本文保留原提案与候选架构。[2.0 开发版](2.0.md)已采用 Go Hub 同源 WebSocket 中继、浏览器工作台、Wails 启动器和 Android 前台投屏。WebRTC 与路径优选仍为后续设计。[M0](development.md)独立保留。

## 组件分工

用户在控制端选择目标。被控设备本地决定共享范围和操作权限。画面从被控端传向控制端，获准的交互沿相反方向传递。两端交换角色后，沿用同一套控制台和会话状态，新会话独立确认。

| 组件 | 职责 | 需验证的边界 |
| --- | --- | --- |
| Desktop | 两个入口、托盘、本机提示和结束共享。平台模块负责采集与编码 | 关闭共享源、锁屏或进入受保护桌面时停止协助。单窗口先限查看 |
| Android | 在 App 中打开共用控制页，作为被控端时使用系统投屏与可见的前台服务 | 分别核实投屏、操作能力和分发要求。单应用共享或坐标范围不确定时限查看 |
| Web | 用同一套设备卡、播放器、手势、软键盘和状态提示服务浏览器和嵌入页面 | 本机确认、撤销和停止由被控端原生界面处理。只向控制端展示当前允许的操作 |
| Server | 账号下的设备目录、连接协商、会话状态和自建中继 | 分开验证设备归属、连接建立、画面呈现和操作许可。旧账号与现网服务保持原样 |
| Shared | 共享角色、设备能力、传输选项和诊断字段的定义 | 能力声明、本次同意、当前可用性分别判断。缺少信息时关闭对应功能并说明原因 |

### 桌面选型

[原方案首选](2026-12-14-original-plan.md#五pc-客户端用什么技术开发)是 **Go + Wails + Vue 3 / TypeScript**，Windows 使用 WebView2，macOS 评估 WKWebView。平台采集和编码可以用原生模块。Win32/C++ + WebView2 作为 Windows 单平台对照项，选型仍待实测。

在同一台电脑上用相同的控制页、分辨率、画面素材和网络，比较包体、额外运行时下载量、空闲 CPU、实际首帧、输入法、缩放与按键释放。若差异出现在播放器，先单独比较原生视频渲染与 WebView 播放，避免把采集或编码耗时算进桌面框架开销。

### 平台采集与视频

| 平台 | 候选实现 | 重点测试 |
| --- | --- | --- |
| Windows | [Windows.Graphics.Capture 系统选择器](https://learn.microsoft.com/en-us/windows/apps/develop/media-authoring-processing/screen-capture) 或 DXGI，评估 NVENC、AMF、Quick Sync 和软件回退 | 本机选择与取消、窗口尺寸变化、DPI、显示器坐标、关闭共享源 |
| Android | 先核对现有 App，独立原型可用 Kotlin、[MediaProjection](https://developer.android.google.cn/media/grow/media-projection?hl=en) 与 MediaCodec | 每场取得投屏同意，处理旋转、系统停止和再次发起。实际操作能力另验 |
| macOS | ScreenCaptureKit 与 VideoToolbox | 屏幕录制、辅助功能的独立许可与撤回 |
| Linux | Desktop Portal、PipeWire，评估 VA-API / NVENC | 按桌面环境与显示协议分别验证采集和输入 |

## 连接路径

**使用时的优先级**沿用[原提案](2026-12-14-original-plan.md#连接优先级)。局域网、私网描述设备如何互达，WebRTC 描述传输方式，两者可同时出现。结果需分别记录网络和实际传输方式。

| 顺位 | 预期路径 | 验证场景 |
| --- | --- | --- |
| P1 | 同局域网直连 | 两端在同一测试网，测量画面首次呈现与交互响应 |
| P2 | EasyTier 等私网直连 | 设备处于不同局域网，已有私网可达，验证实际路径和时延 |
| P3 | WebRTC P2P | 跨网直连可用时，记录协商结果、画质、丢包和首帧 |
| P4 | 自建公网中继 | 仅中继可用时能建立会话，显示实际路径，测恢复时间和中继流量 |

**验证顺序**与路径优先级分开安排。双机原型可用独立 Go 测试服务提供 HTTPS 控制页与 WSS 邀请、协商。评估 Pion 等成熟 WebRTC 实现，用视频轨传画面，用可靠有序的 DataChannel 传交互。先验 H.264，按双方能力另测 VP8。测试网络需两端互达、证书受信任。

2.0 需额外验收中继兼容。分别评估既有 WebSocket 视频转发与标准 TURN，记录客户端协议和播放链的差异。2.1 再比较多条可用路径、动态码率、过期帧丢弃与静止降帧。路径切换完成以看到本场新画面为准，结束会话即撤销本场许可。

## 参考实现与兼容边界

2026-12-15 核对 PadRelay 1.3.30（49）的 Android 清单。TapSkip 只在隔离环境验证清单格式与本地关联。接入、签名复用和覆盖升级分别决策。

| 既有证据 | 对 TapSkip 的影响 | 验证办法 |
| --- | --- | --- |
| [Android 同包双角色]和 WebView 控制页 | 共用 Web 控制台有现成先例 | 同一组画面与输入分别测 Chrome、Android WebView、WebView2 的呈现、焦点和中文输入 |
| [Go 中继]已有 `devices`、`attach`、`attached`、`detach` | `attached` 只表示连接关系 | 核对同账号设备列表、不同账号设备隔离、离线状态。另验本机同意、实际出画和操作许可 |
| [Android 能力声明]包含 `h264`、`touch`、`snapshot`，部分设备另有 `rtc2`、`dc`、`need_auth` | `touch` 标记与系统输入可用性分开判断 | `need_auth` 提示本机确认。旧设备缺少逐场确认能力时单列兼容说明 |
| [控制台]与 [Android 手势及文本处理] | 沿用 `touch`、`key`、`text` 的交互含义，区分替换整框和光标处插入 | 测坐标换算、旋转、拖动取消、中文组合输入及按键释放 |
| [Go 配置]默认关闭 P2P，注释记录投屏对象在回退时失效 | 每次 Android 投屏授权只创建一次虚拟显示器。由同一采集端持有，旋转时调整尺寸 | 先在 PC 验证连接切换，再测 Android 停止、重新同意和首帧。原型断线后结束本场 |
| [首帧复盘]记录收到分片却 16 秒无画面，[耗电待办]记录无观众时仍持有唤醒锁 | 旧 H.264 分片走 WebSocket 与 JMuxer/MSE。WebRTC 视频轨另验 | 对照[视频队列]和[重连测试]验完整关键帧、缓冲、真实呈现及空闲资源 |
| [PadLink 统一方案]拆分采集和输入 | 采集与输入可独立降级 | 在共享获准且输入不可用时验证仅查看。PadLink 继续作为独立设备 Web 服务维护 |

### 其他参考与许可

- [TailRemote v2.0.0](https://github.com/LewisOrton/tailremote/blob/v2.0.0/docs/i18n/README.zh-CN.md) 对应浏览器控制桌面的方向。参考[触控](https://github.com/LewisOrton/tailremote/blob/v2.0.0/tests/touch.test.mjs)、[键鼠](https://github.com/LewisOrton/tailremote/blob/v2.0.0/tests/input.test.mjs)和 [TailRTC 弱网测试](https://github.com/LewisOrton/tailremote/blob/v2.0.0/tailrtc/README.md)。其[发布测试](https://github.com/LewisOrton/tailremote/blob/v2.0.0/tests/e2e/release_smoke.py#L994-L1001)检查连接、解码至少 15 帧与视频宽度，TapSkip 另测实际画面呈现。
- [RustDesk](https://github.com/rustdesk/rustdesk) 参考双角色与自建中继，[Sunshine](https://github.com/LizardByte/Sunshine) 和 [Moonlight](https://github.com/moonlight-stream) 参考编码与低延迟播放，[scrcpy](https://github.com/Genymobile/scrcpy) 参考 Android 投屏与交互。
- [PadRelay 许可]为 MIT，[TailRemote 许可](https://github.com/LewisOrton/tailremote/blob/v2.0.0/LICENSE)为 AGPL-3.0。当前仅对照设计和测试方法，引入代码前另行核实许可及分发要求。
