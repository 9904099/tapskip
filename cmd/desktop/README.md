# TapSkip 2.0 Windows PC 客户端和实验 Hub

## 构建

在 TapSkip 项目根目录执行。依赖 Go 1.24、已锁定的 Wails 2 模块，以及已构建的 `frontend/dist2/index.html` 和 `frontend/dist2/assets/`。

```bash
go test -race ./cmd/desk2 ./internal/hostapp
bash scripts/desktop2.sh
```

[脚本](../../scripts/desktop2.sh)为两个命令分别临时创建 `webdist/`，通过 `tapskipweb` 构建标签嵌入工作台并在结束时清理。已有同名目录会阻止构建，以保留原内容。输出均为 x64 单文件。

| 产物 | 用途 |
| --- | --- |
| `out/v2/TapSkip-Desktop-x64.exe` | Windows PC 客户端：登录 PadRelay 1.x 中继、设备列表、内嵌兼容控制台；需要 WebView2 Runtime |
| `out/v2/TapSkip-Hub-windows-x64.exe` | 实验 TapSkip Hub，非当前 PC 客户端主链路 |
| `out/v2/TapSkip-Hub-linux-x64` | 实验 TapSkip Hub，非当前 PC 客户端主链路 |

## PC 客户端（当前主入口）

`TapSkip-Desktop-x64.exe` 当前作为 PadRelay 1.x 的 PC 客户端，既可以作为控制端，也可以开启被控：

1. 输入中继服务器根地址、账号和密码。
2. Go 进程调用旧服务的 `/api/login` 和 `/api/devices`，会话保留在 Go 进程内，窗口只接收设备摘要。
3. 设备列表默认是控制端；选择在线设备后，在同一 Wails 窗口的 iframe 中打开旧服务的 `/console?s=...&device=...`，复用既有 PadRelay Web 控制台。
4. 退出登录时调用旧服务 `/api/logout` 并清空本地会话。
5. 设备页有「被控设置」区域，默认是控制端；点击“允许被控”后选择要共享的屏幕，PC 会以 `pc-<主机名>` 注册到旧 PadRelay `/ws/device`，并作为快照模式被控端上线。

被控端的当前实现：

- 浏览器 `getDisplayMedia` 选择屏幕，每约 450ms 生成一张 JPEG 快照（长边最多 1280），通过本地 Go 进程发给旧 PadRelay 的 `snapshot` 设备消息。
- 旧 PadRelay 控制台在 `mode=snap` 下轮询 `/api/snapshot` 显示快照；PC 客户端打开不带 H264 声明的设备时自动追加 `mode=snap`。
- 旧控制端发来的 `touch`、`text`、`scroll2`、`key` 消息由 Go 设备通道接收并转成 Windows 原生输入；`back/home/recents` 映射为 Esc/Win/Alt+Tab，`power` 忽略。停止被控或断开时清理仍按下的输入。
- 关闭页面、退出登录、关闭客户端会停止被控并释放输入；如果要持续被控，保持客户端窗口和屏幕共享开启。

当前边界：

- 这是低帧率 JPEG 快照被控模式，不是实时 H.264 视频；没有实现旧协议的音视频流、实时触控滑动质量优化。
- 当前控制端使用旧 PadRelay Web 控制台，不是 TapSkip 原生工作台；iframe 加载、会话 Cookie 和屏幕选择器需要 Windows WebView2 实测。
- 旧服务端没有 TapSkip 的逐场确认协议；当前只在开启“允许被控”时注册设备并沿用旧服务/控制台的账号授权。TapSkip 的逐场同意仍需后续协议设计。
- PC 被控端与 Android 控制端之间的兼容性尚未实测；当前已验证 PC 客户端打开 `mode=snap` 兼容控制台和旧 PadRelay 服务端的注册/快照/触摸链路。
- 旧的单窗口 TapSkip Hub 连接代码 `ConnectInApp` 仍在源码中作为实验能力保留，但当前客户端页面不调用它。

## 实验 TapSkip Hub

以下内容描述此前独立 Hub 的能力，不是当前 PC 客户端连接 PadRelay 的主链路。独立 Hub 默认只监听回环地址且注册关闭；桌面启动器的本机模式使用临时目录，退出即清理。它仅用于实验和测试，不替代 PadRelay 1.x 服务端。

## 独立运行 Hub

```bash
./out/v2/TapSkip-Hub-linux-x64 -listen 127.0.0.1:0 -data ./out/v2/test-data -signup
```

读取标准输出的 `TAPSKIP_URL=http://127.0.0.1:实际端口`。Windows 控制台参数相同。`-listen` 默认为 `127.0.0.1:0`，`-data` 默认为 `./tapskip-data`，注册默认关闭。独立服务保留数据，完成注册后可去掉 `-signup` 重启。按 Ctrl+C 或发送 SIGTERM 停止，服务先结束 HTTP 请求，再关闭中继和 WebSocket。

私网联测需要明确指定本机私网 IP、`-cert` 证书链和 `-key` 私钥 PEM 路径。证书须在有效期内且被测试设备信任。默认校验证书 IP SAN 与监听 IP 一致。若使用域名证书，可在回环或私网监听时加 `-hostname`，改用 DNS SAN 校验。

```bash
./out/v2/TapSkip-Hub-linux-x64 -listen 192.0.2.20:8443 \
 -hostname assist.example.test -cert cert.pem -key key.pem -data ./out/v2/test-data
```

请替换为测试设备能解析到该监听 IP 的主机名。`-hostname` 要求 HTTPS，仅接受单个具体 DNS 主机名，省略协议、端口和路径。启用后，Hub 只接受该主机名与实际端口对应的 Host，浏览器和桌面客户端使用打印出的 `TAPSKIP_URL`，例如 `https://assist.example.test:8443`。此参数不改变监听 IP，也不修改 DNS。仅适用于回环或封闭私网，禁用通配监听和公网地址，避免公网转发与反向代理。

Hub 只提供 `/`、`/index.html`、`/assets/` 下的静态文件，并将 `/api/` 交给中继。API 和 WebSocket 使用相同站点来源。工作台只允许同源外链 JS 和 CSS，禁止嵌入，屏幕共享权限限定在当前站点。
