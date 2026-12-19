## TapSkip {{VERSION}} 测试版

> [!WARNING]
> 测试版本，只用于内部真机测试。请使用测试账号和独立的测试中继，不要连接现网服务。

| 组件 | 版本 |
| --- | --- |
| TapSkip Windows 客户端 | {{VERSION}}（commit `{{TAPSKIP_COMMIT}}`） |
| PadRelay 中继 / Android App | {{PADRELAY_VERSION}}（versionCode {{PADRELAY_CODE}}，padrelay commit `{{PADRELAY_COMMIT}}`） |

### 下载哪个文件

| 端 | 文件 | 说明 |
| --- | --- | --- |
| Windows 10/11 x64 | `TapSkip-Desktop-*-windows-x64.exe` | 单文件，直接运行；需要 WebView2 Runtime（Windows 11 自带）。未签名，SmartScreen 提示时选「仍要运行」 |
| Android（arm64） | `PadRelay-Android-*-arm64-test.apk` | **测试签名**，和官方 PadRelay 签名不同：已装官方版的设备要先卸载，否则无法安装。之后的测试版可以直接覆盖安装 |
| 中继服务器 | `PadRelay-Server-*-<系统>-<架构>` | 解压后运行，见包内 README.txt；浏览器打开 `http://<主机>:8095/` 注册测试账号 |
| 浏览器 | 无需下载 | 打开中继地址，登录后进入设备控制台 |

### 测试步骤

1. 启动中继，注册一个测试账号。
2. Windows 客户端和 Android App 都用这个账号登录同一个中继。
3. 按 [验收计划](https://github.com/9904099/tapskip/blob/main/docs/acceptance.md) 执行用例；本版重点是 A1、A2、A3、A6、A7、A8。
4. 结果按 [测试报告模板](https://github.com/9904099/tapskip/blob/main/docs/test-reports/TEMPLATE.md) 填写，通过 Pull Request 提交，流程见 [CONTRIBUTING](https://github.com/9904099/tapskip/blob/main/CONTRIBUTING.md)。

### 本版变化

- Windows 被控端：H.264 实时画面（WebCodecs），不支持时回退快照
- 每次有设备连入都要本机确认（可以改为无人值守），确认前只显示提示画面、不执行输入
- 中继断开自动重连；只操作被共享的那块显示器；设备列表标出本机
- 被控注册改用登录会话，客户端不再保存密码
