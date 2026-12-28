# PadRelay

把闲置的 Android 手机变成可以远程操作的副屏 / 远程终端。

当前 Android 源码版本为 **2.0.0-beta.4（versionCode 51）**。支持双向剪贴板、落点目标文件拖放投递、快速重连、H.264 跨分片起播和快照响应，包含 EasyTier 检测及安装入口。

- **服务端**：单个 Go 二进制，零第三方依赖，一条 `docker compose up -d` 起中继。
- **客户端**：Android App（被控端 + 控制端同一个包），手工工具链构建，不需要 Gradle。
- **控制端**：浏览器打开中继站点即可，支持多设备列表、实时画面与触控。

## 两条使用路径

```
路径 A（公网）  浏览器 ── https ──> 中继(Docker) ── ws ──> 手机 App
路径 B（局域网） 浏览器 ── http ──> 手机上的独立 Web 服务(:8090)
```

路径 A 开箱即用；路径 B 延迟最低，但需要手机侧额外部署（见 `device-web/`，本仓库暂未收录）。

## 快速开始

### 1. 起中继

```bash
cp .env.example .env      # 公开部署请填邀请码
docker compose up -d
curl http://127.0.0.1:8095/health
```

数据（账号库、会话密钥）落在 `./data`，不要删；删了等于所有账号与会话作废。

### 2. 构建并安装 App

```bash
cd android
bash fetch-webrtc.sh       # 首次：下载 WebRTC SDK（~12 MB，落到 ../.webrtc-sdk）
bash build-apk.sh          # -> PadRelay.apk
adb install -r PadRelay.apk
```

需要 Bash、Python 3、JDK 17、Android SDK Platform 34 和 Build Tools 34.0.0。用 `ANDROID_HOME` 指定 SDK 目录。也可以通过 `ANDROID_BUILD_HOME` 使用已有的离线工具目录。

**签名**：首次构建会在 `android/.keystore/` 自动生成密钥（含 `keystore.pass`，已被 gitignore）。
这个签名与任何既有发行版都不同，**不能用来覆盖安装别人的包**；要发布请自己保管好密钥，
后续升级必须用同一个，否则 `install -r` 会失败。

### 3. 连起来

1. 手机 App → 设置 → 被控端：填中继地址（如 `ws://relay.local:8095/ws/device`）、账号、密码，开启被控。
2. 浏览器打开 `http://<中继>:8095/`，用同一账号登录，设备出现在列表里。
3. 点进去即可看画面、点触控。

被控端需要 root（`screenrecord` 直采）或一次性的投屏授权（无 root 时走 MediaProjection）。
使用 EasyTier 的设备可以在设置中检查组件或打开客户端，组网配置由用户自行导入。对于已部署 EasyTier 内核的 root 设备，可在 `/data/adb/easytier/health-target` 中填写一个可达的组网 IPv4 地址，启用连接健康检查。

## 配置

优先级：环境变量 > `config.json` > 内置默认值。

| 环境变量 | 作用 | 默认 |
|---|---|---|
| `PADRELAY_ADDR` | 监听地址 | `:8095` |
| `PADRELAY_CONFIG` | 配置文件路径 | `/data/config.json` |
| `PADRELAY_WEB_DIR` | 静态资源目录 | `/app/web` |
| `PADRELAY_ACCOUNTS` | 账号库路径 | `/data/accounts.json` |
| `PADRELAY_SECRET` | 会话签名密钥 | 首次启动生成到 `/data/secret` |
| `PADRELAY_INVITE_CODE` | 注册邀请码 | 空（不校验） |

完整字段（`allow_signup`、`rtc`、`rtc_off` 等）见 `server/main.go` 的 `Config` 结构。

## 升级

- **服务端**：`docker compose up -d --build`，账号与密钥在 `./data` 不受影响。
- **App**：把新 APK 放到 `web/download/padrelay-<ver>.apk`，改 `version.json` 的 `url`
  （**必须用版本化文件名**，否则 CDN/浏览器缓存会拿到旧包），App 内「检查升级」即可。

## 它是怎么工作的

- 采集：root 下 `screenrecord`，无 root 走 MediaProjection；平板变体可换 `@scrcpy`。
- 编码：H.264（MediaCodec），分片后经 WebSocket 转发。
- 播放：浏览器用 JMuxer 解 fMP4 喂 MSE，并按约 0.15 s 的目标延迟自适应追帧。
- 输入：手机侧常驻 root helper 走 InputManager 注入；无 root 用无障碍服务。
- 中继解析 H.264 帧边界、缓存关键帧并为慢速观看端维持有限长度的队列。设备与账号按 `owner + id` 隔离。
- 使用按字节分片且以三字节起始码发送 SPS 的旧式 root 采集适配器时，可用 `/console?legacyRootCapture=1` 启用兼容播放及首帧预览。

## 已知限制

- 被控端注册通道是明文 `ws://`（老设备证书兼容考虑），公网使用建议自行加 TLS 反代。
- 未实现音频与多显示器独立流切换。
- 独立设备 Web 服务与 SSH 救援通道尚未并入本仓库。

## License

MIT。详见 `LICENSE`。播放器附带的 JMuxer 许可见 `server/web/jmuxer.LICENSE`。
