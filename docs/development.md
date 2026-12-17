# TapSkip 开发说明

[项目首页](../README.md) · [交付计划](delivery.md) · [待办](../todo.md) · [双机验收](../client-plan.md)

## 2.0 联调版本

从 [2.0 开发记录](2.0.md)进入。`make check-live` 构建独立工作台和中继，使用临时工作目录及浏览器环境。以下保留的 `make check` 只用于 M0。

## M0 本地演练版

本轮用一台机器演练双方的 UI。设备均为固定样例，所有操作只改变内存中的九宫格、练习文字和场次状态。关闭或刷新离线页面会清空本次数据。应用未接入 PadRelay 账号、中继、系统屏幕采集或系统输入。

| 入口 | 用途 | 使用条件 |
| --- | --- | --- |
| `out/TapSkip-Lab.html` | 单文件离线预览，包含 Vue 应用与 Go WebAssembly 模型 | 下载后用支持 WebAssembly 的现代浏览器直接打开 |
| `out/TapSkip-Windows-x64.exe` | Windows 便携样机，Wails 绑定原生 Go 模型 | Windows 10/11 x64、WebView2 Runtime。开发构建未签名，实机启动待验 |

### 构建与检查

从 `tapskip/` 目录运行。已验证的构建环境为 Linux x86-64、Go 1.24、Node.js 24、npm、GNU Make、Chromium。Go 竞态检查需要可用的 C 编译器。依赖安装需要访问公开软件源，样机运行时使用本地资源。

```sh
make deps
make check
```

- `make offline` 单独生成离线网页。`make windows` 从当前环境交叉构建 Windows x64。`make all` 同时生成两份产物。
- `make test` 检查 Go 模型。`make check` 还包括类型检查、两个目标的构建、桌面入口静态检查、模块校验、浏览器回归和 SHA-256。
- 浏览器测试默认使用 `/usr/bin/chromium`，可通过 `CHROMIUM_PATH` 指定已有浏览器的可执行路径。`build/` 保存临时产物和桌面、手机尺寸截图。`out/` 是本机生成目录。
- 若默认 Go 模块源访问超时，可在本次命令前设置 `GOPROXY='https://goproxy.cn|https://goproxy.io'`。保留 Go 校验和机制与项目锁文件。

## 源码入口

| 路径 | 职责 |
| --- | --- |
| [会话模型](../internal/lab/lab.go) · [模型测试](../internal/lab/lab_test.go) | 管理状态转换、版本号、设备能力、超时与清理。角色字段仅用于本地模拟 |
| [Windows 入口](../main_windows.go) · [浏览器入口](../cmd/preview/main_js.go) | 将一个 Go 模型分别提供给 Wails 和 WebAssembly |
| [界面](../frontend/src/App.vue) · [消息定义](../frontend/src/lab.ts) | 呈现设备列表、收藏、最近协助、控制与被控流程、练习板 |
| [构建规则](../Makefile) · [离线打包](../scripts/offline.mjs) · [浏览器测试](../frontend/tests/smoke.mjs) | 生成产物并在离线浏览器中点击验证 |

## 最短回归路径

1. 从手机设备卡发起协助。未确认时看不到练习板，同意查看后数字键不可操作。
2. 申请操作并在模拟被控端允许。点选数字和提交文字，撤销后检查输入框消失、数字键恢复只读。
3. 结束并换向。新场次先等待同意，旧内容已清空。模拟断线，核对结束原因。
4. 从「允许控制本机」选择模拟请求方，取消或退出。另测仅查看平板和离线手机，检查最近记录与清空。

M0 使用同一窗口中的角色控件和本地渲染回调。双机阶段再分别核实独立端点确认、网络状态、真实视频呈现与资源释放。
