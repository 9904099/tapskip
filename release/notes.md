## TapSkip {{VERSION}} 测试版

> [!WARNING]
> 测试版本，只用于内部真机测试。请使用测试账号和独立的测试中继，不要连接现网服务。

| 组件 | 版本 |
| --- | --- |
| TapSkip Windows 客户端 | {{VERSION}}（commit `{{TAPSKIP_COMMIT}}`） |
| PadRelay 中继 / Android App | {{PADRELAY_VERSION}}（versionCode {{PADRELAY_CODE}}，commit `{{PADRELAY_COMMIT}}`） |

### 下载哪个文件

| 端 | 文件 | 说明 |
| --- | --- | --- |
| Windows 10/11 x64 | `TapSkip-Desktop-*-windows-x64.exe` | 单文件，直接运行；需要 WebView2 Runtime（Windows 11 自带）。未签名，SmartScreen 提示时选「仍要运行」 |
| Android（arm64） | `PadRelay-Android-*-arm64-test.apk` | **测试签名**：如果已装 `v2.0.0-beta.1` 的测试版可以直接覆盖安装；如果装的是旧版官方签名 PadRelay，请先卸载再装 |
| 中继服务器（含新版网页控制台） | `PadRelay-Server-*-<系统>-<架构>` | **请一并更新服务端包（其中的 `web/` 目录包含新版网页控制台、多指手势、鼠标操作盘与虚拟键盘）**；解压运行见包内 README.txt |
| 浏览器 | 无需下载 | 打开更新后的中继地址，登录后进入设备控制台 |

### 本版更新亮点

- **全端界面焕新与统一视觉（浅色 / 深色自适应）**：
  - **Windows 客户端**：双栏卡片布局、设备类型识别（手机 / 平板 / 电脑）、搜索与在线筛选、密码显隐切换、圆环倒计时确认弹窗、Toast 状态提示。
  - **网页首页与控制台**：登录态快捷「我的设备」面板、电脑/平板横屏自适应设备墙、分组工具栏与移动端安全区底栏。
  - **Android 客户端**：统一 `Ui` 视觉组件体系（支持系统深色模式、水波纹反馈、分组设置卡片、≥44dp 触控区）。
- **PC 被控支持「整个屏幕」与「单个窗口」两种共享范围**：
  - 选择**单个窗口**时，远程鼠标坐标实时跟随该窗口位置，键盘输入仅在该窗口处于前台时生效，并自动拦截 `Win`、`Alt+Tab` 等切换程序的按键。
- **多指手势、放大缩小、鼠标操作盘与屏幕虚拟键盘**：
  - **多指操作**：单指点击/拖拽（45ms 多指防误触消歧）；双指轻点 = 右键（PC）/ 返回（Android）；双指平行滑动 = 连续 2D 滚轮；双指捏合 = 缩放本地画面（可一键切换为发往远端捏合缩放）；三指拖动 = 平移放大画面，三指轻点 = 中键（PC）/ 多任务（Android）。
  - **放大缩小**：支持 `100%`–`400%` 画面无级/步进缩放与拖移复位，同时提供「远端放大 / 缩小」（PC `Ctrl+滚轮` / Android 双指缩放）。
  - **悬浮鼠标操作盘**：可自由拖动与折叠，支持**触控板模式**（驱动高精度远程虚拟光标）与**直触模式**切换，内置独立滚轮滑动条、左键、**拖拽锁**（单手拖窗口/选文字）、双击、中键、右键。
  - **屏幕虚拟键盘**：支持 `Ctrl / Alt / Shift / Win` 单次武装与双击锁定、动态上档的完整 QWERTY 主键盘（退格/方向键长按连发）、`F1–F12` 与导航编辑键、常用组合键一键发送、顶部中文/长文本上屏栏，以及桌面端**物理键盘直通**开关。

### 测试步骤与反馈

1. 解压并启动本版中继（确保加载本版 `web/` 控制台），注册测试账号。
2. Windows 客户端与 Android App 登录同一中继账号。
3. 按 [验收计划](https://github.com/9904099/tapskip/blob/main/docs/acceptance.md) 测试，结果按 [测试报告模板](https://github.com/9904099/tapskip/blob/main/docs/test-reports/TEMPLATE.md) 通过 Pull Request 提交（见 [CONTRIBUTING](https://github.com/9904099/tapskip/blob/main/CONTRIBUTING.md)）。
