# `.tsx` 组件速查（ada_tsx 真 TSX 作者面）

桌面 UI 插件组件是 `ada_tsx` 运行的真 TSX（`ui.apiVersion: 2`）：完整
TypeScript/JavaScript + JSX，细粒度响应式（信号逐属性绑定），没有虚拟
DOM、不是 React。一个目录 = 一个组件包；清单 `ui.components` 声明的每个
组件对应 `ui/<组件名>.tsx`，工具模块用相对导入的 `.ts`/`.tsx`。

旧 ada_t 模板语法（`ada:surface`、`export const template`、`a-if`/`a-bind`/
`a-model`/`a-on:`、`ctx.api`/`ctx.theme`/`ctx.on`）**已失效**：`ada check`
与 `ada pack` 会逐项报错并给迁移口径（对照表见文末）。旧 `.aui` 同样不要生成。

## 文件结构

```tsx
import { Column, PrimaryButton, Text, reactive } from "mygo/ui"
import { host, onEvent } from "mygo/go"

export default function HelloCard() {
  const state = reactive({ n: 0 })
  function inc() { state.n++ }
  return (
    <Column class="p-2.5 gap-1.5 bg-panel">
      <Text class="text-[12px] text-fg">{state.n}</Text>
      <PrimaryButton onClick={inc}>加一</PrimaryButton>
    </Column>
  )
}
```

- 组件 = **default export 函数组件**，直接 `return` JSX；函数体就是 setup，
  只在挂载时跑一次，之后靠信号/响应式逐属性更新（不要指望重跑函数体）。
- 元素与原语从 `"mygo/ui"` 导入，宿主面从 `"mygo/go"` 导入，能力面
  （toast/shortcut/clipboard 等）从 `"mygo/app"` 或 `"mygo/ui"` 导入。
- 裸 import 只许 `mygo/ui`、`mygo/go`、`mygo/app` 与相对路径；没有
  npm/Node/DOM。相对导入的模块一并编进 bundle，路径不能越出 ui 目录。
- 类型声明在 `ui/ada-plugin.d.ts`（scaffold 生成骨架版，`ada pack -types`
  生成全集）：元素 props、`host.dispatch` 方法联合类型（来自
  `ui.capabilities`）都在里面，写错方法名编辑器先报错。

## 响应式

| 原语 | 用法 |
|---|---|
| `reactive(obj)` | 对象属性读写自动跟踪；嵌套普通对象懒包装。**数组不包装**：`state.items.push(x)` 不触发更新，须 `state.items = [...state.items, x]` 整体重赋值 |
| `createSignal(v)` | `const [get, set] = createSignal(0)`；读 `get()`，写 `set(x)` 或 `set(prev => prev + 1)` |
| `computed(fn)` / `createMemo(fn)` | 派生值，依赖变化才重算 |
| `createEffect(fn)` | 依赖变化重跑（副作用）；`watch(source, cb)` 只在变化时回调（不触发初值） |
| `onMount(fn)` / `onUnmount(fn)` / `onCleanup(fn)` | 挂载后一次 / 卸载清理（退订、关定时器） |
| `batch(fn)` / `untrack(fn)` | 合并多次写 / 读信号不建依赖 |

JSX 里动态表达式自动变成 getter：`style={{ color: theme().fg }}`、
`{state.title}`、`when={state.open}` 都会随依赖变化更新，不用手动订阅。
状态只放组件函数内的 reactive/signal，**不要模块级变量**（多实例串话）。

## 条件与列表

```tsx
<Show when={state.items.length > 0} fallback={<Text>暂无</Text>}>
  <Column style={{ gap: 4 }}>
    <For each={state.items} key={(i) => i.id}>
      {(i, index) => <Row><Text>{index()}: {i.name}</Text></Row>}
    </For>
  </Column>
</Show>
```

- `Show when` 为假时卸载子树（状态重置）；只想隐藏保留状态用
  `style={{ display: ... }}` 或条件样式，不要靠 Show。
- `For each` 按 `key` 复用实例；key 必须稳定唯一（用 id，不要用下标
  除非列表只追加）。子组件就是普通函数组件，props 直接传：
  `<Child label={state.x} onPick={(id) => pick(id)} />`，子→父用回调 prop。

## 宿主调用（mygo/go）

```tsx
import { host, hostEvents, onEvent, useSignal } from "mygo/go"

// 异步调用宿主服务:方法名即 ui.capabilities 声明的能力名,
// 未声明被宿主拒绝(Promise reject)。初始状态为空,数据到了再填。
const sessions = await host.dispatch("host.sessions.list", {})
host.dispatch("host.bus.poll", { pluginId: "my-panel", limit: 20 })
  .then((d) => { state.items = d?.messages ?? [] })
  .catch((e) => console.log("拉取失败: " + String(e)))

// 宿主 → 插件事件:名空间 plugin.<插件 id>.<事件>
onEvent("plugin.my-panel.bus.event", () => { void poll() })
// 插件 → 宿主事件:宿主按绑定身份加名空间,作者只写事件名
hostEvents.emit("picked", { id: "x" })

// 主题令牌:JSON 字符串信号,解析后读;样式 getter 里读自动跟踪明暗切换
const [themeRaw] = useSignal("theme")
const theme = () => JSON.parse(themeRaw() || "{}")
```

- `dispatch` 是**异步**的（旧 `ctx.api.call` 同步口径已失效）：不要在
  初始渲染里假设数据已到，先给空状态、`.then` 填数据；并发请求自己
  防乱序（序号或只认最后一次）。
- 能力声明：清单 `ui.capabilities` 逐项声明 `host.<服务>.<方法>`
  （可同域通配 `host.bus.*`）；`ada check` 静态核对 dispatch 字面量
  与声明对齐，运行期宿主逐调用复核。服务全集见 `references/ui-plugin.md`。
- `console.log` 进宿主日志（带插件 id）；`toast(msg)`/`announce(msg)`
  从 `mygo/ui` 导入，按信任等级裁剪，未授权时静默无效。

## 元素词表（mygo/ui）

- 布局：`Column` `Row` `Box` `ZStack` `ScrollView`（`followEnd` 跟随
  底部、`scrollKey` 保留滚动位置）`Split`（两子节点，`size` 首窗格
  宽度两向）`Spacer` `Divider` `Sidebar`/`SidebarSection`/`SidebarItem`
  `Toolbar` `Form`/`Field`/`Fieldset` `Accordion`/`AccordionItem`
  `Collapsible` `TabPanels`。
- 文本/图标：`Text`、`Icon`（`name` 为 Lucide 名如 `list-todo`/
  `chevron-down`/`terminal`，未知名字画空不崩）、`Image`（只接受
  `data:image/…;base64` 内联，拒绝文件/网络源）、`Markdown`
  （`text` prop）、`Badge` `Link` `Avatar` `Spinner` `ProgressBar`
  `Meter` `Canvas`（`onDraw`）。
- 按钮：`Button` `PrimaryButton`（子文本或 `label`，`onClick`）。
- 输入（`value` + `onChange` 两向写回）：`TextInput`/`SearchField`
  （`placeholder`/`password`/`multiline`，`onSubmit` 回车；**必须带
  `label="字段名"`** 无障碍名，多字段表单再给可见小标签，不要只靠
  placeholder——填入后消失、读屏无名，`ada check` 会提示；焦点环
  宿主统一 2px 内嵌，不用自绘）、
  `NumberInput`/`Slider`/`StepSlider`/`Stepper`/`Rating`
  （`min`/`max`/`step`）、`Switch`/`Checkbox`/`Toggle`（`checked`）、
  `Radio`/`RadioGroup`、`Segmented`/`Tabs`/`Select`
  （`Segmented`/`Tabs` 两口径：`labels={["甲","乙"]}` + `selected`
  数字下标；或 `options="甲,乙"` 逗号串 + `value` 标签字符串，
  `onChange` 回传同型值）。
- 浮层：`AlertDialog`（`open` 两向、`title`/`message`、`buttons`
  逗号串或数组、`onAction({index, label})`，Esc 关闭报 `index: -1`）、
  `Modal`/`Dialog`（`open` 两向）、`Popover`（两子节点：锚点 + 面板，
  锚点 click 切换开合，`onChange` 通知）、`Overlay`。
- 结构：`Show` `For` `List` `Dynamic` `Fragment`。

通用 prop：`class`/`className`、`style`（见下）、`onClick`/`onHover`/`onPress`/`onKey`/
`onKeyUp`/`onFocus`/`onFocusLeave`/`onScroll`、`tooltip`、`disabled`、
`focusable`、`dragWindow`（拖动窗口）、`role`/`selected`/`checked`/`expanded`
（无障碍语义）、`focusGroup`、`ref`。完整 props 以 `ui/ada-plugin.d.ts` 为准
（`ada pack -types` 生成）。

键盘/无障碍纪律：凡 `onClick` 的行/卡必须同时给 `role`
（`button`/`tab`/`menuitem`/`radio`/`checkbox`/`option` 等）、
`focusable` 与 `label`（无障碍名，纯图标钮尤其），Enter/Space
由框架激活 `onClick`；`selected`/`checked` 只报无障碍状态，
选中外观自己用 class 画。页签/单选/菜单/选项列表的容器给
`role="tablist"|"radiogroup"|"menu"|"listbox"` +
`focusGroup="horizontal"|"vertical"`：整组一个 Tab 停靠点，
方向键/Home/End 移焦点；要自动激活（移焦即选中）在行
`onKey` 里选中目标并返回 `false` 放行移焦。`role` 可写
表达式（如单选/多选切换 `radio`/`checkbox`）。

## 样式与主题（class 类名优先）

样式首选 tailwind 类名字符串 `class="..."`（`className` 别名），与
对象式 `style={{ ... }}` 共存，**class 先、style 后，后者覆盖**：

```tsx
<Column class="gap-2 p-3 rounded-md bg-panel">
  <Row class="gap-1.5 items-center hover:bg-fill-hover">
    <Text class="text-[13px] font-semibold text-fg">标题</Text>
    <Text class="text-[12px] text-muted">说明</Text>
  </Row>
  <Row class={() => state.on ? "p-3 bg-fill-selected" : "p-3 bg-elevated"} />
  <Row style={[cx("p-2 rounded-md", state.on && "bg-fill-selected")]} />
</Column>
```

- 整页（`page.main`）几何与宿主对齐：根容器 `py-4 px-4`（横向
  内边距 16，与宿主页头左缘齐平，不要 px-6）；字阶与宿主同档——
  分区标题 `text-[13px] font-semibold text-fg`、正文 `text-[13px]`、
  说明 `text-[12px] text-muted`，正文不要落在 12px 元信息档。
- 间距 1 = 4px（`p-3`=12、`px-2.5`=10、`gap-2`=8）；非整档用任意值
  `p-[10px]`、`w-[260px]`、`text-[13px]`（字号用任意值精确，字号
  不要小于 12）。圆角宿主上限 6：`rounded-md`=6，更大命名档位自动钳
  到 6，`rounded-full` 除外。**`ada check` 守卫拦截**：任意值
  `rounded-[>6px]`、任意 `shadow` 类与 style `shadow`/`borderRadius>6`
  （零阴影，靠发丝边+底色档位分层）、容器/文本元素 `onClick` 无
  `role`；`text-[<12px]` 与可点行缺 `focusable`/`label` 只提示。
  确需豁免圆角/阴影（如 pet 圆润外观）在文件头注释块或违规行写
  `ada-ui-exempt: <理由>`（文件头豁免全文件，行级只豁免该行；
  字号与 role 不豁免）。hover/选中走中性灰 `bg-fill-hover`/
  `bg-fill-selected`，强调色只绑小信号（开关/未读/运行点/链接字）。
- **语义色**（随皮肤/明暗自动切换，不要硬编码语义色，也不用手读
  theme 令牌）：`bg-panel`/`bg-elevated`/`bg-fill-hover`/
  `bg-fill-selected`/`bg-accent-bg`/`bg-solid`/`bg-disabled-bg`、
  `text-fg`/`text-muted`/`text-tertiary`/`text-accent-ink`/
  `text-solid-text`/`text-disabled-text`/`text-error-text`/
  `text-success-text`/`text-warning-text`、`border-divider`/
  `border-border`/`border-control-border`。原始色阶（`bg-pink-500` 等）
  与任意色（`bg-[#FF00AA]`、`/50` 透明度）也可用，但语义优先。
- 状态变体：`hover:`/`pressed:`/`focus:`/`disabled:`/`checked:`/
  `group-hover:`/`enter:`/`exit:`，如 `hover:bg-fill-hover`；
  `transition duration-200 ease-out` 给状态变化加过渡。
- 配方：`card`（圆角+边框+panel 底）、`row-hover`、`btn`/`btn-ghost`、
  `input`。条件拼接用 `cx("p-3", cond && "bg-fill-selected", { "border": on })`
  （从 `mygo/ui` 导入），或响应式 `class={() => ...}`。
- `hidden` 是占位隐藏（占布局），条件渲染仍用 `Show`；无响应式断点/
  Grid/渐变。写错类名 `ada check` 在打包期报错，运行期非法类名只报
  日志不崩面板。
- 对象式保留给动态数值：`style={{ width: state.w, background: cond ? theme().accent : theme().border }}`，
  驼峰键（`padding`/`gap`/`flexGrow`/`alignItems`/`fontSize`/`color`/
  `borderRadius` 等）；`style="p-3 bg-panel"` 字符串等价于 class。
  主题令牌仍可经 `useSignal("theme")` 读 JSON（动态色/数值时用）。

## 打包与验证

```powershell
# 在 ada_go 目录执行(发行包里用 bin/ada.exe,参数相同)
go run ./cmd/ada check <插件目录>            # 作者面扫描+能力对齐+编译校验
go run ./cmd/ada pack <插件目录> -types      # format 3 产物 + 回写 ui.digest + 生成 d.ts
go run ./cmd/ada pack <插件目录> -key <私钥文件> -key-id <密钥名>  # 打包并签名
go run ./cmd/ada verify <插件目录>           # 只校验产物/摘要/签名
```

源码形态（有 .tsx 无产物）桌面按源码装载，`plugin_activate` + 桌面重扫
即可看；发布包带 format 3 产物（`ui/ui.moebc` + `ui/ui.manifest.json`），
改了 .tsx 重新 `ada pack`，不要手改产物。旧 format 2 产物与旧签名已
失效，须重新打包并重新签名。

## 旧语法迁移对照

| 旧 ada_t | 真 TSX |
|---|---|
| `import { reactive } from 'ada:surface'` | `import { reactive } from "mygo/ui"` |
| `export default { setup(props, ctx) {...} }` + `export const template = (JSX)` | `export default function Comp(props) { ...; return JSX }` |
| `a-if={cond}` | `<Show when={cond}>` |
| `a-for="i in list" a-key={i.id}` | `<For each={list} key={(i) => i.id}>{(i) => ...}</For>` |
| `a-bind:color={theme.fg}` / `color={theme.fg}` | `style={{ color: theme().fg }}` |
| `a-on:click={fn}` / `a-on:submit` / `a-on:change` | `onClick={fn}` / `onSubmit` / `onChange` |
| `a-model={state.query}` | `value={state.query} onChange={(v) => { state.query = v }}` |
| `ctx.api.call('host', 'bus.poll', args)`（同步） | `await host.dispatch("host.bus.poll", args)`（异步） |
| `ctx.on('bus.event', fn)` | `onEvent("plugin.<id>.bus.event", fn)` |
| `ctx.toast(msg)` / `ctx.log(msg)` | `toast(msg)`（mygo/ui）/ `console.log(msg)` |
| `ctx.theme()` | `useSignal("theme")` 解析 JSON，`theme().fg` |
| `padding="10" gap="6" radius="8"` | `style={{ padding: 10, gap: 6, borderRadius: 8 }}` |
| `font-size="12" font-weight="600"` | `style={{ fontSize: 12, fontWeight: 600 }}` |
| `<Scroll>` / `<Progress>` | `<ScrollView>` / `<ProgressBar>` |
