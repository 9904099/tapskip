# TapSkip

**手机、平板和电脑之间的双向远程桌面。** TapSkip 2.0 以 [PadRelay 1.x](https://github.com/9904099/padrelay) 的中继服务器和 Android 客户端为基础，新增 Windows PC 客户端：一个 EXE 既能控制其他设备，也能允许被控。

> [!IMPORTANT]
> **当前状态：2.0 开发中，暂不交测。** Windows 客户端已能登录 PadRelay、列出设备、在窗口内打开控制台，并能以被控端身份上线（H.264 实时画面，不支持时回退快照）。Windows 与 Android 真机尚未验收。进度见 [todo.md](todo.md)。

## 下载测试

从 [Releases](https://github.com/9904099/tapskip/releases) 下载：Windows 客户端、PadRelay Android 测试版 APK、PadRelay 中继。测试结论通过 Pull Request 提交，流程见 [CONTRIBUTING](CONTRIBUTING.md)。

## 快速开始

```bash
sudo bash scripts/setup-dev.sh     # 一次性配置开发环境（Ubuntu 24.04）
. /etc/profile.d/tapskip-dev.sh
make deps
make check                         # 完整回归 + 构建 out/TapSkip-Desktop-x64.exe
```

## 文档

| 文档 | 内容 |
| --- | --- |
| [产品文档](docs/product.md) | 定位、场景、平台矩阵、版本路线、2.0 功能清单、权限规则、性能目标 |
| [技术架构](docs/architecture.md) | 组件、关键流程、安全边界、技术选型、测试分层 |
| [PadRelay 协议](docs/padrelay-protocol.md) | 中继 HTTP / WebSocket 接口与消息格式 |
| [界面规范](docs/design.md) | 三端统一的配色、圆角、组件与设备类型识别规范 |
| [开发指南](docs/development.md) | 接手须知、目录结构、环境、命令、代码约定 |
| [验收计划](docs/acceptance.md) | 2.0 真机验收用例与测量口径 |
| [待办](todo.md) | 当前任务、优先级与完成证据 |
| [协作流程](CONTRIBUTING.md) | 发布 → 测试 → PR 的流程、分支约定 |
| [测试报告](docs/test-reports/README.md) | 各版本真机测试结论 |

## 目录

```
cmd/desktop/        Windows 客户端（Wails 入口 + 嵌入界面 ui/）
internal/padrelay/  PadRelay 协议客户端（登录、设备、被控设备通道）
internal/native/    系统输入（Windows SendInput、单窗口/多显示器范围守卫、Linux 测试后端）
padrelay/server/    中继服务端与新版 Web 控制台（多指手势、放大缩小、鼠标操作盘、虚拟键盘）
padrelay/android/   Android 客户端（被控 + 控制一体，统一视觉组件体系）
tests/              端到端测试（桌面界面、协议兼容、控制台播放、多指/缩放/鼠标盘/虚拟键盘）
scripts/            开发环境配置、发布打包（release.sh）
release/            发布说明模板、Android 测试签名
.github/            CI、Release 工作流和 PR 模板
docs/               文档；docs/archive/ 为历史资料
```

## 名称

英文名 TapSkip 已定；中文名「跳屏」与标语「轻轻一点，自由跨屏」仍是提案。已存在同名音频插件，对外发布前需核查商标与域名。

## 许可

PadRelay 为 MIT 许可。本项目只参考 TailRemote（AGPL-3.0）等项目的设计和测试方法，不引入其代码。
