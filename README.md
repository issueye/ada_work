<p align="center"><img src="assets/logo/ada-logo-128.png" width="96" alt="Ada panda logo" /></p>

# ada_work

五个独立 Go 模块的单体工作区：同一个仓库，各自保留 `go.mod`。

| 目录 | 模块 | 说明 |
| --- | --- | --- |
| [ada_go](ada_go) | `github.com/issueye/ada_go_v2` | 插件内核与 agent 平台 |
| [ada_jsrt](ada_jsrt) | `github.com/issueye/ada_jsrt` | 执行层：esbuild 把 TS 降级为 JS，moejs 在进程内运行；被 `ada_go` 以 `replace ../ada_jsrt` 引用 |
| [ada_plugin](ada_plugin) | `github.com/issueye/ada_plugin` | UI 插件契约：`ui` 段、`ui.manifest.json` 摘要、签名信封；被 `ada_go`/`ada_t`/`ada_chat` 共用 |
| [ada_t](ada_t) | `github.com/issueye/ada_t` | 运行时模板/脚本编译与原生控件 UI |
| [ada_chat](ada_chat) | `ada_chat` | 桌面聊天客户端，依赖 `ada_t` 与 `ada_plugin`（通过 `ada_t`） |
| [demo](demo) | `demo/mygo-sample` | 用 MyGo 写的安卓示例「小样」：原生 UI 记账 demo，可打 APK/AAB，见 [demo/README.md](demo/README.md) |
| `dist/` | — | 发布打包产物，不入库 |

## 验证

```powershell
cd ada_plugin; go test ./...
cd ../ada_jsrt; go test ./...
cd ../ada_go; go test ./...
cd ../ada_t; go test ./...
cd ../ada_chat; go test ./...
```

`ada_go` / `ada_t` / `ada_chat` 都依赖同级目录的 `ada_plugin`（`replace ../ada_plugin`），
`ada_go` 还依赖 `ada_jsrt`；检出时必须这些目录一起存在，否则 `go build` 会因 `replace` 找不到模块而失败。

## 版本

当前版本见仓库根的 [VERSION](VERSION)（本次发布 `0.1.2`），变更记录见 [CHANGELOG.md](CHANGELOG.md)。

- 版号只有一个来源：`VERSION`。`ada_go/scripts/build.ps1` 与 `package.ps1` 默认读它，
  经 `-ldflags -X` 注入二进制与桌面程序；发布包名因此是 `ada-0.1.1-<goos>-<goarch>`。
- 源码直接 `go build` 的产物是 `dev`，不会被当成发布版。
- 查自己跑的哪一版：`ada version`（输出例 `ada 0.1.1(提交 abc1234)(windows/amd64)`）；
  桌面在「设置」页底部显示 `Ada Chat 0.1.1`。
- 发布顺序：改 `VERSION` → 提交 → 打 tag `v0.1.1` → `pwsh ada_go/scripts/package.ps1 -IncludeChat -OutputDir ../dist`。
  插件版本与产品版本是两条线，只有确实改了行为的插件才在 `platform/catalog` 里单列升版本。
