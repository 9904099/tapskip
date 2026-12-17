# TapSkip Android 2.0 本地调试版

Android 10 及以上，包名 `app.tapskip.demo`，版本 `2.0.0-debug.1 (20001)`。从[项目入口](../README.md)进入。应用依赖系统 WebView 和已有的 TapSkip HTTPS 站点，APK 内没有前端或中继服务。

本机首页可确认后打开已安装的 [Windows App](https://learn.microsoft.com/en-us/windows-app/get-started-connect-devices-desktops-apps) 或 PadRelay。两项入口只打开相应应用，连接目标、登录、权限与结束由该应用管理。当前 WebView 只用于 TapSkip 站点。导入旧设备清单时可使用粘贴入口。

## 连接与演示

1. 手工输入可信站点的根地址，例如 `https://demo.example.org:8443`。需要 Android 系统信任的证书，主机名必须匹配。应用不接受路径、查询串、用户信息、HTTP 或证书例外。选定后顶栏持续显示该来源。
2. 在网页中配对，先核对会话成员。查看和白板不需要投屏授权。仅在手机端主动点击分享后进入原生确认，再授权通知并打开 Android 系统选择器。每场重新选择，优先限制为单个应用。分享整个屏幕会包含通知，也可能看到嵌套的 TapSkip 画面。
3. 分享期间顶栏变红并显示停止按钮。系统前台通知带停止动作，点通知本身也会停止。最长 10 分钟。离开前台、失焦、息屏、退出、页面更换、系统停止、心跳超时或关闭通知都会结束演示。重新分享需再次同意。系统选择期间取消不会发帧。

### 站点和网页接口

- 只信任自己控制的 HTTPS 站点及其脚本。WebView 限制主导航与可拦截资源为选定源，禁用第三方 Cookie、明文、混合内容、文件与内容 URI、网页设备权限、调试和新窗口。服务端也要保留严格 CSP，将脚本、网络连接及 WSS 限在当前站点。WebView 的资源拦截不覆盖所有重定向与 WebSocket，站点同源脚本本身仍属于信任范围。
- 顶层文档加载完成后，通过精确 `targetOrigin` 传递一次性 `WebMessagePort`，没有通用 Java 对象桥。`window` 收到 `tapskipnative` 事件后可检查 `window.TapSkipNative`。网页先绑定 `window.tapSkipFrame(base64, codec)` 和 `window.tapSkipEnded(reason)`，再在点击事件中同步调用 `window.TapSkipNative.startShare(preferAVC)`。原生端检查最近用户手势和窗口可见性，单独弹出带站点名称的确认框。
- 离开房间、WebSocket 关闭、对端断线或会话结束均需调用 `window.TapSkipNative.stopShare()`。原生端只感知本地页面的离线事件和约 5 秒的心跳超时，远端断线由网页信令层识别。网页停止或替换帧回调后，桥丢弃已排队的帧。
- 仅在前台通知生效后消费一次系统授权，单次创建虚拟显示。另有独立的无障碍输入服务，必须由用户在系统设置中手动开启；只有持有会话令牌的远程事件在 TapSkip 前台可见时执行，释放消息在失焦或离线时也可清理按键/手势。没有音频、录制、自启或后台重连。应用退出不会主动注销站点，请使用页面的登出功能结束账号会话。

### 媒体协商

- `supportsAVC: true` 表示桥支持请求 AVC。对端支持时传 `true`，通过 Android `MediaCodec` 尝试 H.264 Baseline Level 4.0，长边 ≤1920、短边 ≤1080，按原比例缩小到偶数尺寸。编码目标 30 fps，约 0.9–4.5 Mbps。`codec=2` 为带 SPS、PPS 和 IDR 的 Annex B 关键帧，`codec=3` 为差分帧。
- 无参、传 `false`、缺少兼容编码器、码流不兼容或约 4 秒没有可发 AVC 帧时使用 JPEG，`codec=1`，长边 ≤960 像素，最多约 5 fps。回退通过调整同一个虚拟显示的尺寸和 Surface 完成。若系统已经撤销显示则结束本次演示。
- 各种帧均使用无前缀 Base64。AVC 单帧限 2 MiB，最多 2 帧等待网页回调确认，丢帧后请求 IDR 并跳过失去参考的差分帧。回调确认只表示本机页面已接收。Base64 会增加约三分之一传输字节，桥接、网页解码与网络均会限制吞吐，实际分辨率和帧率待测。

## 离线构建

在 TapSkip 项目根运行 `bash android/build.sh`。本机已有公开 Android 34 平台与构建工具。其他环境可用 `ANDROID_JAR` 指定平台 jar、`ANDROID_BUILD_TOOLS` 指定含 aapt2、D8、zipalign、apksigner 的目录。还需 JDK 17、Node、OpenSSL 与 zip。首次构建生成项目专用临时调试签名，口令文件和密钥库仅保存在已忽略的 `build/android/`。保留此目录以便同签名调试升级。调试签名与应用可调试开关独立，APK 的 `debuggable` 为 `false`。

## 2026-12-15 本机验收

- JDK 17.0.21.1、Android API 34、aapt2 2.19-10229193、D8 8.2.2-dev。初次用 Android 桩库作 bootclasspath 时缺少 `LambdaMetafactory.metafactory`。采用 `javac --release 8` 加 Android 类路径后完整重建通过，仍有旧平台兼容 API 的弃用提示。
- [来源测试](test/OriginTest.java)通过 18 个无效输入和 10 项比较。桥接 JS 语法、打包后一致性、APK ZIP 完整性、zipalign 4 字节对齐和 apksigner v3 验签均通过。aapt2 检查 minSdk 29、targetSdk 34，只有网络、通知、前台服务与媒体投影前台服务四项权限，服务和通知接收器均未导出。
- [纯 Java AVC 测试](test/AvcTest.java)通过。覆盖组装 SPS/PPS/IDR、三或四字节起始码、四字节长度前缀、差分帧、无效数据、两帧背压、IDR 恢复和跨线程停止后丢弃回调。
- [纯 Java 输入令牌测试](test/InputLeaseTest.java)通过，覆盖会话 ID/令牌绑定、10 秒租约、过期、令牌轮换和撤销清零。APK 清单确认 `canRetrieveWindowContent=true`、`canPerformGestures=true`、无障碍服务未导出且仅申请四项常规权限。
- [纯 Java 滚轮手势测试](test/WheelGestureTest.java)通过，覆盖竖直/横向主轴方向、零位移和无效尺寸；`TapInputService` 现在按主方向生成滚动滑动，横向滚轮不再被当作竖直滑动。
- [纯 Java 文字编辑测试](test/TextEditTest.java)通过，覆盖选区替换、Unicode 插入、Backspace、前向 Delete、代理对、退格后光标及左右方向键光标折叠/移动。`TapInputService` 可向焦点可编辑节点插入普通字符/空格、Backspace、Delete、ArrowLeft/ArrowRight，并在 API 30+ 请求 IME Enter；前端单字符键保留实际字符大小写。Home 仍作为 Android 全局主页动作。
- `TapInputService` 记录 Ctrl/Alt/Meta 的按下与抬起；组合键按下期间不把字符键当作文字插入，`disarm` 时清零，避免 Ctrl+C/Alt 组合误输入。
- **系统输入尚未在 Android 真机验证**：系统设置开启无障碍、全局手势/滑动、当前焦点可编辑文字、跨应用触控、锁屏/断网/旋转/撤销释放以及真实键盘/输入法行为均需实机；不能用纯 Java 测试或打包结果代替。
- 本地调试程序 `out/v2/TapSkip-Android-debug.apk` 每次重建后以脚本输出为准。各次验收按对应版本的校验清单区分。
- **未部署、未做真机或模拟器验收。** 待检验系统选择器取消与重试、通知停止、锁屏、断网、MediaCodec 输出、JPEG 回退、网页回调和双端收帧。切换应用或拉下通知栏可能立即停止，旋转导致 Activity 重建会退出会话。系统限制捕获的窗口可能显示黑屏。设备缺少投屏或通知关闭时，可继续查看和使用白板。
