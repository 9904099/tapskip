# 协作流程：发布 → 测试 → PR

[项目入口](README.md) · [验收计划](docs/acceptance.md) · [测试报告](docs/test-reports/README.md) · [待办](todo.md)

开发与测试的所有交互都通过 GitHub Pull Request 完成。**测试结论必须写成仓库里的文件**（`docs/test-reports/`），PR 描述只放摘要。这样结论会进入版本历史，开发侧也能用 git 直接读取。

```mermaid
flowchart LR
  D["开发：推送 tag vX.Y.Z-beta.N"] --> A["Actions：make check + 打包三端"]
  A --> R["GitHub Release（预发布）"]
  R --> T["测试：下载、真机测试"]
  T --> P["测试 PR：docs/test-reports/…"]
  P --> F["开发：fix 分支 PR，引用测试 PR"]
  F --> D
  P --> M["合并测试 PR = 结论归档"]
```

## 1. 发布（开发）

1. `main` 上 `make check` 全部通过，[todo.md](todo.md) 已更新。
2. 打标签并推送：`git tag -a v2.0.0-beta.N -m "…" && git push origin v2.0.0-beta.N`。
3. [Release 工作流](.github/workflows/release.yml) 会重新跑完整回归，打包下面三端产物，然后发布预发布版本（标签带 `-` 后缀即为预发布）：
   - `TapSkip-Desktop-*-windows-x64.exe`：Windows 客户端
   - `PadRelay-Android-*-arm64-test.apk`：PadRelay Android App，使用测试签名
   - `PadRelay-Server-*`：中继，含 linux amd64/arm64、windows amd64、macOS arm64
4. 每次 CI / Release 的结果会追加到 `ci-status` 分支的 `ci.md` / `release.md`。

## 2. 测试（测试者）

1. 从 [Releases](https://github.com/9904099/tapskip/releases) 下载对应版本，按 Release 说明安装。
2. 按 [验收计划](docs/acceptance.md) 执行用例，记录设备、系统版本、网络和结果。
3. 新建分支 `test/<版本>-<主题>`，例如 `test/2.0.0-beta.1-win-host`。
4. 复制 [TEMPLATE.md](docs/test-reports/TEMPLATE.md) 到 `docs/test-reports/<版本>/<日期>-<主题>.md` 并填写。截图和日志放在同名目录里，单个文件不超过 5 MB；录屏请外链。
5. 提交 PR，标题写成 `test: <版本> <主题>`，例如 `test: 2.0.0-beta.1 Windows 被控`。PR 描述按模板勾选用例结果。

**一个 PR 只写一个主题**（一个端或一组用例），便于逐条跟进。

## 3. 跟进（开发）

- 每个「失败」或「有问题」的用例，开发在测试 PR 里回复处理方式：修复、不修或需要更多信息。
- 修复用 `fix/<主题>` 分支提 PR，描述里写 `Refs #<测试 PR 号>`，并补自动化测试。
- 修复合并后发布新的 beta 版本，测试者在原测试 PR 里追加复测结果，也可以开新 PR。
- 测试 PR 结论确认后合并，[todo.md](todo.md) 和验收状态随之更新。

## 4. 分支与提交约定

| 分支 | 用途 |
| --- | --- |
| `main` | 随时可以发布；只接受通过 CI 的 PR |
| `test/*` | 测试报告 |
| `fix/*`、`feat/*` | 修复、功能 |
| `ci-status` | CI 自动写入的结果记录，不要手改 |

提交信息使用 `feat: / fix: / docs: / test: / chore:` 前缀。
