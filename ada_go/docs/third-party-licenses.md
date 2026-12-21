# 第三方许可证与代码出处

> 本页记录**从第三方项目改编**的代码与其许可证。直接依赖的 Go 模块仍以其各自仓库的 LICENSE 为准;
> 新增依赖按 AGENTS §12 走 ADR,并在本页补一条。

## 1. koma(MIT)— 截屏 GDI 实现

`plugins/provider/computer-win32/capture_windows.go` 的 Win32 抓屏流程(`EnumDisplayMonitors` /
`GetMonitorInfoW` / `GetDpiForMonitor` / `CreateDIBSection` / `BitBlt` 与 32bpp BGRA→RGBA 转换)
**改编自** [Kutius/koma](https://github.com/Kutius/koma) 的 `internal/winapi/capture_windows.go`。
本仓库按自己的 `seam/computer` 契约重写了类型、错误处理、DPI 感知与选区/缩放逻辑,保留的只是
Win32 调用顺序与常量。

原项目许可证:

```text
MIT License

Copyright (c) 2026 Kutius

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

该许可证文本随发布包保留;修改 `capture_windows.go` 时不得删除文件头与本文档的出处说明。

## 2. 其它依赖

| 依赖 | 用途 | 许可证 |
|---|---|---|
| `golang.org/x/sys` | Win32 系统调用(`NewLazySystemDLL` 等) | BSD-3-Clause |
| `github.com/evanw/esbuild` | TS 插件编译(间接依赖) | MIT |
| `github.com/MoeForge/moejs` | TS 插件运行时 | 见上游仓库 |
| `github.com/aymanbagabas/go-pty` | PTY 控制台:Windows ConPTY / Unix PTY(仅 ada_chat;见 ADR 0033) | MIT |

> 本页只列与**新增能力**直接相关的第三方代码;完整的依赖清单以 `go.mod` / `go.sum` 为准。
