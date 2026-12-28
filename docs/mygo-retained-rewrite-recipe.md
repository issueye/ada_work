# mygo 真保留式逐页重写配方（批 D 试点产出，喂批 E）

试点页：插件列表页（`ada_chat/internal/ui/plugin_list_retained.go`）。
官方依据：https://mygo.run/zh/docs/ui/migration（保留式信号：视图只
运行一次、`ui.Show/For/Dynamic`、信号绑定、`s` 样式属性、`OnClick`）。

## 试点量化（先看值不值得）

| 指标 | mui 即时模拟（基线 ac2a625） | 真保留式（批 D） |
|---|---|---|
| 整窗一帧（列表页打开、无变化，5 行） | 560 µs/op，2425 allocs，636 KB | 177 µs/op，977 allocs，195 KB（**-68%**） |
| 视图函数运行 | 每帧全树描述 | 只运行 1 次（计数器 `builds=1`） |
| 等值帧 | 全树对账（批 C 后 props 等值跳过） | 快照等值跳过，子树零重跑（10 帧 `pushSkips` 累计） |
| 筛选切换 | 整表重描 | 行零重建（`rowBuilds` 不变，For 复用） |
| 视图代码行数 | 460 行（4 文件的视图函数） | 957 行单文件（含桥/快照/自绘按钮标签） |

基准：`BenchmarkPluginListFrame`（`plugin_list_retained_internal_test.go`），
基线在干净 worktree 同一基准实测，中位三轮。剩余 177 µs 是 mui 描述
整窗其余部分 + 每帧快照折算（`pluginRows()` 合并/扫描缓存读）——
逐页重写后 mui 描述面缩小，这部分还会降；快照折算本身是下一杠杆
（见「坑」）。

行数结论要诚实：**保留式写法更长**（约 2 倍）。原因：`s.*` 属性比
链式方法啰嗦、kit/onevra 组件没有 retained 对应件要自绘、桥+快照
是固定成本（约 200 行/页）。收益在帧成本与状态语义（悬停/焦点/滚动
不再靠轮询重描），不在行数。批 E 若先把 kit 组件（Button/Tag/
BackButton/Input/Select/Tabs）做成 retained 件，单页增量会明显收窄。

## 选页标准（批 E 排序用）

优先：整页/整面板、列表+筛选/开关/行内展开、数据来自宿主快照、
无文本输入或输入少、无虚拟滚动依赖。插件列表、记忆页、日志面板、
设置各 pane 属于此类。

后置：对话流（长列表+流式+富文本，虚拟化与行复用语义最复杂）、
composer（IME/粘贴/焦点链）、侧栏（拖拽/右键菜单/模式 switch 与
整窗快捷键耦合）。这些页等 kit retained 件与输入配方成熟后再动。

每页开工前先答三问：①数据入口是不是「宿主状态 → 快照」单向？
②动作是不是已有宿主方法可回调（不新造写路径）？③页内状态哪些要
跨关合保留（归宿主字段）哪些只活在挂载期（归信号）？

## 共存挂载（已验证的固定形态）

```go
// mui 每帧调用的入口:折算快照推桥,再挂 retained 子树
func (u *UI) xxxPageView(c *mui.Context) {
    br := u.xxxBridge()          // 桥挂 UI 字段,跨开合保留信号
    br.muiCtx = c                // 动作上下文每帧刷新,不进快照
    snap := u.xxxSnapshotOf(...) // 纯读折算,全部可 DeepEqual
    if !reflect.DeepEqual(br.snap.Peek(), snap) { br.snap.Set(snap) }
    if !reflect.DeepEqual(br.tk.Peek(), tk) { br.tk.Set(tk) }
    mui.Custom(c, "xxx-retained", func() { br.view(u) }).
        Grow(1).Basis(0).MinWidth(0).MinHeight(0)
}
```

- `mui.Custom` 是既有 retained 挂点（插件槽/markdown 同路）：build
  只在首次挂载跑一次，关页卸载、开页重建。key 固定字符串即可；
  换 key = 整子树重建，只在真需要重置时用。
- 高度链：Custom 盒子必须 `Grow(1).MinHeight(0)`（整页）或明确
  尺寸，否则内部 ScrollView 塌成内容高。retained 根
  `Column().Style(Width(Fill), Height(Fill), Grow(1), MinHeight(0))`。
- 路由不变：仍由 `Root` 的整页标记分发，retained 页只是主区子树。

## 状态归属

| 状态 | 归属 | 理由 |
|---|---|---|
| 宿主数据（App/插件/健康/文件） | 快照信号（桥） | 宿主不是信号源；mui 帧折算推送，单向 |
| 跨关合保留的页内状态（筛选/展开/确认） | 宿主 UI 字段，进快照 | retained 子树关页即卸载，信号随之重生 |
| 挂载期局部状态（悬停、输入草稿、浮层开合） | retained 信号（视图内 `NewSignal`） | 只活在挂载期，重建即重置可接受 |
| 主题令牌 | 令牌信号（桥） | 见主题节 |
| 动作上下文（mui.Context/当前机器人） | 桥普通字段，每帧刷新 | 回调要用，不参与比较 |

动作一律回调宿主原有方法（`togglePlugin` 等），写完靠
`c.Invalidate()` 触发下一帧快照推送。**不要**在 OnClick 里直接改
快照信号再等宿主同步——双写必漂移。异步结果（健康拉取）同理：
宿主字段更新 + Invalidate，快照自然带上。

## 列表写法

- 行项目录进 `ui.For(itemsFunc, keyFunc, rowFunc)`：键用业务 id，
  不用下标/地址（mygo vet 查不稳定键）。未变行元素保留；行项目
  DeepEqual 变了只重建该行。
- **分组先扁平化**：分组头与行同列一个 For（项目带 `Key` 前缀
  区分）。嵌套 For（组→行）会让一行变化重建整组。
- 行项目把该行要读的全部状态折进去（展开态、确认态、槽位开关、
  机器人名…），行函数只读项目，不读快照信号——否则任一快照变化
  都让所有行绑定重跑。
- 筛选/计数胶囊同法：胶囊项目进 For，选中/计数变化只重建对应胶囊。
- 长列表（>200 行）不要裸 For 全量建元素：用 `ui.List`（虚拟化，
  条目+键函数同 For 口径）或分页；批 C 的 List 上限分页口径保留。

## 表单写法（试点未覆盖，按指南口径预置）

- 开关/复选：`ui.Switch(sig, "标签")` / `ui.Checkbox(sig, "标签")`，
  sig 是挂载期信号；初值从快照取，变化经 `ui.Watch` 或 OnClick
  回调宿主方法写回。不要把宿主字段地址当信号用。
- 文本输入：`ui.TextInput(draft).Placeholder(...).OnSubmit(...)`，
  draft 信号；宿主外部改值时用 Watch 把快照值同步进 draft，但
  输入聚焦中不覆盖用户正在打的字（mui input 影子同口径）。
- 下拉/分段：优先胶囊行（For+选中态，试点已验证）或
  `ui.Select`/`SegmentedBase`（Tab/Segment 按创建序，不收索引）；
  浮层深度 ≤1，行内展开优先于弹窗。
- 校验错误进快照字段展示，不在视图主体里读宿主字段拼文案。

## 浮层写法

- 行内展开优先（技术详情/consent 确认都是行内，深度 0）。
- 真浮层用原生件：`ui.Popover(anchor, openSig, func(panel){...},
  ui.Placement{...})`、`ui.Dialog(openSig, ...)`、菜单
  `.ContextMenu(func(m *ui.Menu){...})`。open 是信号，不是 *bool。
- 锚点元素在 retained 子树里直接持有，不再经 mui key 查找。
- Toast 仍走宿主 `feedback.ShowToast(muiCtx, ...)`（全局队列在
  mui 侧），retained 页不自建 toast 层。

## 主题写法

- 不用 `s.Palette` 近似：皮肤包令牌（BgContainer/PrimaryBg/…）
  不在 Palette 里，近似会让 retained 页与主页面脱节（红线：所有
  插件/宿主界面与主页面一致）。
- 桥持令牌信号，样式经 `s.Dynamic(func() s.Attr { tk := br.tk.Get();
  return ... })` 读它；换肤/明暗只重跑样式绑定，不重建元素
  （试点深色截图实证，`builds` 不变）。
- 悬停/按下用状态属性 `s.Hover(...)`/`s.Pressed(...)`，可嵌在
  Dynamic 返回的 `s.Of(...)` 里（试点实测可用）；不要 OnHover
  信号模拟，更不要 Hovered() 轮询。
- 令牌语义逐个核对再用：如 `BgSolid` 明暗反转，前景配
  `BgContainer`；`TextLightSolid` 恒白，深色下白字压浅底
  （试点深色截图抓到，已修）。自绘组件时对照 onevra/kit 原件
  几何与色口径（按钮高 28/圆角 6、标签高 20/字号 11 等）。

## 测试写法

- 计数器守卫：桥带 `builds/pushes/pushSkips/rowBuilds`，测试断言
  视图只建一次、等值帧零重跑、交互只重建受影响行。这是保留式
  是否真生效的证据，不是装饰。
- 既有 Tester 交互测试（按标签点击/HasText）原样可跑：retained
  按钮 Label 即无障碍名，与 mui 时代一致。试点既有插件列表测试
  零改动全绿。
- 截图：`ADA_CHAT_SHOT_DIR` + `shotInternal`，宽/窄/深色三档；
  窄窗看换行不挤叠，深色看令牌反转类问题。
- 基准：整窗一帧 `BenchmarkXxxFrame`，与基线 worktree 同基准
  对比；只报中位与 allocs，不报单次。
- `mygo vet` 该页零发现（ada_chat 全量 8 条为 mui 对账层既有）。

## 坑（指南静默项 + 试点实测）

1. **视图主体只跑一次**：主体里读信号（`.Get()`）只拿到初值。
   读信号只能在绑定（Text/Style 的函数）、Show/For/Dynamic 的
   条件/项目函数、Effect/Watch 里。主体里拼文案用快照字段的
   绑定函数，不要 `fmt.Sprintf` 后当常量传。
2. **Watch/Effect 先读信号**：compute 里先因普通值 return、没读
   任何信号的，之后永不重跑。先读信号再分支。
3. **Bounds 首帧空**：`el.Bounds()/Shown()/Truncated()` 描述上一
   帧，视图主体里是空的；要跟随尺寸读 `el.Size()`（Reader）或
   在处理器/绑定里读。
4. **语言变化重建**：主体里用语言拼的文本（Sprintf/拼接）会在
   语言变化时重建视图，主体自建信号与打开的菜单重置。文案拼装
   放绑定函数里；跨重建状态归宿主字段/桥信号。
5. **For 行项目变化即重建该行**：项目里放指针/时间/map 迭代序
   这类每帧都「变」的东西，行会每帧重建。快照折算要稳定：
   map 拷贝、切片排序、指针指向的值 DeepEqual 可比。
6. **快照折算是每帧成本**：mui 帧仍跑，折算+DeepEqual 是固定
   开销。折算里不读盘（走既有缓存）、不造大 map；行数大时先
   比便宜字段（版本号/计数）再 DeepEqual。
7. **Basis(0)/MinHeight(0) 是未设置**：`s.Px(0)`=零值 Length，
   属性等于没写。高度链靠 Grow+MinHeight 语义时逐项验证截图，
   不要假设链式时代的 Basis(0) 还在生效。
8. **Icon 尺寸**：beta Icon 按 Width/Height 定尺寸，FontSize
   不生效；retained 里两个都写。
9. **并行测试**：信号图进程共享，`t.Parallel` + Tester 要先
   `ui.TakeTurn(t)`。
10. **Draw 不跟踪信号**：自绘 Draw 里用 Peek + Effect 里
    `el.Repaint()`。
11. **背景配色守卫**：`TestHostBackgroundsStayOnAccentAxis` 扫描
    ui 源码，宿主自绘背景禁用中性填充族（FillSecondary 等），
    悬停/标签底走 PrimaryFillQuaternary/PrimaryBg。自绘 kit 对应件
    时 onevra 原件的灰底不能照抄（试点实测被守卫抓到）。

## 每页验收清单（批 E 逐页勾）

- [ ] 数据单向：快照折算纯读、动作回调宿主方法、无双写
- [ ] 状态归属表逐项对过（跨关合状态在宿主字段）
- [ ] 计数器测试：builds=1、等值帧零重跑、交互局部重建
- [ ] 既有该页 Tester 测试零改动或只改造数、全绿
- [ ] 宽/窄/深色截图实证（窄窗不挤叠、深色无反转色 bug）
- [ ] 基准与基线 worktree 对比（帧成本/allocs）
- [ ] `mygo vet` 该页零新增发现；`go vet` 净
- [ ] ui 全包失败名单与基线对比，无新增（既有约 15 个不顺手修）
- [ ] 中文文案、弹窗深度 ≤1、SVG 图标、中性灰阶+单一靛蓝、
      与主页面风格一致（自绘件对照 kit/onevra 原件）
- [ ] 旧 mui 视图函数整删（不留双实现/别名），未用 import 清净
- [ ] 未验证边界明示（真机窗口/IME/拖拽/长列表滚动手感）
