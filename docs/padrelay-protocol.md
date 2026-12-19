# PadRelay 1.x 协议参考

[项目入口](../README.md) · [技术架构](architecture.md) · [产品文档](product.md)

整理自 `github.com/9904099/padrelay` 1.3.28（commit `eb53da4`）的 `server/main.go`、`server/web/console.html` 和 Android `AgentService.java`。TapSkip 2.0 的 PC 客户端以此为准，不修改服务端即可工作。PadRelay 升级时先改这里，再改代码。

> [!NOTE]
> TapSkip 旧文档提到的基线是 1.3.30（49），但公开仓库最新是 1.3.28（47）。两者的差异（如果有）需要向维护者确认。

## 1. HTTP 接口

| 路径 | 方法 | 用途 |
| --- | --- | --- |
| `/health` | GET | 健康检查 |
| `/api/register` | POST `{username,password,invite?}` | 注册账号（公开部署需邀请码） |
| `/api/login` | POST `{username,password}` | 登录，返回 `{ok,session,username,admin}`，同时设置会话 Cookie。会话有效期 10 年 |
| `/api/me` | GET | 当前用户 |
| `/api/devices` | GET | 当前账号设备列表 |
| `/api/snapshot?device=` | GET | 设备最近的 JPEG 快照；过旧时服务端向设备发 `cmd snapshot` |
| `/api/logout` | POST | 注销 |
| `/api/config`、`/api/rtc` | GET | 控制台配置、WebRTC ICE 配置 |
| `/console?s=<session>&device=<id>[&mode=snap]` | GET | Web 控制台；`s` 换成 Cookie 后再返回页面 |
| `/ws/device` | WS | 被控设备通道（见第 2 节） |
| `/ws/control` | WS | 控制端通道（见第 3 节），要求已登录 |

服务端配置以环境变量为准，优先于 `config.json`：`PADRELAY_ADDR`、`PADRELAY_ACCOUNTS`、`PADRELAY_SECRET`、`PADRELAY_WEB_DIR`、`PADRELAY_INVITE_CODE`、`PADRELAY_DEVICE_TOKEN`、`PADRELAY_CONTROL_TOKEN`、`PADRELAY_LEGACY_OWNER`、`PADRELAY_CONFIG`。

## 2. 设备通道 `/ws/device`

设备身份按「账号 + 设备 ID」区分。同一账号用相同 ID 重新注册时，旧连接会被关闭。

### 2.1 注册

设备连接后发送的第一条消息：

```json
{"t":"register","username":"alice","password":"…","id":"pc-HOST","name":"HOST",
 "width":1920,"height":1080,"rooted":false,
 "caps":["h264","h264-au","touch","snapshot"],"lan_ip":"192.168.1.8"}
```

身份验证按以下顺序，任一种通过即可：
1. URL 查询参数 `?s=<session>`（登录返回的会话）。**推荐，客户端不用保存密码。**
2. `username` + `password`。
3. `token`，格式为 `user:pass`，或运维用的 `PADRELAY_DEVICE_TOKEN`。

成功返回 `{"t":"registered","id":…,"owner":…}`，失败返回 `{"t":"error","msg":…}` 并断开连接。

### 2.2 能力标记 `caps`

| 标记 | 含义 |
| --- | --- |
| `h264` | 用二进制帧发送 H.264 Annex B 码流；控制台用 MSE（JMuxer）播放。没有这个标记时，TapSkip 客户端会以 `mode=snap` 打开控制台 |
| `h264-au` | 每个二进制帧都是**完整访问单元**（非 root 设备）。没有这个标记时，服务端自己把码流切分成访问单元 |
| `touch` | 接受 `touch` / `key` / `text` / `scroll2` |
| `snapshot` | 响应 `cmd snapshot`，发 JPEG |
| `rtc2`、`dc` | 支持 WebRTC 直连和 DataChannel 控制 |
| `root` | 使用 root 采集与注入 |
| `need_auth` | 尚未取得投屏授权；服务端收到第一帧视频后移除这个标记 |

### 2.3 设备 → 服务端

| 消息 | 说明 |
| --- | --- |
| 二进制帧 | H.264 Annex B。IDR 帧前必须带 SPS/PPS；服务端缓存最近一个 IDR，供新连入的观看者立即起播。单个访问单元上限 4 MiB |
| `heartbeat` | 保活（Android 与 TapSkip 都是 10 秒一次） |
| `meta {width,height}` | 画面尺寸变化；服务端重置视频缓存和观看者 |
| `video-source {complete}` | 切换视频源；`complete` 表示之后发送完整访问单元 |
| `snapshot {jpg}` | JPEG 快照，Base64 编码，不带 `data:` 前缀 |
| `event`、`rtc`、`clip` | 原样转发给正在观看的控制端 |
| `stat`、`log` | 只写入服务端日志 |

### 2.4 服务端 → 设备

| 消息 | 设备应做的事 |
| --- | --- |
| `start` | 有人开始观看（或设备重连时仍有人在看）。开始采集与编码 |
| `stop` | 最后一个观看者离开。停止采集与编码，释放按住的输入 |
| `keyframe` | 尽快输出一个 IDR（新观看者连入后 1.2 秒内还没收到关键帧时也会发） |
| `quality {level,max}` | 画质档位：`low` 1.2 Mbps / 20 fps，`mid`（默认）3 Mbps / 24 fps，`high` 6 Mbps / 30 fps；`max` 为长边像素上限，默认 1280 |
| `touch {a,x,y}` | `a` 取值为 `down` / `move` / `up` / `cancel`；`x`、`y` 是 0–1 的归一化坐标 |
| `scroll2 {x,y,dy}` | 滚动；`dy` 以像素计（控制台乘以 1280） |
| `key {k}` | `back` / `home` / `recents` / `power` / `enter` / 方向键等 |
| `text {text}` | 输入文本（Unicode） |
| `cmd {c}` | `snapshot`：回一张 JPEG；`wake` / `power`：唤醒 |
| `pinch`、`clip`、`file`、`rtc`、`relay` | 捏合、剪贴板、文件、WebRTC 信令、中继与 P2P 切换 |

## 3. 控制端通道 `/ws/control`

| 控制端 → 服务端 | 说明 |
| --- | --- |
| `devices` | 获取设备列表 |
| `attach {device,level,max}` | 开始观看。服务端回 `attached {device,videoFrames:true}`；有缓存的 IDR 时立即下发，否则向设备发 `start` |
| `detach {device}` | 停止观看；最后一个观看者离开时，服务端向设备发 `stop` |
| `ping {ts}` | 服务端回 `pong {ts}` |
| `touch`、`key`、`cmd`、`rtc`、`relay`、`quality`、`pinch`、`clip`、`text`、`file`、`scroll2` | 原样转发给设备 |
| `snapshot` | 请求快照 |

| 服务端 → 控制端 | 说明 |
| --- | --- |
| `devices {list,account}` | 设备列表（设备上下线时主动推送） |
| 二进制帧 | H.264 访问单元。每个观看者有独立队列（积压超过 250 ms、4 MiB 或 64 帧时清空，并等待下一个 IDR） |
| `video-reset` | 解码器需要重置（尺寸、SPS/PPS 变化或队列被清空） |
| `snapshot {device,jpg}`、`event`、`rtc`、`clip`、`error`、`pong` | 见名知义 |

## 4. TapSkip 的使用方式

| TapSkip 角色 | 使用的接口 | 代码 |
| --- | --- | --- |
| 控制端 | `/api/login` → `/api/devices` → 窗口内 iframe 打开 `/console?s=…&device=…` | [client.go](../internal/padrelay/client.go) |
| 被控端 | `/ws/device` 注册为 `pc-<主机名>`，处理 `start` / `stop` / `keyframe` / `touch` / `text` / `scroll2` / `key` / `cmd` | [host.go](../internal/padrelay/host.go) |
| 兼容测试 | 把 PadRelay 服务端源码复制到临时目录，构建并启动，再跑上面两条链路 | [compat-padrelay.mjs](../tests/compat-padrelay.mjs) |
