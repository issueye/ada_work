# `.tsx` 组件速查（ada_t 路线 A）

桌面 UI 插件组件是 `ada_chat` 内嵌 `ada_t` 编译的受限 TSX 文件。一个目录 = 一个组件包；
顶层每个 `.tsx` 都是组件，工具模块用 `.ts`/`.js`。旧 `.aui` 格式已移除，不要生成或引用。

## 文件结构

```tsx
import { reactive, computed, watch } from 'ada:surface'

export default {
  name: 'HelloCard', // 可省，缺省用文件名；只写标识符，不能带点
  setup(props, ctx) {
    const state = reactive({ n: 0 })
    const double = computed(() => state.n * 2)
    function inc() { state.n++ }
    return { state, double, inc }
  },
}

export const template = (
  <Column fill padding="10" gap="6">
    <Text>{double}</Text>
    <PrimaryButton a-on:click={inc}>加一</PrimaryButton>
  </Column>
)

export const style = `
.hero { font-size: 14; bold: true; }
`

export const i18n = { "zh-CN": { "hello": "你好 {0}" } }
```

- `export const template = (JSX)` **必需**：单个根控件/组件，静态受限 JSX，在进 esbuild 前降级为 RenderPlan。
- `export default { name, components, setup }` 可选；其余 TypeScript 就是脚本，支持 TS、imports、async、enum。
- `export const style` 可选：模板字符串或普通字符串，只允许 `.class { 属性: 值 }` 令牌，无 CSS 级联/@规则/url()/`${}`。
- `export const i18n` 可选：JSON 对象字面量（locale → key → 文案）。
- 三个外观声明要直接 `export const 名称 = 字面量`，不能加类型注解或解构。只改这三个声明在 adat watch 开发热载时不会重跑 setup（data-only 保留状态）；桌面重扫换版是卸载重装，不要依赖状态保留（见 `references/ui-plugin.md` §6）。

**不是 React**：没有 JSX 运行时、hooks、虚拟 DOM、npm/Node、DOM 标签、片段、spread 或任意函数组件。
不要在 setup 里写 JSX；不要在模板里写 `.map()`、条件表达式、箭头函数或事件闭包。

## 多文件:子组件与工具模块

`ui/` 顶层每个 `.tsx` 都是组件;工具模块用 `.ts`/`.js`,相对导入:

```tsx
// ui/HelloCard.tsx(入口组件)
import { reactive } from 'ada:surface'
import Child from './Child'          // 子组件:标签用其 name(<Child>)
import { formatCount } from './util' // 工具模块

export default {
  name: 'HelloCard',
  components: { Child },
  setup(props, ctx) {
    const state = reactive({ n: 0 })
    return { state, formatCount }
  },
}
export const template = (
  <Column fill gap="6">
    <Text>{formatCount(state.n)}</Text>
    <Child label="子组件" />
  </Column>
)
```

```ts
// ui/util.ts —— 纯工具模块,不要放状态
export function formatCount(n: number): string { return n + " 项" }
```

- 只允许相对路径与 `ada:surface`/`ada:*` 导入;裸包名、越出插件目录的
  导入报 `EUIIMPORT`。`JSON.parse` 等标准 JS 在 setup 里可用。
- 子组件 props 经模板属性传(`label="固定"` / `label={state.x}`),
  子→父用 `ctx.emit('pick', payload)` + 父模板 `a-on:pick={onPick}`。
- 状态只放 setup 的 reactive/ref,**不要模块级变量**(多实例/重挂载串话)。

## JSX 与 Ada 指令

| 写法 | 含义 |
|---|---|
| `{expr}` | 文本插值（受限表达式 AST，不 eval） |
| `gap={state.gap}` / `a-bind:gap={state.gap}` | 动态属性（控件普通表达式自动降级 `a-bind:`） |
| `color="gray"` / `bold` | 静态属性/布尔开关，走控件属性白名单 |
| `a-if={cond}` / `a-else-if={cond}` / `a-else` | 条件链，必须相邻兄弟；根元素不能带分支/循环 |
| `a-for="item, i in list"` + `a-key={item.id}` | 列表；`a-for` 是引号字符串迷你语法，缺 key 告警，实例按路径复用 |
| `a-on:click={handler}` / `a-on:click={pick(item)}` | 事件动作 AST：只允许函数路径或一次调用；裸名首参 `$event` |
| `a-on:submit={send}` | 仅 `TextInput` 回车 |
| `a-model={state.query}` | 双向绑定；目标只能点路径，不能与占用的 `a-on:input/change` 冲突 |
| `a-class:active={state.on}` | 动态 class，配合 style 令牌 |
| `label={expr}`（组件）/ `a-prop:label={expr}` | 子组件动态 props；静态 prop 写 `label="固定值"` |

显式 `a-*` 属性值写 `{expr}` 或引号表达式源码都可以；推荐统一 `{}`。JSX 静态属性 `color="theme.fg"` 是字符串，
不会求值；动态颜色写 `color={theme.fg}` 或 `a-bind:color={theme.fg}`。`a-for` 始终写引号字符串。
`{/* 注释 */}` 不产生节点。静态文本/属性支持 HTML 实体（`&amp;` 等）。`{'&amp;'}` 保持字面源码。

白名单/安全规则与旧模板共用：`onClick`/`on*`、`a-html`、`a-ref`、未知标签/属性、事件修饰符、
原生控件上的 `a-prop` 等一律在编译期拒绝；`{...props}` 展开不支持。

## 受限表达式

字面量 · 路径/下标 · `!`/`-` · `+ - * / %` · 比较（`==` 为严格相等）· `&&` `||` `??` · 三元 · 数组 · 括号 ·
作用域内函数调用（含零参）· `$t(key, ...)`。根 ref/computed 自动解包。
禁止赋值/自增、`new`、`this`、`await`、箭头函数、对象字面量、模板字符串、链式调用、任意全局。
`a-for` 遍历数组给元素、遍历对象给键名。`a-key` 目前只做缺失告警，不决定实例身份。

## setup 契约

```ts
import { reactive, ref, computed, watch, effect, onMount, onUnmount } from 'ada:surface'

export default {
  name: 'Counter',
  components: { Child }, // 模板中 <Child>；import Sub from './Child' 时标签用子组件 name（Child）
  setup(props, ctx) {
    const state = reactive({ n: 0 })
    const double = computed(() => state.n * 2)
    ctx.log(...)
    ctx.t('key', arg)                 // 模板里 {$t('key', arg)}
    ctx.api.call('svc', 'method', a)   // 同步：只做内存级快操作，慢任务用 callAsync
    await ctx.api.callAsync('svc', 'm', a) // 异步 Promise
    ctx.on('event', fn)               // Go → 组件广播
    ctx.toast('已保存')
    ctx.emit('pick', payload)         // 子 → 父事件
    ctx.onCleanup(fn)
    function inc() { state.n++ }
    return { state, double, inc }     // 模板可见绑定
  },
}
```

`props` 响应式；子实例按渲染路径复用；卸载自动清理订阅/清理函数；`onMount` 在 setup 后立即执行。
异步状态变化会触发重渲染，但慢调用请用 `callAsync` 并在服务内保证并发安全。
`ctx.theme()` 返回实时只读令牌 Proxy，可 `ctx.theme('fg')`；模板绑定 `color={theme.fg}`。
不要硬编码语义色，错误/提示/优先级用 `theme.errorText/warningText/infoText` 等并保留可访问 fallback。

## 控件词表

- 布局：`Column` `Row` `Scroll` `Split(size)` `Popover(open/placement)` `Modal(open/width)` `Spacer` `Divider`。
- 文本/图标：`Text`（font-size/font-weight/bold/italic/underline/color/hover-color/align/width/height/min-width/max-width/grow/basis/padding/single-line/max-lines/line-height/animate…），
  `Icon`（name=Lucide 名 / size / font-size / color / hover-color / animate）。
- 按钮：`Button` `PrimaryButton`（子文本；事件 click）。
- 输入（`a-model`）：`TextInput`(text，placeholder，input/submit)、`NumberInput`/`Slider`/`Stepper`(number，min/max/step，input)、
  `Switch`/`Checkbox`(bool，Checkbox label，change)、`Segmented`/`Tabs`(choice，options="A,B")、
  `Table`(index，rows/columns/fields/follow-end，change)、`Rating`(index，max)、`Split`(number，size)、
  `AlertDialog`(open，title/message/buttons，action/dismiss)、`Modal`(open，width/height，布局属性同 Column，change)。
- 反馈：`Progress`(value 0..1 / width/grow)；`ctx.toast(msg)`。
- 详细属性白名单以仓库 `ada_t/docs/tsx.md` 与 `ada_t/docs/cheatsheet.md` 为准(发行包里没有时以本文件词表为准);新增控件需要改宿主白名单,不能靠模板绕过。
- 动画属性：`animate`(ms)/`animate-ease`/`animate-delay`、`transition`/`transition-ease`/`transition-delay`、
  `enter`/`exit` 及 `*-y`/`*-opacity`/`*-scale`、`x`/`y`/`scale`/`scale-x`/`scale-y`/`rotate`/`blur`、
  `keyframes`/`keyframes-property`/`keyframes-duration`/`keyframes-repeat`/`keyframes-alternate`/`keyframes-run`/`keyframes-ease`/`keyframes-delay`、
  `timeline` 及 repeat/alternate/run/ease/delay、`stagger`/`stagger-from`。颜色用 `#rgb/#rgba/#rrggbb/#rrggbbaa` 或有限命名色。

## 常见模式

```tsx
// 页签
<Tabs a-model={state.tab} options="A,B" fill-x />
<Column a-if={state.tab === 'A'}>…</Column>
<Column a-if={state.tab === 'B'}>…</Column>

// 列表
<Row a-for="item, i in state.items" a-key={item.id} gap="4">
  <Text>{i}: {item.name}</Text>
</Row>

// 父子
<Child items={state.list} a-on:pick={onPick} />
// 子: function pick(item) { ctx.emit('pick', { id: item.id }) }

// 弹窗
<AlertDialog a-model={state.confirming} title="确认?" message="不可恢复" buttons="取消,确定"
             a-on:action={onConfirm} a-on:dismiss={onDismiss} />
```

## 样式 / i18n / 诊断

- `export const style`（模板字符串或普通字符串）：只允许 `.class { 属性: 值 }`；属性白名单与旧版相同——font-size/font-weight/bold/italic/underline/color/hover-color/background/hover-background/gap/padding/width/height/min/max/basis/radius/border/border-color/clip/cursor/opacity/z-index/animate*/transition*/enter*/exit*/x/y/scale*/rotate/blur/keyframes*/timeline*/stagger*/shadow*/single-line/max-lines/line-height/size/grow。令牌按组件隔离，静态属性优先。不要硬编码语义色，字号不要小于 12。
- `export const i18n = { "zh-CN": { "hello": "你好 {0}" } }`；模板 `{$t('hello', name)}`，脚本 `ctx.t`；回退组件→应用级→key（告警）。
- 诊断：`EUISTRUCT` 组件结构/缺 template/根约束；`EUITEMPLATE` JSX/指令/标签/属性；`EUIEXPR` 受限表达式；`EUISTYLE` 样式；`EUISECURITY` on*/a-html；`EUIIMPORT` 裸包名/越界导入；`EUIARTIFACT` 产物摘要。行列指向原 `.tsx`。

## 调试与验证

```powershell
# 在 ada_t 模块目录执行(<插件目录> 相对 ada_t);口径单源见 SKILL §六.3
go run ./cmd/adat lint <插件目录>/ui -entry <入口组件>   # 编译诊断，不落盘;目标是 ui 目录
go run ./cmd/adat render <插件目录>/ui -entry <入口组件> # headless 首帧树(host.* 未注册是预期)
go run ./cmd/adat plugin build <插件目录> -write        # 预编译 + 写 ui.digest
go run ./cmd/adat plugin verify <插件目录>/ui           # 只验产物摘要,不验新旧
```

改了 `.tsx` 必须重新 `plugin build -write`:产物(plan/module/style/i18n +
`ui.manifest.json`)与清单 `ui.digest` 一起写回,不要手改产物文件;
`verify` 通过只说明摘要对得上,不说明产物是最新源码编的。源码形态
(有 .tsx 无产物)桌面可直接装载;发布包默认不带 .tsx,只带产物。

完整契约见仓库 `ada_t/docs/tsx.md` 与 `ada_t/docs/cheatsheet.md`；运行时仍是 Capability 白名单 + 同进程 loop，不是安全沙箱。
