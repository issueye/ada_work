# 插件:img-helper(Go 工具:图片读取与处理)

> 位置 `plugins/tool/img-helper`，kind=go，内置注册进 `platform/host/builtins`。
> 只消费 `seam/fs`：路径归一、沙箱、工作区只读/可写、能力授权（caps）与审计都
> 走 fs 实现和策略链；插件自身只负责参数校验、解码、像素处理与结果格式化。

## 1. 定位

| 层 | 内容 |
|---|---|
| 插件 | `plugins/tool/img-helper`（`inject: tools + fs`，`caps: fs.read / fs.write`，`trust: builtin`） |
| 工具 | `image_info`（元数据）、`image_read`（把画面带回模型）、`image_edit`（处理并保存） |
| 编解码 | Go 标准库 `image/png`、`image/jpeg`、`image/gif`（无新增第三方依赖） |

## 2. 工具

| 工具 | 能力 | 关键参数 / 边界 |
|---|---|---|
| `image_info` | 读取图片元数据 | `path`。返回格式、MIME、宽高、是否含透明像素、文件大小；不把图片送进模型 |
| `image_read` | 读取图片并以 `llm.BlockImage` 返回给模型看（与 `computer_screenshot` 同一通道） | `path`；`maxEdge` 默认 1280（16–4096，小图不放大）；`format` `png`（默认）/`jpeg`；`quality` 默认 85（1–100） |
| `image_edit` | 处理图片并原子写入新文件 | `path`、`out`；可选 `crop{x,y,width,height}`、`rotate(0/90/180/270)`、`flip(horizontal/vertical/both)`、`resize{width,height,fit}`（`contain` 默认 / `cover` / `stretch`）、`format`（缺省按 `out` 扩展名推断，再退回输入格式）、`quality` |

处理顺序固定为：**裁剪 → 旋转 → 翻转 → 缩放 → 编码**；`image_edit` 的说明文字与
`details.steps` 会列出实际执行的步骤。`resize` 只给一边时按比例计算另一边；
`cover` 先等比放大覆盖目标框再居中裁剪；`contain` 完整放入目标框；`stretch` 直接拉伸。

### 2.1 在 ada_chat 中展示

`image_read` 返回的 `llm.BlockImage` 会随 `tool/result` 流式更新原样到达桌面端：
`ada_chat` 解析 `result.content` 里的图片块，按内容哈希落盘到聊天目录 `images/` 并挂到
`ToolCall.Images`，在助手消息工具卡片之后以「读取的图片」缩略图展示（带文件名/大小，
点击可全屏预览；生成中、过程折起、展开过程都可见）。只读图片文本或 `image_edit` 的
编辑结果仍以文本说明呈现，不会自动附回编辑后的图片。

## 3. 路径与安全边界

- 路径归一与 `text-helper` 一致：相对路径 → `/workspace/<p>`；`/workspace`、`/tmp`、
  `/host`、`/plugin` 虚拟根原样；宿主绝对路径（`E:\x`、`E:/x`、`/home/x`）→ `/host/...`。
  是否放行、只读/可写、符号链接与越界判定全部由 `fs-local` + 策略链负责。
- 调用 fs 时 ctx 以 `img-helper` 身份（`kernel.WithPrincipal`）发起，`caps-gate`
  按插件清单的 `fs.read` / `fs.write` 授权；写文件受 `fs-sandbox` / `workspace-guard` 约束。
- 安全上限（分配内存前先判）：输入字节 ≤ 32 MiB、单帧像素 ≤ 40 MP；显式 resize 单边 ≤ 8192；
  输出编码后 ≤ 4 MiB（与 fs-local 写上限一致，超出提示缩小尺寸或改用 jpeg）；
  `image_read` 返回图片同样 ≤ 4 MiB。
- 边界：GIF 只处理首帧（不保留动画）；不解析/回写 EXIF 方向；输出仅 `png` / `jpeg`；
  JPEG 无 alpha，透明像素编码前铺白底。

## 4. 注册与装配

- `platform/host/builtins/builtins.go` 注册 `img-helper`；清单由
  `go run ./scripts/tools/builtins-dump -source plugins` 生成，`platform/catalog` 的
  一致性测试守着清单与注册表同步。`catalog.BuiltinManifestAt` 现在会一并保留 Go 内置
  清单的 `trust`（与 `ui` / `caps` 相同），否则声明了 `fs.write` 的内置插件在装配期
  会因 trust 只剩 third-party 而被拒绝。
- 已加入 `examples/agent/agent.preset.json`（`enable`）与
  `scripts/package.ps1`（`$agentBase` 默认启用、系统提示词补充图片用法）；
  `image_info` / `image_read` / `image_edit` 在暴露清单单一事实源
  `scripts/tool-expose.json` 里直接暴露。

## 5. 验证

```sh
cd ada_go
go test ./plugins/tool/img-helper -count=1
go test ./platform/catalog ./platform/host/builtins ./platform/host/cli -count=1
go run ./cmd/ada plan --preset examples/agent/agent.preset.json
```

`img_helper_test.go` 覆盖真实 `seam-tools + seam-fs + fs-local + img-helper` 链路：
元数据（含透明通道/绝对路径/非图片/缺文件）、`image_read`（PNG/JPEG、maxEdge 缩放、
小图不放大、schema 拒绝）、`image_edit`（组合管线输出与像素来源、JPEG 扩展名推断、
cover、单边 contain、非法参数不落盘）；`img_ops_test.go` 覆盖路径归一与格式推断单元。
