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
| ada_chat | v0.10.0 | 179 | 未动（后续批） |
| ada_t | v0.10.0 | 21 | **批 2 已升 beta.16** |
| plugins/ada_kako | v0.10.0 | 1 | 未动（随 ada_chat） |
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
