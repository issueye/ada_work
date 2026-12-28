# mygo v1.0.0-beta.16 迁移盘点

分支 `mygo_v1.0.0-beta.16`（main 不动、不合并）。Jessica 已批准在分支升级。
本文是批 1 盘点 + 实测记录，后续批次按「迁移顺序」推进，每批更新本文状态。

实测环境：Go 1.27.5（`~/workspace/.tools/go`），beta.16 已在模块缓存；
上游最新版用 `go list -m -versions` 于 2026-12-27 核对（注意：mygo 已有
v1.0.0-beta.17，本次按批准口径仍升 beta.16，不顺带跳版）。

## 各模块 mygo 版本（批 1 前）

| 模块 | mygo | 直接用 mygo 的文件 | 状态 |
|---|---|---|---|
| ada_mobile | v1.0.0-beta.14 | 39 | **批 1 已升 beta.16** |
| tools/ada_pack | v0.10.0 | 2（gui.go、engine.go 的 ldflag） | **批 1 已升 beta.16**（gui.go 重写） |
| ada_chat | v0.10.0 | 179 | **批 3 已升 beta.16**（对账兼容层，ui 回归 17 未清） |
| ada_t | v0.10.0 | 21 | **批 2 已升 beta.16** |
| plugins/ada_kako | v0.10.0 | 1 | **批 3 已升 beta.16** |
| plugins/ada_index、plugins/computer_use | 无直接依赖（经 ada_chat 传递） | 0 | 随 ada_chat |
| ada_go、ada_jsrt、ada_plugin | 无 mygo | 0 | 不受影响 |

关键事实：v0.10.0 是 immediate API（`mui.Text(c, s)`、链式布局方法），
beta 系列是 retained API（元素建一次、状态走 signal、`style` 包属性）。
ada_chat/ada_t/ada_pack 的升级不是改版本号，而是视图层逐文件改写；
ada_mobile 已在 beta.14 retained API 上，升 beta.16 只差依赖兼容。

`-X github.com/egoist/mygo.production=1` 在 beta.16 仍存在
（`dev.go` 的 `var production string`，`mygo build` 同样注入），
ada_pack engine.go 的三处 ldflag 无需改。

## 第三方 UI 库处置

### mygoui / mygoicons / mygostack（ada_mobile）

- mygoui v0.6.0、mygoicons v0.5.0、mygostack v0.6.0 均为上游最新版，
  分别锁 mygo beta.14 / beta.12 / beta.14，无适配 beta.16 的发布。
- 实测：ada_mobile 只升 mygo 到 beta.16，编译错误面只有一处——
  mygoui `uiarc/markdown_view.go:110` 的 `OnLink` 签名
  （beta.16 把 `ui/markdown.Options.OnLink` 改为 `func(url string) bool`，
  返回 true 表示已处理/抑制默认打开）。mygoicons、mygostack 本身兼容。
- 处置（批 1 已落地）：本地裁剪 fork `ada_mobile/third_party/mygoui`
  （MIT 原文保留，只带 uiarc+headless 非测试文件，一处补丁，公开 API 不变），
  `ada_mobile/go.mod` 用 replace 指向它。上游出适配版后删 fork 切回，
  见该目录 README。不要在 fork 里加功能。

### lobe-mygo（ada_chat 73 文件、ada_t 8 文件）

- 当前锁伪版本 `v0.0.0-20261116124832-d88b4ad7f238`（其 go.mod 锁 mygo
  v0.8.4 预发布）；上游最新伪版本 `v0.0.0-20261204063053-301314e86855`
  （2026-12-04）也只锁 mygo v0.10.0。**没有 beta 版 lobe**。
- 用量（import 次数）：ada_chat 用 theme 62、feedback 39、lucide 35、
  action 33、display 21、field 16、overlay 12、markdown 9、form 5、
  code 4、motion 3、layout 3；ada_t 只用 theme、lucide。
- 实测（/tmp 副本把 ada_t 升 beta.16）：lobe `pkg/theme` 直接爆
  `undefined: ui.Color`（beta 把 Color 移到 `style` 包），整包不可用，
  不是一两处补丁能救的。
- 处置选项（后续批拍板，本文只盘点）：
  1. 放弃 lobe，自研替代：theme 令牌自维护（ada_chat 已有中性灰阶口径）、
     lucide 图标换 mygoicons（mobile 已在用，beta 兼容）、
     feedback/action/display/field/overlay/form 等组件用 beta 原生
     ui 元素 + 自有薄封装重写。工作量最大但终点干净。
  2. fork lobe 全量移植到 beta API：73 文件的依赖面，fork 体量远大于
     mygoui 裁剪版，且 lobe 内部也是 immediate 写法，等于替上游做迁移。
  3. 等 lobe 出 beta 版：无时间表，桌面端被锁在 v0.10.0。
  倾向 1（与此前「放弃 lobe 自研」路线一致），ada_t 只用 theme/lucide，
  可先行验证替代件，再推 ada_chat。

### onevra（ada_chat 23 文件、ada_t 2 文件）——批 1 新发现的阻塞

- `github.com/oneo-me/onevra/source v0.2026.19` 是上游最新版，锁 mygo v0.10.0。
- ada_chat 用 `components` 21 处、`icons/lucide` 4 处、`theme` 1 处；
  ada_t 用 `components` 2 处。
- 实测同上：`components` 爆 `undefined: ui.Color / ui.Selection /
  ui.GridState / ui.Handle / ui.ListState`，与 lobe 同级阻塞，
  此前盘点未计入，后续批必须一并处置（自研替代或 fork 移植，
  与 lobe 决策同批拍板）。

### limu / limumygo（ada_chat 1 文件 mermaid.go）

- 当前 limu/limumygo v0.5.1（limumygo 锁 mygo v0.7.4）。
- 上游 limumygo 已有 v0.6.0，锁 mygo **beta.13**，离 beta.16 只差三个
  beta；limu 本体无 mygo 依赖。
- 处置：ada_chat 批次里先升 limumygo v0.6.0 再测 beta.16 编译面，
  大概率小修；若仍爆，再考虑只保留 limu 布局/场景、自写 mygo 渲染层
  （mermaid.go 一文件，面小）。

## 迁移顺序（建议）

1. **批 1（本文）**：ada_mobile（beta.14→16 + mygoui fork）、
   tools/ada_pack（v0.10→16，gui.go retained 重写）。已完成，见下。
2. **批 2（已完成，`43014f6`）**：ada_t 升 beta.16，替代件口径已定（见下）。
3. 批 3：ada_chat（179 文件）+ plugins/ada_kako（1 文件，随 ada_chat
   同批换新）+ lobe/onevra 全量替代 + limu 升 v0.6.0。面最大，
   建议再按 UI 区域拆子批，每子批可编译可测。
4. 收尾：五件套同目录同批换新交付 Windows 实测；ada_pack 的
   production ldflag 已确认 beta.16 仍有效，无需改 engine.go；
   全仓 mygo 版本统一后删本文或归档。

顺序理由：先已在 beta 线的 mobile 探 beta.16 运行时差异，
再独立小工具 ada_pack 探 v0.10→beta 的改写成本（gui.go 约 340 行视图），
最后啃 ada_t/ada_chat 的组件库替代。ada_go/jsrt/plugin 无 mygo，不排期。

## 风险

- **组件库替代是主风险**：lobe+onevra 合计 ada_chat 96 个文件触达，
  自研替代的视觉/交互回归只能靠 Windows 真机逐页核对，
  无头测试覆盖不到（历史教训：自检绿≠真机好）。
- **retained 改写语义差**：immediate 每帧重跑 view，retained 建一次 +
  signal 绑定；漏绑定的状态会「界面不刷新」，Tester 的 untracked
  报告能抓一部分，仍需真机点一遍高频路径。
- **fork 漂移**：mygoui fork 只打一处补丁并写明删除条件；
  若后续批又 fork lobe/onevra，维护面叠加，优先自研替代。
- **beta 继续动**：beta.17 已发布，beta.16 不是终点；本分支先统一到
  beta.16，后续跟版成本应远小于本次（同为 retained API）。
- **移动端真机未验**：批 1 mobile 只验 linux build/vet/test +
  windows/darwin 交叉编译；Android 需 NDK cgo 链接（本机无 NDK，
  `CGO_ENABLED=0` 交叉编译在 beta.14/beta.16 同样失败，非回归），
  APK 构建与真机手感（手势、通知、语音、深色）未验。
- **ada_pack GUI 真机未验**：只验 build/vet/test + 无头截图渲染；
  Windows 窗口交互（胶囊点击、日志滚动、窄窗）未验。

## 批 1 实测记录

- ada_mobile 升 beta.16：除 mygoui 一处外零编译错误；fork 后
  build/vet/全量 test 绿，windows/amd64、darwin/arm64 交叉编译绿，
  windows vet 绿。测试修一处竞态：连接后自动刷新期间按钮名是
  「刷新中…」，`ui_review_test.go` 等刷新结束再断言触控区
  （beta.16 调度时序下偶发找不到「刷新」，单跑不复现、全量偶发）。
- ada_pack 升 beta.16：gui.go 全部 immediate 调用失效
  （`mui.RGB/Center/Stretch/CursorPointer` 不存在，Text/Row/Column/Box/
  Button/TextInput 签名全变，元素链式布局方法不存在），
  按 retained API 重写视图层，状态改 signal，engine/pipeline 不动。

## 批 2 实测记录（ada_t，`43014f6`）

- 放弃 lobe-mygo/onevra 依赖（go.mod/go.sum 已无）：theme 令牌转入
  `ada_t/lobe/tokens.go` 自维护（值源 @lobehub/ui 经 lobe-mygo MIT 表，
  字段名与 lobe-mygo `theme.Tokens` 对齐，颜色改 `style.Color`；
  `Tokens/Config/Light/Dark/NewConfig/Mix/TokensOf/Elevate/Size` 齐备，
  ada_chat 批 3 把 `lobetheme` import 换 `ada_t/lobe` 即可，`ui.Color`
  处改 `style.Color`）；lucide 换 mygoicons v0.5.0（白名单 33 名全有）；
  onevra 组件换 mygo beta 原生控件（Button/PrimaryButton/TextInput/
  Switch/Checkbox/Slider/Stepper/Rating/Segmented/Tabs/Popover/Dialog/
  AlertDialog/Table/Split/ProgressBar/Icon/Image/Markdown 均原生）。
- 渲染模型：每帧重放 → retained 对账。节点状态 signal + `ui.For` 按
  ID 复用元素，只更新变化的 props/子节点（props 快照比较，调用方原地
  改树也能检出）；a-model 绑定改 signal+shadow，用户编辑经控件
  `OnChange` 回报、JS 值对账同步不回报（光标/焦点/滚动保留，Tester
  已验）；Popover/Modal 开合保留「旧值不重开」语义；animate/transition
  落 `ui.Animate` 过渡层，keyframes/timeline 落 Animated/Memo 样式绑定
  （规格须挂载时声明，规格/run 变化重建重播）。
- API 变化（ada_chat 批 3 需跟）：`embed.Draw(c, slot)` 删除 →
  `embed.View(slot)` 挂载一次，槽位增删宿主用 signal+`ui.For` 管理
  （`Options.OnTree` 通知）；`Renderer.Render` 删除 → `View/ApplyTree`；
  `mygoui.ApplyLayout` 删除 → `StyleFor(tag, props) style.Attr`，
  `ParseColor/ParseAlign` 改 `style.Color/style.Alignment`；
  `lobe.Theme.ApplyNative` 改 `SetThemes` 语义（view 里调一次）；
  `backend/lobe` 退化为主题预设薄封装（`WithoutLobeComponents` 兼容保留）。
  TSX 标签/属性/事件/a-model 契约不变。
- 验证：ada_t 全量 test+vet 绿（Tester 覆盖点击/输入/弹层/a11y/动画/
  全标签冒烟，Untracked 为空），windows/amd64 交叉编译+vet 绿，
  无头截图宽 640/窄 340 目检不挤叠。
- 未验证：Windows 真机窗口交互（拖分栏、弹层焦点、IME 输入）、真实
  插件长会话对账性能、toast 200ms 轮询真机表现。分支上 ada_chat 仍
  v0.10、暂不可编译，批 3 处理。
- 批 3 提示：Checkbox/Switch 的切换占元素 OnClick 槽，覆盖会点不动；
  容器 click 用 `PassThrough` 绑定实现「无 handler 不吞外层点击」；
  `AccessSelected` 在 beta.16 落到 a11y 的 Selected（非 Checked）。

## 批 3 实测记录（ada_chat + plugins/ada_kako，2026-12-27）

- ada_chat 升 beta.16、放弃 lobe-mygo/onevra（go.mod 已无）、
  lucide 换 mygoicons v0.5.0、limu/limumygo 升 v0.6.0
  （`limumygo.View(sc, opts)` 无 ctx，mermaid 经 Custom 挂载，编译绿；
  真实 mermaid 图渲染未在真机验）。plugins/ada_kako 升 beta.16，
  build/vet/test 绿，windows 交叉编译绿。
- **渲染口径：对账兼容层，而非逐文件 retained 重写。** ada_chat UI
  约 35,200 行（internal/ui 180 文件），逐文件重写必然破坏机器人
  模式功能；新建 `ada_chat/internal/mui` 对账渲染器：页面仍以
  `Root(c)` 每帧描述树（Column/Row/Text + 链式属性 +
  `Clicked()/Hovered()` 查询），mui 与上一帧对账，身份相同节点经
  `ui.For` 按 key 复用 beta 元素，样式/文本/标签走 signal 绑定，
  焦点/光标/滚动不丢。lobe/onevra 替代件在
  `ada_chat/internal/lobe/*`、`ada_chat/internal/onevra/*`
  （theme 别名 ada_t/lobe 令牌，按钮中性实心、Modal 弹窗深度 1、
  Settings 左分类导航 + 搜索、Select/Menu/Tabs/Sidebar 等自研）。
  ada_t 插件槽/markdown/mermaid 经 `mui.Custom` 挂 retained 子树。
  视觉口径保持：去 AI 味中性灰阶、footer、弹窗 ≤1、机器人模式全功能。
- 已知简化：`AnimateTo` 直接返回目标值（抽屉无滑动动画）；
  Select/Popover 浮层位置固定近似；List 去虚拟化（长会话性能风险）；
  markdown 代码块走 beta 默认渲染；
  菜单选中/下拉开合经包级 map 下一帧回报。
- 小批提交（均已推送分支）：3.1 `6e4ba85` mui 对账渲染器；
  3.2 `2d61aff` lobe 替代件；3.3 `9678a3c` onevra 替代件；
  3.4 `d122600` 185 文件 import 切换接线（build/vet 全绿）；
  3.5 `a54b2ee` 事件帧补跑/按钮面/颜色标志/kako；
  3.6 `36c2ded` 布局默认拉伸/开关图标标签命中；
  3.7 `f088a1a` 输入框高度与按键槽；
  3.8 `f209e40` Tester 每帧重跑描述；
  3.9 `e9c8f1b` 局部副本回填/方向不改 kind/焦点转交；
  3.10 `0b23706` 原生菜单与下拉触发器；
  3.11 `e7d076b` 标签继承不越过带标签子树；
  3.12 `4103bc3` 输入回调继承/可点查询标记；
  3.13 `190021b` 设置导航叠层与弹窗面；
  3.14 `fabe6a7` Spinner 持续请求帧口径。
- 测试（2026-12-27 实测）：ada_chat 全量 `go test ./...`——
  cmd/app/bot/bus/design/mui/skins/ui-kit/procplugin 绿；
  internal/plugins 1 失败（TestAskFormPluginWizard）；
  internal/ui 29 失败。main 基线对照（同日 main `8fad323`
  worktree 全量）：ui 13 失败（Onevra 工作区、pet×2、PTY×3、
  review×2、status、subagent、todo×3），其中 Onevra 工作区
  在分支已转绿；分支 ui 回归 17 个：状态点位置、设置搜索第二次
  Esc/窄屏分类选择器/Esc 放弃确认、MCP 请求头编辑、侧栏平铺/
  全收起展开/新建工具条、桌面宠物窗、插件列表启停×3、供应商
  搜索/间距、Ctrl+K 收起侧栏聚焦、能力栏停靠宽度、遮罩后
  Ctrl+K。**未全绿，不要合并 main。**
- Windows 交叉编译：ada_chat 与 kako 绿；五件套已按 ada_pack
  口径重建到 `~/workspace/your_files/`（ada-chat-windows-amd64.exe、
  ada.exe、ada_pty.exe、computer_use.exe、ada_index.exe，
  版本 0.4.0 + 分支提交号注入，**分支构建、未签名**）；
  ada_go/plugins 源码本分支未改，your_files/plugins 未重同步。
- 未验证：Windows 真机窗口/IME/焦点滚动、插件槽同槽多窗口挂载、
  长会话列表性能（去虚拟化）、浮层定位近似、抽屉动画缺失、
  Toast 过期、mermaid 真实渲染、机器人模式全功能真机点一遍。

## 清回归记录（2026-12-27，分支）

- 17 个分支回归已清零（批1 `5cf14f3` Esc 消费/焦点回收、批2 `e5832fc`
  侧栏/布局/窄屏分类选择器、批3 `895de55` 插件/MCP/宠物），指定 17 项全过。
- 全量 ui 复跑 14 失败，均为基线类（pet×2、PTY×4、review×2、status、
  subagent、todo×3、协作页底色采样）；协作页采样点因表单开关占据右下角
  改采主区空白边距后转绿，剩余 13，与 main 基线持平（PTY 比基线多 1、
  协作页比基线少 1）。未合并 main，等 Windows 真机实测。

## 迁移审计批 A 小修（2026-12-28）

对照官方迁移指南（mygo.run/zh/docs/ui/migration）审计后的四项小修：

- **ada_mobile `mygo vet` 6 条清零**：分组计数/caps Tab 计数与副标题
  改绑定或 `DynamicOn` 按指针重建；工具图片追加走 `Dynamic` 补缩略图；
  最终报告/汇报投影按身份 `DynamicOn`，迟到事件补展示。均为真问题
  （保留式主体只跑一次，`Show` 条件不变时主体不重跑），无一靠 Peek 掩盖。
- **BMP/WebP 真解码**：`DecodeBitmap` 只认 PNG/JPEG/GIF；ada_chat mui 层、
  ada_t 内联图、ada_mobile 工具图导入 `golang.org/x/image/{bmp,webp}`
  注册解码器。ada_chat 发送白名单与选图/粘贴扩展名补 webp，与解码能力
  对齐；fs-local 补 `.bmp` MIME。img-helper 仍只认 png/jpeg/gif 并明示
  报错（非静默占位），未扩。
- **Toast 过期真移除**：条目带过期时刻，`After(TTL)` 唤醒帧时在
  `Toasts()`/每帧清理中真移除（此前只唤醒不移除）。已知简化清单删此项。
- **Focus 防抢守卫**：mui 对账层对 `Focus()`/`AutoFocus()` 做上升沿
  守卫——每帧重调只给一次焦点，不抢用户移走的焦点，隔帧再调才是新
  请求；`finish` 的 Effect 只透传本次挂载第一次 AutoFocus（beta
  AutoFocus 每次调用都排队聚焦，props 每帧换新会每帧抢）。

## 迁移审计批 B 浮层收敛官方（2026-12-28）

对照官方迁移指南与 context-menu 文档，把锚定浮层从手工几何收敛到
原生 `ui.PopoverBase` + `ui.Placement{Side, Align, Offset,
EdgeMargin, MatchWidth, SwallowOutside}`（beta.16 模块源码核对，
非照文档猜）：

- **删手工定位**：`mui.PlaceAnchored`/`AnchoredOverlay`/
  `AnchoredOptions`（全窗遮罩 + 每帧按锚点上一帧边界重算）整删，
  不留双实现；`onevra.SelectParts.ExpectItems` 预估高判定与未用
  的 `lobe/overlay.DropdownMenu` 一并整删。mui 新
  `Popover(c, anchor, open, place, onClose, build)` 描述式 API
  内部挂原生 layer：翻转/夹边/跟随锚点与滚动/点外与 Esc 关闭/
  焦点回锚点全归 mygo，面板外观仍由页面主题令牌自绘
  （`PopoverBase` 无外观版，与主页面一致）。
- **下拉**（onevra 与 lobe/field 两处 Select）：`MatchWidth`
  同宽贴触发器下方、`SwallowOutside` 点外吞掉不穿透弹窗；
  用户菜单 `SideTop` 优先上方。右键/菜单按钮此前已是
  `PopoverMenus` 自绘（原生 Menu/ContextMenu），本批只回归。
- **官方覆盖不了的边角**：`MatchWidth` 与面板 `MinWidth` 互斥
  （同宽时宽度被锚点定死），选同宽，窄触发器面板随之变窄但仍
  夹窗；Dialog/Toast/抽屉/窄轨搜索/composer 浮动层不是锚定
  popover，未在本批收敛（原生 Dialog/Toast 另批评估）。
- **状态隔离**：下拉开合包级表改按 Context+元素 key 索引，
  常驻描述后跨窗口/测试串状态会直接显形。
- 验证：mui 原生浮层测试（锚定/翻转/夹边/Esc/点外/toggle）、
  onevra 锚定三测、ui 批 B 宽/窄截图回归（思考等级下拉/用户
  菜单/右键/菜单按钮）；`mygo vet` ada_chat 8 条为对账层既有
  （本批零新增）。

## 迁移审计批 C mui 减负（2026-12-28）

对账层此前每帧全树描述+全量下发、任意节点悬停都 bump 全帧、
List 去虚拟化全量描述。本批三项减负，量化场景在
`ada_chat/internal/mui/batch_c_test.go`（计数器 + 基准，同场景
改前/改后）：

- **props 等值跳过**：`reconcile` 比渲染相关字段（样式 attrs/
  文本/标签/禁用/角色/浮层开合等，绑定指针取帧快照比值，
  回调闭包不比、经 `nodeState.latest` 读本帧的），等值不
  `props.Set`，retained 样式/标签/Effect 绑定不重跑。
  PTY 关闭确认一度晚一帧落地（异步 pty.close 回调与假时钟
  帧节奏），产品行为无恙，测试改等异步完成再断言。200 行流式帧
  （604 节点、仅末行正文变）：props 下发 604→1，帧成本
  4.08ms→0.62~0.69ms（无头基准，含布局绘制）。
- **hover 减 bump**：只有查过 `Hovered()`/`Pressed()` 的节点
  悬停/按下变化才 bump 全帧；没查过的节点外观不依赖悬停态，
  状态照记。指针扫过 10 行未查询行：描述重跑 20→0。
  未迁 `style.Hover` 状态样式：现有 Hovered 查询多与
  disabled/selected 条件组合，逐处改状态样式收益小于全局
  减 bump 且易改观感；查过的节点仍走原路径，观感不变。
- **List 上限分页**（选分页不选虚拟化）：消息行变高 markdown，
  虚拟化需估高+滚动锚定，会打 FollowEnd/文本选择/消息级
  插件槽位；分页只描述尾部 300 行窗口，更早经顶部
  「显示更早的消息（还有 N 条）」逐页展开，尾行恒在场。
  1000 行列表帧：描述行 1000→300、节点 4003→1205、
  props 下发 4003→0、帧成本 31.8ms→1.13~1.33ms。
  代价：未展开的更早消息不在无障碍树/不可选，展开时滚动
  位置不做锚定补偿（真机待验）；`ListState` 复用跨会话时
  展开量保留（现调用方切会话重置 ListState）。

## 迁移审计批 F 跟版评估与升 beta.17（2026-12-28）

盘点证据（模块代理 + 模块缓存源码 diff，官方 context-menu/i18n
文档核对；无上游 changelog 文件，行为变化以 docs-zh diff 为准）：

- **版本面**：mygo 最新 v1.0.0-beta.17（2026-12-26 发布）；mygoui
  最新仍 v0.6.0（go.mod 锁 mygo beta.14）、mygoicons v0.5.0、
  mygostack v0.6.0、limumygo v0.6.0 均无新版——mygoui 上游未适配
  beta.16/17，本地裁剪 fork（约 3.95 万行、唯一补丁 OnLink 签名）
  不能切回，保留并只升其 go.mod 的 mygo 版本，删除条件不变。
- **API 面**：beta.16→17 上游 419 文件变化，但本仓实际 import 的
  13 个包导出 API 零删除、零签名收窄；唯一签名变化
  `Element.DragAxis(axis)` → `DragAxis(axes...)`（变参放宽，源码
  兼容），新增主题字段 `MenuHighlight`/`MenuHighlightText`
  （style.Palette 20→22 色，零值回退 Accent/AccentText）。
  文档级行为变化均为增补/修复：菜单高亮字段、DragAxis 双轴、
  markdown HTML 锚点、diff 复制操作、对话框宽度随 Spacing 缩放、
  pt-PT 语言等。`production` ldflag 符号 beta.17 仍在，
  mygo 自身 go.mod 依赖未变。
- **MenuHighlight**：桌面 ada_t lobe 令牌主题与移动端品牌主题设
  `MenuHighlight=SurfaceHover`、`MenuHighlightText=Text`，菜单/
  下拉高亮中性化与行悬停同口径（此前 beta.16 无此字段、强调色
  满填）。ada_pack 未设主题，走默认回退（强调色）。
- **编辑菜单标签**：beta.16/17 均走 l10n 按应用语言，英文根因是
  只 `SetLocale("zh-Hans")` 未导入 `locales/zh-Hans` 目录（官方
  i18n 文档：无自有消息目录的应用自行导入）。桌面
  （`ada_chat/internal/ui/locale.go`）、ada_kako、ada_pack、
  ada_mobile（同时补 SetLocale，此前未设）补导入；无头测试实测
  剪切/复制/粘贴/删除/全选，断言收紧为必须中文、英文即失败。
- **结论：小步跟版，已升 beta.17**（五模块 go.mod/go.sum +
  fork go.mod）。验证：纯升版零代码改动五模块 `go build ./...`
  全过；ada_t/ada_pack/ada_kako 全量测试绿，ada_chat
  mui/design/kit/cmd 绿，ada_mobile 1 失败
  （TestP2BubblePercentCapAndFontFloor 字号扫描，beta.16 基线
  同样失败、与本批无关）；ada_chat internal/ui 基线 15 失败
  （HEAD 干净 worktree 实测）→ beta.17 同名单 15，带本批代码
  改动复跑多出 TestPTYConsoleMultipleSessions 一次、单跑 3/3
  通过，属 PTY 异步关闭时序偶发；五模块 `go vet` 净，
  `mygo vet` ada_mobile/ada_t/ada_pack/ada_kako 净、ada_chat
  8 条为对账层既有（与批 B 记录一致）；Windows amd64 交叉编译
  ada_chat/ada_mobile/ada_kako/ada_pack/ada_t 全过。
- **回滚**：单提交 `git revert` 即可（无数据格式变化，旧二进制
  可直接换回）；风险面是上游 419 文件的行为修复在真机窗口/
  IME/菜单高亮观感/移动端手势上的未验证差异，先合并慢慢测。

## 迁移审计批 D 真保留式试点（2026-12-28）

选插件列表页（列表+等级筛选胶囊+三态覆盖+行内展开/consent 确认，
复杂度中等且典型）按官方迁移指南真保留式重写，绕开 mui 即时模拟；
旧 mui 视图函数整删（460 行），数据/动作层不动。配方全文见
`docs/mygo-retained-rewrite-recipe.md`，批 E 逐页照此推进。

- **共存形态**：`mui.Custom` 既有 retained 挂点（build 只跑一次）；
  mui 每帧把宿主数据折算成不可变快照推桥信号，DeepEqual 等值跳过；
  动作 OnClick 回调宿主原有方法 + Invalidate 单向回流；主题令牌
  走桥信号 + `s.Dynamic` 绑定（不用 Palette 近似，皮肤精确跟随）；
  行表扁平化进 `ui.For` 按插件 id 复用，筛选胶囊同法。
- **量化**：整窗一帧（列表页打开、无变化，5 行）基线 worktree
  560 µs/2425 allocs → 177 µs/977 allocs（-68%）；视图 builds=1，
  等值帧子树零重跑，筛选切换行零重建。代价：视图代码 460→957 行
  （s 属性啰嗦 + kit 组件无 retained 件自绘 + 桥/快照固定成本），
  批 E 前先补 kit retained 件可收窄。
- **验证**：既有插件列表/consent/等级测试零改动全绿；新增计数器
  守卫 + 宽/窄/深色截图（深色抓到 BgSolid 前景令牌反转 bug 并修）；
  `mygo vet` ada_chat 8 条对账层既有、该页零发现。未验证：真机
  窗口滚动/悬停手感、58 行真实规模帧成本、consent 真实记录交互。
