# mygoui 本地 fork（裁剪版）

来源：`github.com/Cyenoch/mygoui v0.6.0`（MIT，见 `LICENSE` / `NOTICE.md` 原文保留）。

## 为什么 fork

mygoui v0.6.0 是上游最新版，`go.mod` 锁 `github.com/egoist/mygo v1.0.0-beta.14`。
ada_mobile 升 mygo `v1.0.0-beta.16`（现 beta.17）后它编译不过，错误面只有一处：

```
uiarc/markdown_view.go:110: cannot use options.OnLink (func(url string))
  as func(url string) bool value in struct literal
```

beta.16 把 `ui/markdown.Options.OnLink` 从 `func(url string)` 改成
`func(url string) bool`（返回 true = 已处理/抑制默认打开，nil 或 false 走默认）。
上游尚无适配 beta.16/17 的发布（2026-12-28 复查：mygoui 最新仍
v0.6.0 锁 beta.14，mygoicons v0.5.0、mygostack v0.6.0、limumygo
v0.6.0 亦无新版），故本地 fork 打一处补丁，见
`uiarc/markdown_view.go` 的 `buildMarkdownOptions`：公开 API
`MarkdownOptions.OnLink func(url string)` 不变，内部包装并返回 true，
保持旧语义（设置了 OnLink 即全接管、不走默认打开）；nil 仍为 nil。

## 裁剪范围

只保留 ada_mobile 实际拉入的两个包的非测试文件：`uiarc/`、`headless/`。
未带入：上游测试（79 个 `*_test.go`，部分依赖 `internal/gallery`）、
`cmd/`、`internal/gallery`、`internal/iconcatalog`、`stacktable/`、文档与示例。
因此上游自带测试在本仓不跑，验证靠 ada_mobile 的 build/vet/test 与交叉编译。

除上述一处补丁与本文件、`go.mod`（mygo 升 beta.17）外，源码与 v0.6.0 原样一致。

## 何时删除

上游发布适配 beta.17（或更高）的版本后：删本目录，`ada_mobile/go.mod`
去掉 `replace github.com/Cyenoch/mygoui => ./third_party/mygoui`，
升到该版本并全量回归。不要在本 fork 里加新功能，避免与上游漂移。
