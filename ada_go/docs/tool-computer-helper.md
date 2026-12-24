# computer-helper — 让模型看到屏幕

> 已移除：`computer-helper` 及 `seam-computer`/`computer-win32`/`computer-guard` 插件与 builtin 注册已删除，由独立进程
> `plugins/computer_use` 与 `ada_go/plugins/ui/computer-use` 的 `computer_*` 工具替代。
> 本文仅保留为旧插件的历史实现说明。

> 契约来源:[seam-computer.md](seam-computer.md) 与 [seam-api.md](seam-api.md) §3.2。
> 本页记录 `computer_displays` / `computer_screenshot` 的参数、返回、授权行为与启用方式。

## 1. 它解决什么

`ada rpc` 进程里的 agent 默认只能读文件、跑命令,看不到用户眼前的东西。`computer-helper`
把本机屏幕变成两个只读工具:

| 工具 | 作用 | 只读 | 超时 |
|---|---|---|---|
| `computer_displays` | 列出显示器:索引、是否主屏、物理分辨率、在虚拟桌面上的位置、缩放 | 是 | 默认 |
| `computer_screenshot` | 截整块显示器或其中一块区域,把画面作为**图片**返回给模型 | 是 | 3 分钟(给审批留时间) |

它是 `kind=go` 的内置插件:抓屏必须调 Win32,只能由 Go 做;图片按 AGENTS §5.6 不过 JSON 边界,
所以不是 TS 工具。图片以 `llm.BlockImage` 回到工具结果,由 `core/agent-loop` 原样渲染进模型消息。

## 2. `computer_displays`

输入:`{}`(没有参数)。

返回一段文字:

```
共 2 块显示器(物理像素;坐标是它在虚拟桌面上的位置,主屏左上角是原点):
- 显示器 0:主屏,位于 (0,0),缩放 150%
- 显示器 1:副屏,位于 (-1920,0),缩放 100%
computer_screenshot 的 region 用物理像素,原点是所选显示器的左上角。
```

`Details` 是 `{"displays":[{index,primary,width,height,x,y,scale}, …]}`,只给 UI/诊断。

## 3. `computer_screenshot`

### 3.1 参数

| 参数 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `monitor` | string / integer | `"active"` | `"active"` 鼠标所在显示器;`"primary"` 主屏;或 `computer_displays` 的索引(字符串或数字都接受) |
| `region` | object | 省略=整屏 | `{x, y, width, height}`,物理像素,**原点在所选显示器左上角**;为该显示器内的一块矩形 |
| `maxEdge` | integer | 1568 | 返回图片长边上限,范围 320–4096;原图更长时等比缩小,不放大 |
| `format` | string | `png` | `png` 或 `jpeg`;照片/视频画面用 JPEG 更省体积,文字界面用 PNG |

区域越过显示器边界时取交集;完全在显示器外、宽高 ≤ 0 时报错(不会悄悄截到别处)。

### 3.2 返回

`Content` 固定是两块:

1. 文字块:显示器编号与主/副屏、截的是整屏还是区域、原图尺寸、图片尺寸、缩放比例、
   格式与大小;如果被缩过,提示「用 region 截局部」;并附当前显示器清单。
2. image 块:`MimeType` + `Resource`(base64 编码的完整文件字节)。

`Details`(只给 UI,不进模型上下文):

```json
{
  "display": {"index":1,"primary":true,"width":2560,"height":1440,"x":0,"y":0,"scale":1.5},
  "sourceWidth": 2560,
  "sourceHeight": 1440,
  "scale": 0.6125,
  "image": {"mimeType":"image/png","width":1568,"height":882,"bytes":412345}
}
```

### 3.3 失败语义

| 情况 | 状态 | 文案 |
|---|---|---|
| 没有 `computer` 服务 / 非 Windows / 没有 provider | `denied` | 「当前环境不能截屏: …」 |
| 审批被拒、超时、没有审批人、取消 | `denied` | 「没有截屏,未获授权: …」或「截屏没有完成: …」 |
| 参数/索引/区域非法、Win32 抓取失败、编码失败 | `error` | 「截屏失败: …」 |

`denied` 的语义是「换做法也不会成功,别原地重试」;`error` 才可能是参数写错。

## 4. 授权行为

`policy/computer-guard` 在 provider 之上判定(默认 `approval="session"`):

- **每个会话第一次截屏**弹一次「需要审批」;允许后同一会话不再问。
- **完全权限**(`danger-full-access`)档默认不问;`askInDanger: true` 可以强制询问。
- **没有审批服务**时 fail-closed:拒绝,而不是静默放行。
- 列显示器(`computer_displays`)没有屏幕内容,**不审批**。
- 审批卡带 `toolCallId` / `toolName`,桌面端可以挂到具体工具卡片上;拒绝/超时会如实回到模型。

从 `computer_screenshot` 的结果里拿到的是真实屏幕内容(聊天窗口、密码管理器、别的项目代码都可能出现),
所以默认要问;要关闭询问时请在 preset 里显式写 `computer-guard: { approval: "never" }`,不要改 provider。

## 5. 启用与配置

```json
{
  "plugins": ["../plugins"],
  "patch": {
    "computer-guard": { "approval": "session", "approvalTimeoutMs": 120000 }
  }
}
```

发布包里 `computer-helper` 只进桌面线 `rpc-release.preset.json`(以及 `seam-computer` /
`computer-win32` / `computer-guard`)。`agent-release` 没有审批通道,启用 `computer-guard` 后会恒拒绝,
所以默认不放进去;需要时由用户自己给 `agent-release` 加 `seam-approval` + 审批人再启用。

`computer-helper` 的 `computer` 是**可选依赖**:seam 没挂上时插件照样注册,调用时返回 denied
(「没有 computer 服务:请启用 seam-computer 与 computer-win32」),而不是让整个插件停在 pending。

## 6. 模型看到的 wire 形态

OpenAI 兼容端点不接受 `role=tool` 消息里的图片,所以 `provider/llm-openai` 会:

- 把 tool 消息里的文字照常发出;
- 把连续 tool 消息里的图片收集起来,在这组之后补一条 `role=user` 消息(说明 + data URL);
- 只有图片的 tool 消息补一句占位文字,避免空 content。

`ada:tools` 的 `tool_exec` 会把内层结果整份转 JSON 给脚本,image 块在那里换成文字占位:
要看图必须直接调用 `computer_screenshot`,不能绕道 `tool_exec`。

## 7. 已知边界

- 只支持 Windows 桌面;锁屏/UAC 安全桌面、HDR/受保护内容可能黑屏。
- 不做窗口吸附、鼠标指针、用户交互式框选。
- 截图以 base64 留在会话事件里,长会话会持续占用上下文;目前没有自动卸载。
- `ada_chat` 的工具卡片暂不显示缩略图,只显示文字结果。
- 非视觉模型收到图片会由端点返回 400,与用户直接发图一致。

## 8. 验证

```powershell
go test ./plugins/tool/computer-helper ./plugins/provider/computer-win32 ./plugins/policy/computer-guard
go test ./plugins/provider/llm-openai ./platform/bridge
$env:ADA_TEST_SCREEN_LIVE = "1"; go test ./plugins/provider/computer-win32 -run Live -v
```

手动:重新打包后,在 `ada_chat` 里对机器人说「看一下我屏幕上现在是什么」→ 弹「需要审批」→
允许 → 模型描述屏幕内容;同会话再截一次不再弹窗。
