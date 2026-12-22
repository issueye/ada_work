# Ada 组件速查卡

> 面向 `.tsx` 组件作者的速查卡（路线 A 受限 TSX）。完整契约/限制见 [tsx.md](tsx.md)，架构见 [README.md](../README.md)。

## 文件结构

```tsx
export const template = (…单个根元素… )          // 必需：静态 JSX 外观
export default { name: '组件名', setup() {…} }    // 可选：其余 TS 即脚本，name 缺省用文件名
export const style = `.class { 属性: 值 }`        // 可选：样式令牌字符串
export const i18n = { "zh-CN": { key: "文案" } } // 可选：JSON 对象字面量
```

一个目录 = 一个组件包;多组件时入口用 `-entry` 指定或 Options.Entry。
组件名不能与内置控件重名(重名按内置控件处理)。
目录顶层所有 `.tsx` 都视为组件；工具模块用 `.ts`/`.js`。只允许单根；不支持片段、spread、hooks 或任意 JS JSX。

## 模板指令

| 写法 | 含义 |
|---|---|
| `{expr}` | 插值(受限表达式见下，不 eval) |
| `a-if={cond}` / `a-else-if={cond}` / `a-else` | 条件链(必须相邻兄弟) |
| `a-for="item, i in list"` + `a-key={item.id}` | 列表；`a-for` 用引号字符串迷你语法，`a-key` 用表达式；缺 key 仅告警，实例仍按路径复用 |
| `a-on:click={handler}` | 事件：裸名收 `$event` 为第一参 |
| `a-on:click={pick(item)}` | 带参调用（只允许一次调用，不能写箭头函数/任意 JS） |
| `a-on:submit={send}` | TextInput 回车(仅 TextInput) |
| `a-model={state.x}` | 双向绑定(见各控件) |
| `gap={state.gap}` / `a-bind:gap={state.gap}` | 动态属性（控件普通表达式属性自动等价 `a-bind:`） |
| `a-class:active={state.on}` | 动态 class(配样式令牌) |
| `label={expr}`（组件）/ `a-prop:label={expr}` | 子组件动态 props；组件静态 prop 直接写字符串 |

约定:`a-key` 只能与 `a-for` 一起使用;组件标签只接受静态 prop 与 `a-prop:`/`a-on:`（组件上普通 `expr` 属性也降级为动态 prop）
(组件上的 `a-html`/`a-ref`/`on*` 会被拒绝);动态 class 只作用于原生控件。
JSX 注释 `{/* … */}` 不产生节点。显式 `a-*` 属性也可写引号表达式（如 `a-if="state.x"`），但推荐 `{}`。

静态文本与静态属性支持 HTML 实体:`&amp;` `&lt;` `&gt;` `&quot;` `&apos;` `&nbsp;`,
以及数字实体 `&#65;` / `&#x1F600;`;表达式与指令值内不解码。

## 表达式

字面量 · 路径/下标 · `!`/`-` · `+ - * / %` · `==`(严格)· `< > <= >=` · `&&` `||` `??` · 三元 · 数组 · 括号 · 函数调用(作用域内,含零参 `now()`)· `$t(key, ...)`。
ref/computed 在表达式根部自动解包;赋值/`new`/`this`/链式调用禁止。
`a-for` 遍历数组得到元素;遍历对象得到**键名**(与 Vue 的取值语义不同)。
组件标签名 = 子组件编译后的名字(default export `name` 或文件名),不是 import 别名。

## setup 契约

```ts
import { reactive, ref, computed, watch, effect, onMount, onUnmount } from 'ada:surface'

export default {
  name: 'Counter',
  components: { Child },            // 子组件(模板中大写标签)
  setup(props, ctx) {
    const state = reactive({ n: 0 }) // 细粒度响应式
    const double = computed(() => state.n * 2)
    ctx.log(...)                     // 日志
    ctx.t('key', arg)                // i18n(模板里用 $t)
    ctx.api.call('svc', 'method', args)           // 调 Go 服务(同步)
    await ctx.api.callAsync('svc', 'method', args) // 异步(Promise)
    ctx.on('event', fn)              // 订阅 Go 广播(app.Emit)
    ctx.toast('已保存')              // 窗口底部提示
    ctx.emit('change', payload)      // 子 → 父
    ctx.onCleanup(fn)                // 卸载清理
    function inc() { state.n++ }
    return { state, double, inc }    // 模板可见的绑定
  },
}
```

## 控件速查

### 布局
| 控件 | 属性 | 说明 |
|---|---|---|
| `Column` / `Row` | fill / fill-x / fill-y / center / gap / gap-x / gap-y / padding(1/2/4 值) / width / height / min-width / max-width / grow / basis / align / justify / background / hover-background / cursor / opacity / z-index / animate / animate-ease / animate-delay / radius / border / border-color / clip / shadow / shadow-y / shadow-color / shadow2 / shadow2-y / shadow2-color | 容器;仅绑定 `a-on:click` 时参与点击命中 |
| `Scroll` | grow(填满) / max-height(内容不足时按内容高度) / background / radius / border / border-color | 垂直滚动容器 |
| `Spacer` / `Divider` | Spacer 支持 width / height;Divider 支持 color / height | 占位/分隔 |
| `Split` | size(第一面板宽,a-model 双向)/ vertical | 可拖拽分栏;恰好两个子节点 |

`Column` / `Row` 额外支持 `drag-window`（布尔属性）：给它加上后用鼠标按住这块区域可拖动所在原生窗口（由 MyGo `Element.DragWindow()` 提供；内部可点击控件仍优先响应点击）。

`Column` / `Row` 作为可点击容器时还可以写无障碍属性：`role="button"`（也支持 `link`/`listitem`/`tab`/`radio`/`checkbox`/`heading`/`region` 等）、`label="…"`、`description="…"`、`focusable`、`a-bind:selected={state.on}`、`a-bind:expanded={state.open}`。加 `role` + `label` + `focusable` 后，原本只有静态文本的卡片会出现在读屏树里，Tab 可聚焦且 Enter/Space 复用同一个 `a-on:click`；`selected` 用 `AccessSelected` 只告诉读屏（不改你画的配色）。

`Scroll` 额外支持 `scroll-key`（跨帧保存滚动偏移的键）与 `follow-end`（布尔属性）：新内容到来时，若上次停在末尾就自动跟随到最新；用户手动上滚后保留位置，不再强行拉回。

### 文本
| 控件 | 属性 |
|---|---|
| `Text` | 内容(子文本)/ font-size / font-weight / bold / italic / underline / color / hover-color / align(行内对齐 start/center/end)/ padding / grow / single-line / max-lines / line-height / min-width / max-width / basis / animate / animate-ease / animate-delay |
| `Icon` | name(Lucide 名,如 list-todo / chevron-down / check-circle-2 / file-text / search)/ size / font-size / color / hover-color / animate |
| `Markdown` | text(必填 Markdown 源串) / font-size；支持标题、列表、引用、表格、链接、行内代码与围栏代码块；主题颜色跟随窗口 |

### 媒体
| 控件 | 属性 |
|---|---|
| `Image` | src(仅 `data:image/png\|jpeg\|gif\|webp\|bmp;base64,…` 内联图片,不接受文件/网络 URL)/ fit=`contain`(缺省)\|`cover`\|`fill` / label 无障碍文案 / width、height(支持 `"100%"`)、min/max-width/height、grow、basis、radius、padding、align、opacity |

### 按钮
| 控件 | 事件 |
|---|---|
| `Button` / `PrimaryButton` | a-on:click;label = 子文本 |

### 输入(a-model 双向)
| 控件 | 值类型 | 额外属性 | 事件 |
|---|---|---|---|
| `TextInput` | 文本 | placeholder | input、submit(回车) |
| `NumberInput` | 数值 | min / max / step | input |
| `Slider` | 数值 | min / max | input(拖动) |
| `Stepper` | 数值 | min / max / step | input |
| `Switch` / `Checkbox` | 布尔 | label(Checkbox) | change |

### 选择与集合
| 控件 | 值 | 额外属性 | 事件 |
|---|---|---|---|
| `Segmented` | 选中项文本 | options="小,中,大" | change |
| `Tabs` | 选中项文本(配 a-if 切面板) | options="页1,页2" | change |
| `Table` | 选中行下标 | a-bind:rows=行数组 / columns="标题…" / fields="字段…" / follow-end 贴底 | change({value}) |

### 反馈
| 控件/API | 说明 |
|---|---|
| `AlertDialog` | a-model 开关(双向)/ title / message / buttons="取消,确定" / a-on:action({index,label}) / a-on:dismiss |
| `Modal` | a-model 开关(双向)/ width / height;子节点就是弹窗内容(标题、表单都自己画),Esc/点遮罩关闭会写回 open;布局属性同 `Column`(background/radius/padding/gap 等可用来对齐宿主对话框外观);width/height 支持 `"70%"` 百分比;宿主用常驻槽位画它(见 ada_chat 的 `dialog.layer`) |
| `Progress` | value(0..1)/ width |
| `Popover` | **两个子节点**:锚点 + 面板;`a-bind:open`(布尔)/ placement(top/bottom/left/right)/ a-on:change({open});点锚点打开,点外部或 Esc 关闭 |
| `ctx.toast(msg)` | 窗口底部提示(几秒消失) |

### 动画

`animate` 是毫秒数;属性值变化时由 mygo 的 `AnimateTo` / `AnimateColor` 平滑过渡:

| 属性 | 说明 |
|---|---|
| `animate` | 过渡时长(ms);`0`/缺省表示不动画 |
| `animate-ease` | `out`(缺省)/ `in` / `in-out` / `linear` |
| `animate-delay` | 目标变化后的延迟(ms) |
| `transition` | 属性变化 + 出现/消失的过渡(ms);比 `animate` 多支持退出副本 |
| `transition-ease` | `transition` 的缓动,同 `animate-ease` |
| `enter` / `exit` | 出现/离开:默认从透明度 0、上移 4 DIP 进入/离开 |
| `enter-y` / `enter-opacity` / `enter-scale` | 出现起点(覆盖默认) |
| `exit-y` / `exit-opacity` / `exit-scale` | 离开终点(覆盖默认) |

- `transition` 可动画:尺寸、颜色、阴影;`enter`/`exit` 需要父元素在上一帧存在。
- 可动画的属性:`opacity`、`width`/`height`、`background`、`hover-background`、`border-color`、`color`/`hover-color`。
- 颜色/透明度标记为 `NonMotion`:系统要求减少动效时仍然过渡;尺寸类会直接到位。

### 独立变换

容器/文本/图标都支持:

| 属性 | 说明 |
|---|---|
| `x` / `y` | 位移(DIP);有 `animate` 时按目标平滑移动 |
| `scale` / `scale-x` / `scale-y` | 缩放(0.9 = 小 10%);`scale` 两轴一起 |
| `rotate` | 顺时针角度 |
| `blur` | 高斯模糊(DIP);标记为 `NonMotion` |

### 关键帧 / 循环

| 属性 | 说明 |
|---|---|
| `keyframes` | `0%:0;50%:1;100%:0`;时间可写百分比或毫秒绝对值 |
| `keyframes-property` | `opacity`(缺省)/ `blur` / `scale` / `scale-x` / `scale-y` / `rotate` / `x` / `y` / `width` / `height` |
| `keyframes-duration` | 百分比帧的总时长(ms,缺省 1000) |
| `keyframes-repeat` | 额外播放次数;`forever` 无限循环 |
| `keyframes-alternate` | 奇数轮反向播放 |
| `keyframes-run` | 变化时重播(可 `a-bind`) |
| `keyframes-ease` / `keyframes-delay` | 缓动 / 首次延迟 |
| `timeline` | 多轨:`opacity:0>1@0-200;x:-20>0@50-300`(`from>to@start-end`,ms) |
| `timeline-repeat` / `timeline-alternate` / `timeline-run` / `timeline-ease` / `timeline-delay` | 时间线播放参数 |

### 列表 stagger

父容器设置 `stagger="30"`(ms),子项按顺序递增进入/退出延迟;`stagger-from="end"` 反向。
只有声明了 `transition`/`enter`/`exit` 的子项参与;也可用 `transition-delay` / `exit-delay` 单独覆盖。

## 样式(scoped)

只允许 `.class { 属性: 值 }`;属性白名单:font-size / font-weight / bold / italic / underline /
color / hover-color / background / hover-background / gap / padding / width / height / min-width /
max-width / min-height / max-height / basis / radius / border / border-color / clip / cursor /
opacity / z-index / animate / animate-ease / animate-delay / transition / transition-ease / enter / exit /
enter-y / enter-opacity / enter-scale / exit-y / exit-opacity / exit-scale / transition-delay / exit-delay /
x / y / scale / scale-x / scale-y / rotate / blur / keyframes / keyframes-property / keyframes-duration /
keyframes-run / keyframes-repeat / keyframes-alternate / keyframes-ease / keyframes-delay / timeline /
timeline-run / timeline-repeat / timeline-alternate / timeline-ease / timeline-delay / stagger / stagger-from /
shadow / shadow-y / shadow-color / shadow2 / shadow2-y / shadow2-color /
single-line / max-lines / line-height / size / grow。颜色 `#hex` 或有限命名色。
令牌按组件隔离,静态属性优先于 class 令牌。

## i18n

```tsx
export const i18n = { "zh-CN": { "hello": "你好 {0}" } }
```
模板 `{$t('hello', name)}`（或指令绑定 `a-bind:title={$t('...')}`）;脚本 `ctx.t('hello', name)`。
回退:组件 → 应用级(AppI18n)→ key 本身(带告警)。占位 `{0}` `{1}`。

## Go 服务桥

```go
app.Expose("svc", "method", func(a string) (string, error) { ... })  // 注册
app.Emit("event", payload)                                           // 广播(任意 goroutine)
```
```js
ctx.api.call('svc', 'method', x)                  // 同步(阻塞渲染,只做快操作)
await ctx.api.callAsync('svc', 'method', x)       // 异步(独立 goroutine,需自行加锁)
ctx.on('event', fn)                               // 订阅广播
```
参数/返回值走 JSON;Go error → JS 异常/Promise 拒绝。慢任务必须 callAsync。

## 组件协作

```tsx
// 父子组件标签仍按组件名；import Child from './Child' 解析到 Child.tsx.js
<Child a-prop:items={state.list} a-on:pick={onPick} />
<Button a-on:click={pick(item)}>…</Button>
// 子脚本里: ctx.emit('pick', { id: item.id })
```
子实例按渲染路径复用;props 响应式更新;卸载自动清理订阅与清理函数。
`a-key` 不参与实例身份:重排/头部插入会让条目状态跟随下标。

## 常见模式

**页签**:`<Tabs a-model={state.tab} options="A,B" />` + `<Column a-if={state.tab === 'A'}>…`

**列表选中**:`<Table a-model={state.sel} rows={rows} />` + `{rows[sel].name}`

**确认后执行**:`askClear() { state.confirming = true }` → `<AlertDialog a-model={state.confirming} a-on:action={onConfirm} … />`
→ `onConfirm(e) { if (e.index === 1) { … } }`

**异步加载**:`onMount(async () => { state.data = await ctx.api.callAsync(...) })`
(失败包 try/catch,降级显示——服务未就绪时不崩)

## 调试

```sh
adat lint <dir>                  # 编译诊断(EUISTRUCT/EUITEMPLATE/EUIEXPR/EUISTYLE…)
adat render <dir> -entry X       # headless 首帧树
adat inspect <dir> -entry X -live 2s   # headless 持续检查(stats + 树)
ADAT_INSPECT=1 go run <main>     # 运行期周期转储到终端
adat watch <dir> -entry X        # 热重载(模板变状态保留;脚本/依赖变重跑 setup)
```

常见错误:`EUISTRUCT` 结构 · `EUITEMPLATE` 指令/标签/属性 · `EUIEXPR` 表达式 ·
`EUISTYLE` 样式 · `EUISECURITY` on*/a-html · `EUIIMPORT` 裸包名导入 · `EUIARTIFACT` 产物摘要。

## 插件(宿主视角)

```sh
adat plugin show  <dir>            # 查看 plugin.json
adat plugin build <dir> -write     # 编译 + 把 sha256 写回清单
```

```json
// plugin.json
{ "id": "hello", "version": "0.1.0", "entry": "HelloCard",
  "capabilities": ["host.greet"],
  "slots": [{ "slot": "sidebar.item", "component": "HelloSide", "order": 10 }] }
```

```go
// 宿主
app.RegisterSlot(plugin.SlotSidebarItem)
app.ExposeHost("host", "greet", func() string { return "hi" })
info, _ := app.LoadPluginDir("path/to/plugin")
for _, v := range app.SlotViews(plugin.SlotSidebarItem) { b.Draw(c, v.ID) }
app.EmitTo("hello", "ping", nil)         // 宿主 → 插件
app.OnPluginEvent(func(id, ev string, p any) { … }) // 插件 → 宿主(ctx.emitHost)
app.UnloadPlugin("hello")
```

插件内:`ctx.theme()` / `ctx.theme('fg')`(宿主令牌)、`ctx.emitHost('cmd', p)`、
`ctx.pluginId`;`ctx.on` 只订阅 `plugin.<id>.*`;`ctx.api.call('host', 'x')` 需在
`capabilities` 声明 `host.x`,否则抛异常。完整说明见 [plugins.md](plugins.md)。
