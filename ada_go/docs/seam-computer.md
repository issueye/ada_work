# computer 能力:seam/computer、provider/computer-win32 与 policy/computer-guard

> 契约来源:[seam-api.md](seam-api.md) §1(通用约定)、§3(工具结果里的图片块)。
> 本页记录**已实现子集**:显示器枚举、整屏/区域截屏、缩放与编码;鼠标、键盘、窗口操作不在本期。
> 图片字节全程留在 Go 侧,只有工具层把它交给模型上下文。

## 1. 范围与分层

```
model ──tool_call──▶ tool/computer-helper       工具:参数、返回、Details
                        │ computer.WithCall(ctx, id)
                        ▼
                    seam/computer.Chain ──────▶ policy/computer-guard(approval + sandbox 档位)
                        │
                        ▼
                    provider/computer-win32(GDI;其它平台 EUNIMPLEMENTED)
                        │ Capture{Image: PNG/JPEG 字节}
                        ▼
                    tools.Result{Content: [text, image], Details}
                        ▼
                    core/agent-loop:image 块原样进下一轮模型消息
```

四个插件 id:`seam-computer` / `computer-win32` / `computer-guard` / `computer-helper`。
装配关系与 fs/shell 一致:`seam-computer` 提供 `*computer.Chain`;provider `Install` 底座;
policy `Decorate`;消费者 `Get` 得到组装后的 `Screen`。

## 2. 契约要点(已实现)

| 类型/字段 | 说明 |
|---|---|
| `Monitor{Index, Primary, Bounds, Scale}` | `Bounds` 是**物理像素**的虚拟桌面坐标(主屏左上角为原点,副屏可为负);`Scale` = DPI/96 |
| `Monitor.Width()/Height()` | 物理像素宽高 |
| `Region{X, Y, Width, Height}` | 相对**所选显示器**左上角的物理像素矩形;`Rect(Monitor)` 平移到虚拟桌面 |
| `Request.Monitor` | 显示器索引;`MonitorActive = -1` 表示鼠标所在显示器(取不到光标时退回主屏);零值就是索引 0 |
| `Request.Region` | 为 nil 时截整块显示器;越过显示器边界时取交集,完全在外则 `EINVALID` |
| `Request.MaxEdge` | 返回图片长边上限;0 = `DefaultMaxEdge`(1568);合法范围 320–4096,超出 `EINVALID` |
| `Request.Format` | `png`(默认)或 `jpeg`;大小写/空白不敏感,其它值 `EINVALID` |
| `Capture.SourceWidth/SourceHeight` | 实际截取区域在屏幕上的原始像素尺寸 |
| `Capture.Scale` | 返回图片相对原图的缩放比例(`Image.Width / SourceWidth`);未缩小为 1 |
| `Capture.Image` | `MimeType` + **完整文件字节**(不是 base64);长边已按 `MaxEdge` 等比缩小 |
| `Screen` | `Monitors(ctx)` / `Capture(ctx, req)`;后续鼠标/键盘/窗口按可选扩展接口追加,不改本接口 |
| `WithCall(ctx, callID, toolName)` | 把「这次调用」放进 ctx,策略层据此把审批卡挂到具体工具调用 |
| `CallFrom(ctx)` | 读回调用身份;没有时返回 `ok=false` |

`Chain` 与 `seam/shell`/`seam/fs` 同形:`Install(base)` 只能装一次、返回 `Dispose`;
`Decorate(fn, priority)` 高优先级在外层、同级后注册者在外层;`Get()` 组装当前链,
未安装底座返回 `EUNIMPLEMENTED`;`Applied()` 返回诊断用的优先级列表。

## 3. 错误码

| 码 | 场景 | 工具层映射 |
|---|---|---|
| `EUNIMPLEMENTED` | 没有 `computer` 服务、链上没有 provider、非 Windows 平台 | `StatusDenied`(换做法也不会成功) |
| `EDENIED` | 审批被拒/超时/没有审批服务(`Source=approval`)或未来 caps 拒绝 | `StatusDenied` |
| `EINVALID` | 显示器索引越界、区域为空、`maxEdge`/`format` 非法 | `StatusError` |
| `EUNAVAILABLE` | Win32 调用失败(GetDC/BitBlt 等) | `StatusError` |
| `ECANCELED` | 调用方取消 | `StatusDenied` |

## 4. provider/computer-win32

- **枚举**:`EnumDisplayMonitors` + `GetMonitorInfoW` + `GetDpiForMonitor`。系统枚举顺序不保证稳定,
  按左上角排序后重排 `Index`,保证「先 `computer_displays` 再 `computer_screenshot`」拿到同一块屏。
- **DPI 感知**:`ada` 是控制台进程,默认不带 DPI 感知,高缩放比下 `BitBlt` 得到的是系统缩小后的模糊图。
  抓屏前 `runtime.LockOSThread` + `SetThreadDpiAwarenessContext(PER_MONITOR_AWARE_V2)`,只改当前线程,
  不改变整个进程的 DPI 感知(也就不影响同进程里宿主自己的窗口)。
- **抓取**:`GetDC(NULL)` → `CreateCompatibleDC` → `CreateDIBSection`(32bpp,负高度=自上而下)
  → `BitBlt(SRCCOPY|CAPTUREBLT)`;`CAPTUREBLT` 失败时回退到 `SRCCOPY`(分层窗口可能缺失,但不整次失败)。
  BGRA 逐像素换成 RGBA,alpha 固定 255(DIB 的 alpha 不可信)。
- **裁剪/缩放**:区域先与显示器求交集;长边超过 `MaxEdge` 时用手写盒滤波缩小(整数比/非整数比都按
  向上取整划分源区间,相邻块不重叠不留缝),**不放大**。不引入 `golang.org/x/image`,避免新依赖 ADR。
- **编码**:`image/png` 或 `image/jpeg`(质量 85;更低会在 UI 文字边缘出现可见振铃)。
- **其它平台**:`capture_other.go`(`//go:build !windows`)返回 `EUNIMPLEMENTED`;插件照样注册,
  preset 不需要按平台分支。

## 5. policy/computer-guard

配置(plugin config):

| 字段 | 默认 | 说明 |
|---|---|---|
| `approval` | `session` | `session` 每个会话首次截屏问一次;`always` 每次都问;`never` 不问 |
| `approvalTimeoutMs` | `120000` | 单次审批等待上限;瞬时截屏不该无限等 |
| `askInDanger` | `false` | `danger-full-access` 档是否仍然询问 |
| `sandboxBackend` | 空 | 读哪条 sandbox 注册表记录;空串用 `Get("")` 的默认后端 |
| `approvalBackend` | 空 | 传给 `seam/approval.Ask` 的审批人 id |

判定顺序:

```
approval=never                 → 放行
danger-full-access 且 !askInDanger → 放行
approval=session 且本会话已批准 → 放行
其余                            → seam/approval.Ask(失败/拒绝/超时 → EDENIED)
```

- `Monitors` 不涉及屏幕内容,**直接透传**。
- 审批请求:`Source="computer"`、`Op="computer.capture"`、`Target` 描述「整屏/鼠标所在屏/显示器 N/区域 WxH」、
  `Details` 带 `sessionId`(授权归属)与 `toolCallId` / `toolName`(来自 `computer.WithCall`)。
- 会话归属先取 `seam/approval.UISessionFrom`(子代理的审批卡落在父会话),再取 `seam/session.FromContext`;
  都取不到时按空串处理:**不记住**,下次仍会问。
- 已批准集合挂装饰器实例上,`session` 模式每个会话只问一次;上限 256 个,先进先出淘汰
  (会话没有结束事件,淘汰只是下次再问一次,不会误放行)。
- 审批结束广播 `approval/decided`:`{source, target, allow, approver, reason}`。
- **fail-closed**:没有 `approval` 服务或审批人报错时拒绝。sandbox 服务不可用时按「不是 danger」处理,
  结果是去问用户,而不是放行。

## 6. 与 llm-openai 的衔接

`core/agent-loop` 把工具结果里的 image 块原样渲染成 `role=tool` 消息的内容。OpenAI 兼容端点**不接受
tool 消息里的 image_url**(会 400),所以 `provider/llm-openai.toWireMessages` 做了两件事:

1. tool 消息只输出文字(只剩图片时补一句占位,避免空 content);
2. 连续几条 tool 消息里的图片收集起来,在这组之后插一条 `role=user` 消息(带工具名的说明 + data URL);
   并行工具调用产生的多条结果只补一条。没有图片时 wire 与旧版完全一致。

`platform/bridge` 的 `ada:tools.invoke` 会把内层结果整份转 JSON 给脚本,image 块在那里换成文字占位
(提示直接调用 `computer_screenshot`),避免几百 KB 的 base64 过 JSON 边界(AGENTS §5.6)。

## 7. 测试矩阵

| 场景 | 用例 |
|---|---|
| Chain 安装/重复安装/卸载 | `computer.TestChainInstall` |
| 装饰器顺序与卸载 | `computer.TestChainDecorateOrder` |
| `WithCall` 往返(空 callID/nil ctx) | `computer.TestWithCall` |
| `EDENIED`/`EINVALID` 与 `Region.Rect` | `computer.TestErrorsAndRegion` |
| seam 插件提供 `computer` 服务 | `computer.TestPluginProvidesService` |
| 尺寸计算(不放大、四舍五入) | `computerwin32.TestFitSize` |
| 盒滤波(整数比/非整数比/颜色) | `computerwin32.TestDownscale` |
| 无需缩小时返回原图 | `computerwin32.TestDownscaleToFitIdentity` |
| PNG/JPEG 编码可解码 + `normalize` | `computerwin32.TestEncodeAndNormalize` |
| 选屏/区域/缩放/格式(合成画面) | `computerwin32.TestCapturePipeline`、`TestCaptureRegion`、`TestCaptureScaleAndFormat` |
| 无显示器/非法索引/空区域/取消 | `computerwin32.TestCaptureFailures` |
| 插件安装底座 | `computerwin32.TestPluginInstallsBase` |
| 真实抓屏冒烟(默认跳过) | `computerwin32.TestLiveCapture`(`ADA_TEST_SCREEN_LIVE=1`) |
| `never` / danger 跳过 / 无审批 fail-closed | `computerguard.TestNever`、`TestDangerSkipsApproval`、`TestNoApprovalFailsClosed` |
| `session` 同会话只问一次 / `always` / 拒绝不记住 | `computerguard.TestSessionAsksOnce`、`TestAlwaysAndNoSession`、`TestDenyIsNotRemembered` |
| 审批人报错/超时/广播 | `computerguard.TestApproverFailureDenies`、`TestEmitsDecided` |
| `Monitors` 透传 / 审批标题 | `computerguard.TestMonitorsPassThrough`、`TestDescribeRequest` |
| 内核装配(有/无 provider、非法配置) | `computerguard.TestPlugin` |
| 工具返回 text + image + Details | `computerhelper.TestScreenshot` |
| 显示器清单 / 参数解析 / 失败映射 / 无服务 | `computerhelper.TestDisplays`、`TestScreenshotMonitorSelection`、`TestScreenshotRegionAndOptions`、`TestScreenshotFailures`、`TestWithoutComputer` |
| tool 图片 → 尾随 user 消息 | `openai.TestToWireMessagesToolImage` |
| `ada:tools.invoke` 剥离 image 块 | `bridge.TestHostToolsInvokeStripsImages` |
| 端到端(假端点 + 假 provider + agent-loop) | `computerhelper.TestEndToEndScreenshotWire` |

## 8. 已知边界(诚实记录)

1. **只支持 Windows**:非 Windows 返回 `EUNIMPLEMENTED`;Wayland/X11 与 macOS 没有实现。
2. **只有截图**:鼠标、键盘、窗口枚举/激活/吸附不在本期(见 §9 扩展路径)。
3. **不做窗口吸附、用户交互式框选、HDR 保真、鼠标指针、受保护内容**;锁屏/UAC 安全桌面、
   部分 DRM/HDR 播放器会抓到黑屏或异常颜色,provider 不检测。
4. **缩放是近似**:盒滤波只按目标像素覆盖的源区间平均,不做 gamma 校正;缩小后小字仍可能不可读。
5. **JPEG 有损**:文字界面优先 PNG;JPEG 适合照片/视频画面。
6. **图片会留在会话里**:截图以 base64 存在 `tool/result` 事件,和用户发图一样参与后续上下文,
   目前没有落盘/卸载策略;长会话需要自己注意上下文成本。
7. **非视觉模型**:端点会返回 400,与用户直接发图一致,不在本能力内兜底。
8. **`ada_chat` 不显示缩略图**:工具卡片目前只能看到文字结果(另开)。
9. **多显示器 + 混合 DPI**:每次枚举/抓屏都会重新进入物理像素;如果系统在两次调用之间改了缩放,
   索引仍按左上角排序稳定,但同一索引的 `Bounds` 可能变化。
10. **远程桌面/无桌面会话**:`BitBlt` 可能成功但画面为空;`TestLiveCapture` 只记录颜色多样性,不判失败。

## 9. 扩展路径

后续能力按**可选扩展接口**追加(与 `seam/agent.ImageRunner` 同一做法),不改 `Screen`:

```go
// 示意,尚未实现。
type Pointer interface {
    Move(ctx context.Context, x, y int) error
    Click(ctx context.Context, button string) error
}
type Keyboard interface {
    Type(ctx context.Context, text string) error
    Key(ctx context.Context, combo string) error
}
type Windows interface {
    List(ctx context.Context) ([]Window, error)
    Activate(ctx context.Context, id string) error
}
```

消费者(工具)用类型断言探测能力;provider 可以选择只实现其中一部分。
策略层同样按新操作追加 `Op`(例如 `computer.click`),复用同一个 `approval` 服务与
`seam/computer` 的 `WithCall` 归因。

## 10. 验证命令

```powershell
go build ./... ; go vet ./...
go test ./plugins/seam/computer ./plugins/provider/computer-win32 ./plugins/policy/computer-guard ./plugins/tool/computer-helper ./plugins/provider/llm-openai ./platform/bridge ./platform/catalog ./platform/host/builtins
$env:ADA_TEST_SCREEN_LIVE = "1"; go test ./plugins/provider/computer-win32 -run Live -v
pwsh scripts/guard.ps1
```
