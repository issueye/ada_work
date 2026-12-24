<p align="center"><img src="assets/logo/ada-logo-128.png" width="96" alt="Ada panda logo" /></p>

# ada_work

六个独立 Go 模块的单体工作区：同一个仓库，各自保留 `go.mod`。

| 目录 | 模块 | 说明 |
| --- | --- | --- |
| [ada_go](ada_go) | `github.com/issueye/ada_go_v2` | 插件内核与 agent 平台；桌面发行包附带可独立部署的中继程序 `ada-relay`（配置、TLS、健康检查），见 [中继服务说明](ada_go/docs/relay-server.md) |
| [ada_jsrt](ada_jsrt) | `github.com/issueye/ada_jsrt` | 执行层：esbuild 把 TS 降级为 JS，moejs 在进程内运行；被 `ada_go` 以 `replace ../ada_jsrt` 引用 |
| [ada_plugin](ada_plugin) | `github.com/issueye/ada_plugin` | UI 插件契约：`ui` 段、`ui.manifest.json` 摘要、签名信封；被 `ada_go`/`ada_t`/`ada_chat` 共用 |
| [ada_t](ada_t) | `github.com/issueye/ada_t` | 运行时模板/脚本编译与原生控件 UI |
| `ada_chat` | `ada_chat` | 桌面聊天客户端，依赖 `ada_t` 与 `ada_plugin`（通过 `ada_t`） |
| [ada_mobile](ada_mobile) | `ada_mobile` | 用 MyGo + MyGoui（UIArc）写的原生手机客户端：支持局域网直连 `ada rpc -listen` 与中继 `ada relay` 两种模式，提供机器人与项目组抽屉、会话搜索、富助手消息（思考/工具/图片/计划/用量）、权限与提问、能力页、自动重连，见 [ada_mobile/README.md](ada_mobile/README.md) 与 [功能需求报告](ada_mobile/docs/feature-research.md) |
| [demo](demo) | `demo/mygo-sample` | 用 MyGo 写的安卓示例「小样」：原生 UI 记账 demo，可打 APK/AAB，见 [demo/README.md](demo/README.md) |
| `dist/` | — | 发布打包产物，不入库 |

## 架构与现状

数据流：用户在 `ada_chat`（桌面）或 `ada_mobile`（手机）发消息 → 自研 RPC
（ADR 0026，手机不在局域网时经 `ada-relay` 房间配对透传）→ `ada_go` agent
进程按 preset 装配插件（llm/tools/session/policy）→ 工具执行
（fs/shell/子代理/项目组）→ 事件流回客户端渲染思考/工具/计划/用量。
`ada_jsrt` 是 TS 插件执行层，`ada_t` 把 TSX 编译为 mygo 原生控件，
`ada_plugin` 是三方共用的 UI 插件契约。

完成度：稳定基线 `0.3.0`，移动端 `0.4.x`；M1–M4 完成，M4.5/M5 部分完成，
剩余 OS 级沙箱强制与真实桌面窗口（ADR 0001，复议 2027-01-15）。
已知边界：网络模块不经 seam/caps（ADR 0011/0012 主动放弃）、sandbox 只判定
不强制、子代理 P0 只读不可嵌套。

风险：体量大且单人维护，文档与代码同步压力大；mygo 版本分裂
（ada_chat v0.10.0 / ada_mobile beta.14）；本地 `replace` 依赖使模块未独立发布；
无 GitHub Release 与签名分发。

文档入口见 [docs/README.md](docs/README.md)（文档地图）；
功能全貌见 [docs/feature-inventory.md](docs/feature-inventory.md)（功能清单）。

## 验证

```powershell
cd ada_plugin; go test ./...
cd ../ada_jsrt; go test ./...
cd ../ada_go; go test ./...
cd ../ada_t; go test ./...
cd ../ada_chat; go test ./...
cd ../ada_mobile; go test ./...
```

`ada_go` / `ada_t` / `ada_chat` 都依赖同级目录的 `ada_plugin`（`replace ../ada_plugin`），
`ada_go` 还依赖 `ada_jsrt`；`ada_mobile` 通过 `replace ../ada_go` 等复用同一套契约，检出时
这些目录要一起存在，否则 `go build` 会因 `replace` 找不到模块而失败。

## 版本

当前稳定基线见仓库根的 [VERSION](VERSION)（`0.3.0`），变更记录见 [CHANGELOG.md](CHANGELOG.md)。
完整规则见 [VERSIONING.md](VERSIONING.md)：

- 正式版 `X.Y.Z`；基于当前稳定基线的开发快照 `X.Y.Z-dev.N`（`N` 从 1 递增，已交付的
  版本号不复用、不重发）。`VERSION` 只保存稳定基线，开发快照用打包参数临时指定，
  不把 `-dev.N` 写进 `VERSION`。
- `ada_go/scripts/build.ps1` 与 `package.ps1` 默认读 `VERSION`，经 `-ldflags -X`
  注入二进制与桌面程序；包名是 `ada-<version>-<goos>-<goarch>`。源码直接 `go build`
  的产物是 `dev`，只用于本地调试。
- 查版本：`ada version`（例 `ada 0.3.0(提交 abc1234)(windows/amd64)`）；桌面在「设置」
  页底部显示同一版本。
- 开发快照：`pwsh ada_go/scripts/package.ps1 -Version 0.3.0-dev.1 -IncludeChat -OutputDir ../dist`。
- 正式发布：按规则修改 `VERSION` 并更新 CHANGELOG → 提交 → 打 tag `vX.Y.Z` →
  `pwsh ada_go/scripts/package.ps1 -IncludeChat -OutputDir ../dist`。
  插件版本与产品版本是两条线，只有确实改了行为的插件才在 `platform/catalog` 里单列升版本。
