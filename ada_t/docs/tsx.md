# 受限 TSX 组件（路线 A）

`ada_t` 的组件源码是标准 `.tsx`。编译层只把 **`export const template` 里的静态 JSX 外观**降级为原有
RenderPlan，响应式、setup、事件动作、样式令牌、i18n、HMR 与原生后端全部复用。它不是 React：
没有 `react`/`react-dom`、没有 npm/Node、没有虚拟 DOM 或 hooks，也不在 setup 里执行 JSX。

> 旧的 `.aui` 格式已移除：`CompileFiles` 拒绝 `.aui` 入口，`CompileDir` 只识别 `.tsx` 组件并忽略
> 其它旧文件，原 `sfc` 切块器与 HTML 模板词法器已删除。预编译产物（`ui.manifest.json`）格式未变，
> 但新编译的组件模块名是 `<文件名>.tsx.js`。

## 1. 组件文件形状

```tsx
import { reactive, computed } from 'ada:surface'
import Child from './Child'

export default {
  name: 'Counter',
  components: { Child },
  setup(props, ctx) {
    const state = reactive({ n: 0, who: '' })
    const display = computed(() => state.n === 0 ? ctx.t('zero') : String(state.n))
    function inc() { state.n++ }
    return { state, display, inc }
  },
}

export const template = (
  <Column fill center gap="12">
    <Text font-size="40" bold>{display}</Text>
    <PrimaryButton a-on:click={inc}>Increment</PrimaryButton>
    <TextInput a-model={state.who} placeholder="Ada" />
    <Text a-if={state.who !== ''}>你好, {state.who}!</Text>
    <Row a-for="log, i in state.log" a-key={log} gap="4">
      <Text color="gray">{i}: {log}</Text>
    </Row>
    <Child count={state.n} label="固定值" a-on:pick={inc} />
  </Column>
)

export const style = `
.hero { font-size: 44; bold: true; color: #2f6fed; }
`

export const i18n = {
  "zh-CN": { "zero": "零", "hello": "你好 {0}" }
}
```

契约：

- 一个目录 = 一个组件包；目录顶层每个 `.tsx` 都是一个组件，工具模块用 `.ts`/`.js`。
- `export const template = (JSX)` 必需；只允许一个根控件/组件，不支持 `<>…</>` 片段。
- `export default { name, setup, components }` 可选；`name` 缺省为文件名（去掉 `.tsx`），须是合法标识符。
  纯外观组件可省略 default，编译层生成 `export default { name }` 占位模块。
- `export const style` 可选，值是模板字符串或普通字符串字面量；只允许 `.class { 属性: 值 }`，无
  `@` 规则、级联、伪类、媒体查询或 `url()`。不支持 `${}` 插值。
- `export const i18n` 可选，必须是 JSON 对象字面量（locale → key → 文案）。
- 三个外观声明必须直接写成 `export const <name> = 字面量`，不能带类型注解/解构；其余 TypeScript 原样
  交给 esbuild（LoaderTSX，目标 ES2022 ESM）。建议把 `template` 放在 setup 之后或之前均可。
- 外观元数据在进 esbuild 前被等长空白剥离：行号、列号与源码一致，且只改 `template/style/i18n`
  时剥离后的脚本字节不变（HMR data-only，保留实例与组件内部状态）。改 setup/default 等其余代码则
  重跑该组件 setup。
- `.tsx` 源码本身可被标准 TSX 解析器读取（如 esbuild `LoaderTSX`），但 JSX 引用的绑定是模板作用域名字，
  `ada_t` 不做 TypeScript 类型检查；运行前只经受限表达式编译器校验。

## 2. 静态 JSX 外观到 RenderPlan

### 2.1 元素与文本

- 标签词表仍是 `templatec.nativeTags`：`Column`/`Row`/`Scroll`/`Split`/`Popover`/`Modal`、`Text`/`Icon`/`Image`、
  `Button`/`PrimaryButton`、`TextInput`/`NumberInput`/`Slider`/`Stepper`/`Switch`/`Checkbox`/
  `Segmented`/`Tabs`/`Table`/`Rating`/`AlertDialog`/`Progress`/`Spacer`/`Divider`。大写且不在词表中的标签
  是包内组件（须在 default 的 `components` 注册，导入路径可用 `./Child`，解析到 `Child.tsx.js`）。
- 容器内裸文本自动包 `<Text>`；标签文本按 JSX 规则清理缩进/空行，多行文本之间用单个空格连接。
- 静态文本/静态属性里的 HTML 实体在编译期解码一次（`&amp;` `&lt;` `&gt;` `&quot;` `&apos;` `&nbsp;`
  与数字实体）；`{'&amp;'}` 是字符串表达式，值就是 `&amp;`。
- `{expr}` 子节点是文本插值；相邻文本/插值与 `<Text>` 合并为 `parts`，裸文本自动包 `Text`。
- `{/* … */}` 是 JSX 注释，不产生节点；`template` 外层括号前允许普通 `/* … */` JS 块注释。
- 不支持片段、spread、任意函数调用生成元素、JSX 条件/循环、`ref`、hooks、子 render prop 或 DOM 标签。

### 2.2 属性与 Ada 指令

| JSX 写法 | 降级/语义 |
|---|---|
| `gap="8"`、`bold`、`fill` | 静态属性（布尔开关、数字/字符串归一化；非法颜色编译期拒绝） |
| `color={expr}`、`gap={state.gap}` | 控件 → `a-bind:color` / `a-bind:gap`（动态属性）；组件 → `a-prop:name` |
| `a-bind:color={expr}` | 显式动态属性，须在控件属性白名单内 |
| `a-if={cond}` / `a-else-if={cond}` / `a-else` | 条件链，兄弟必须相邻并归一为单个 `if` 节点；根不能带分支/循环 |
| `a-for="item, i in list"` + `a-key={item.id}` | 列表归一为 `for` 节点；`a-for` 是字符串迷你语法，缺 `a-key` 告警 |
| `a-on:click={inc}` / `a-on:click={pick(item)}` | 事件对象：受限动作 AST，只允许函数路径或一次函数调用；裸名收 `$event` |
| `a-model={state.query}` | 双向绑定，目标只能点路径；控件须支持 model，且不能同时声明被占用的 `a-on:input/change` |
| `a-class:active={state.on}` | 动态 class，配合 `style` 令牌 |
| `a-prop:label={state.label}` 或组件上的 `label={expr}` | 子组件动态 props |
| `a-on:submit={send}` | 仅 `TextInput`；`a-on:action/dismiss` 仅 `AlertDialog` |

显式 `a-*` 属性保留原引号写法也接受（例如 `a-on:click="inc"`、`a-bind:color="theme.fg"`），便于平滑迁移；
推荐统一写 `{表达式}`。普通静态 JSX 属性值必须是字符串，不能写 `color="theme.fg"` 期望求值。`a-*` 指令
值如果写成引号字符串，会按受限表达式/动作源码解析；`a-for` 始终是引号字符串。属性 `class="a b"` 是静态
样式类；动态 class 用 `a-class:name`。组件的静态 prop 用 `label="固定值"`。

`Row` / `Column` 还可以写 `role`、`label`、`description`、`focusable`、`a-bind:selected`、`a-bind:expanded`
这组无障碍属性。只有 `a-on:click` 的布局容器以前在读屏里只是静态文本、Tab 也到不了；补上
`role="button"` + `label="…"` + `focusable` 后，MyGo 会以按钮角色暴露并在 Tab 聚焦后让
Enter/Space 走同一个 click。`selected` 用 `AccessSelected`（读屏状态，不覆盖插件自己的 accent
配色），`expanded` 对应展开/收起状态。支持的 role 值：`button`、`link`、`listitem`、`tab`、
`tablist`、`radio`、`checkbox`、`switch`、`heading`、`region`、`status`、`log`、`group`。

安全与白名单仍在 `templatec` 单点执行：未知标签/属性、事件修饰符、`on*`（如 `onClick`）、`a-html`、
`a-ref`、在原生控件上误用 `a-prop`、在组件上误用绑定等都会报错；JSX 展开属性 `{...x}` 和展开子节点
`{...x}` 直接拒绝。所有表达式仍是 `internal/expr` 的静态 AST：字面量、路径/下标、一元 `!`/`-`、算术、
比较（`==` 严格相等）、`&&`/`||`/`??`、三元、数组、括号、作用域内函数调用与 `$t`；拒绝赋值/自增、
`new`、`this`、`await`、链式调用、对象/箭头函数/模板字符串等任意 JS。事件绑定只接受函数路径或调用，
不会把任意 JS 闭包注册成 handler。

## 3. 编译产物与诊断

- 组件脚本虚拟模块名是 `<File>.tsx.js`，注册仍通过 `registerComponent(name, planJSON, styleJSON, i18nJSON, DEF)`；
  RenderPlan JSON 版本仍为 1，不新增 TSX 组件类型或运行时分支。
- `ui.manifest.json` 的 `component.module` 变为 `<File>.tsx.js`；落盘文件仍是 `<Name>.module.js`，
  manifest 格式/摘要算法不变。预编译装载 `ParseBuilt` 不读源码，仍可加载现有格式产物。
- 诊断带真实 TSX 源文件行列，不显示虚拟模块名：
  - `EUISTRUCT`：缺少 `export const template`、重复外观声明、多根/片段等结构问题；
  - `EUITEMPLATE`：JSX 语法、未知标签/属性、非法指令值、样式/文案字面量形状；
  - `EUIEXPR`：插值/绑定/事件/分支表达式被受限表达式 parser 拒绝；
  - `EUISECURITY`：`on*`、`a-html`、`a-ref` 等；
  - `EUISTYLE`：样式令牌错误（`export const style` 模板字符串的行号映射到原文件）；
  - esbuild TS 语法错误仍显示 `ESBUILD` 与原 TSX 行列；`EUIIMPORT`/`EUIARTIFACT` 语义不变。

## 4. 与旧 `.aui` 的对应关系

| 旧写法 | TSX 写法 |
|---|---|
| `<meta>{ "name": "X" }</meta>` | default export 的 `name: 'X'`（或文件名 `X.tsx`）；纯外观组件用文件名 |
| `<template>…</template>` | `export const template = (…JSX…)` |
| `<style scoped>.x { … }</style>` | `export const style` 模板字符串，内容为 `.x { … }`（测试夹具可用普通字符串字面量） |
| `<i18n>{…}</i18n>` | `export const i18n = {…}` |
| `<script lang="ts">…</script>` | 其余 TypeScript 原样（含 import 与 `export default`） |
| `{{ expr }}` | `{expr}` |
| `a-if="expr"` / `a-bind:x="expr"` 等 | `a-if={expr}` / `a-bind:x={expr}`（或控件普通 `x={expr}`） |
| `<!-- 注释 -->` | 根内 `{/* 注释 */}`；根外括号内 `/* 注释 */` |
| `import Child from './Child'` | 不变，解析到 `Child.tsx.js`；标签仍为 `<Child>` |

仓库内 `ada_t`、`ada_chat`、`ada_go` 的组件与测试夹具已全部迁移。旧格式文件不再被扫描或编译。

## 5. 范围与后续

路线 A 有意不提供：React 兼容、函数组件/hooks、基于 JS 的 `render()`、Props/事件任意闭包、通用 JSX 表达式、
Portal/Suspense、CSS 引擎、`.d.ts` 自动生成或 TS 类型检查。若未来要完整函数组件 TSX，应另立路线 B
（新组件运行时/reconciler），而不是在这些限制上悄悄扩大语义。当前 TSX 的全部语义就是本文与
`internal/tsxc`、`internal/templatec`、`internal/expr` 的代码和测试。
