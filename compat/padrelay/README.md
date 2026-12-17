# PadRelay 1.x 目录导出兼容层

这个目录提供可选的旧 PadRelay 服务端补丁源码，不是 TapSkip 的远控适配器。

- `directory.go.in`：从旧 `Hub.devices` 的本地注册表生成只读设备摘要并原子写入 `padrelay-v1.json`，只保留 ID、名称、尺寸、在线状态和允许的能力字段。
- `directory_test.go.in`：验证所有者过滤、字段剥离、在线边界和空清单。
- 导出器需要显式接入旧服务端启动流程：在 `Hub` 初始化后调用 `startDirectory(h)`，并设置 `TAPSKIP_DIRECTORY_PATH`、`TAPSKIP_DIRECTORY_OWNER`、`TAPSKIP_DIRECTORY_READER`。
- 它不修改旧服务端的账号、`/ws/device`、`/ws/control` 或远程控制协议，不授予 TapSkip 任何查看或操作权限；TapSkip 仍只读取本地文件。

可复现隔离测试：

```bash
cd <tapskip 项目目录>
make check-legacy-directory
```

脚本会复制旧服务端到临时目录、接入模板、构建并注册一个合成旧设备；现网 PadRelay 文件保持不变。
