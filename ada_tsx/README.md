# ada_tsx

ada_work 前端插件的 TSX 运行时：插件用 TypeScript/TSX 写界面，跑在
[moejs](https://github.com/MoeForge/moejs)（纯 Go JS/TS 字节码 VM）上，
直接驱动 [mygo](https://github.com/egoist/mygo) 原生 UI（`package ui`），
无 WebView、无虚拟 DOM、运行时无 Node/Bun、无 cgo。

## 出处

本模块 fork 自 [egoist/mygo-tsx](https://github.com/egoist/mygo-tsx)
（commit `6f10f026`，MIT，见 [LICENSE](LICENSE) 与仓库根
[THIRD_PARTY_NOTICES](../THIRD_PARTY_NOTICES)），package 名保持上游的
`tsx` 以便跟进上游。相对上游的改动只有：

- module 路径改为 `github.com/issueye/ada_tsx`，mygo 锁
  `v1.0.0-beta.17`、moejs 锁 `v0.1.1`（含批0 的
  `elements.go` mountNumberInput 三行 `el`→`el.Element` 适配）；
- 删除上游 `cmd/`（脚手架 CLI）、`examples/`、`packages/tsx-types`
  （npm 类型包）：插件包方向不变，打包走 ada_work 自己的流水线；
- 安全面（`security.go`、`internal/tsxbc/path.go`，见下）：上游假设
  跑的是应用自己的可信源码，插件是第三方代码，默认必须收紧。

上游用法文档见 [docs/tsx.md](docs/tsx.md)，其中与安全默认冲突处以
本文件为准。

## 安全默认（deny-by-default）

`Options.Security` 零值即安全默认，宿主按插件清单逐项放行：

| 面 | 默认 | 放行方式 |
|---|---|---|
| 内存 | 每 realm 上限 64 MiB（`DefaultMemoryLimit`） | `Options.MemoryLimit`（负数=不限，仅可信代码） |
| 执行超时 | 每轮同步 JS 5s（`DefaultExecTimeout`），死循环被 Interrupt 中断，`Close` 同样能停 | `Security.ExecTimeout`（负数=不限） |
| eval / Function | 关闭（moejs `DisableDynamicCode`，含间接 eval 与构造器链） | `Security.AllowDynamicCode` |
| 宿主能力 | `clipboard` / `openURL` / `onShortcut` / `setTheme` / `toast` / `announce` 调用即抛 `ErrCapabilityDenied`；`<Link url>` 点击不开浏览器（`useTheme` 只读，恒允许） | `Security.Capabilities` 逐项 |
| Go 服务暴露 | `Bind` 全暴露（仅可信服务） | 插件用 `BindOnly` / `BindAsOnly` / `BindAsyncOnly` 方法级白名单，未列入方法不可见 |
| 宿主服务 dispatch | 无 | `BindDispatch(name, caller, fn, opts)`：caller 身份由 Go 侧绑定（`NewCallerIdentity(插件id)`），JS 传参伪造无效；`DispatchOptions.Authorize` 供宿主按 `ui.capabilities` 逐调用复核 |
| 模块路径 | 包含校验：`../` 越界、绝对路径、盘符、反斜杠越界、指向根外的符号链接一律拒绝（静态 import、动态 import、BuildBundle 打包期一致） | 无放行开关，插件只能读自己根内模块 |

每项都有可运行测试证明，见 `security_test.go`。

宿主仍负责：绑什么进 `mygo/go`（绑定即授权，Go 函数以宿主权限运行）、
dispatch 的 Authorize 策略、插件目录本身的权限（符号链接检查与读取
之间有 TOCTOU 窗口，靠目录权限兜底）。

## 类名样式（tailwind 通道）

`internal/tailwind/` fork 自
[Lotus0614/mygo-tailwind](https://github.com/Lotus0614/mygo-tailwind)
（`6389431`，MIT，见 `internal/tailwind/LICENSE` 与根
THIRD_PARTY_NOTICES）：`class="gap-2 p-3 rounded-md bg-panel
hover:bg-fill-hover"` 类名字符串解析成 `style.Attr`，与对象式
`style={{...}}` 共存（class 先、style 后覆盖），`cx()` 条件拼接，
响应式 `class={() => ...}`。相对上游的改动：Parse-only（非法类名
报错不 panic 宿主）、解析缓存与输入限额、语义色经宿主主题令牌
动态映射（`bg-panel`/`text-muted`/`border-divider` 等，皮肤切换
重解析不 stale）、圆角阶梯钳到宿主上限 6。作者面口径见技能
plugin-authoring 的 tsx 参考；`ada check` 静态校验类名字面量。

## 开发

```sh
go build ./... && go vet ./...
go test ./...
go test -tags mygo_tsx_prebuilt .   # 无编译器的预编译字节码模式
```
