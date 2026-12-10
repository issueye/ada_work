# `.aui` 组件速查

## 1. 文件结构

```aui
<meta>    { "name": "组件名" }                可选(缺省用文件名)
<template>  模板(单根元素)                    必需
<script lang="ts">  export default { setup }  可选
<style scoped>  .class { 属性: 值 }           可选
<i18n>    { "zh-CN": { key: "文案" } }        可选
```

组件名不能与内置控件重名(重名按内置控件处理)。一个目录 = 一个组件包,多组件时用 `ui.entry` 指定入口。

## 2. 模板指令

| 写法 | 含义 |
|---|---|
| `{{ expr }}` | 插值(转义) |
| `a-if` / `a-else-if` / `a-else` | 条件链(必须相邻兄弟) |
| `a-for="item, i in list"` + `a-key="item.id"` | 列表(`a-key` 只能与 `a-for` 一起用) |
| `a-on:click="handler"` | 事件(裸名收 `$event` 为第一参) |
| `a-on:click="pick(item)"` | 带参调用 |
| `a-on:submit="send"` | 回车(仅 `TextInput`) |
| `a-model="state.x"` | 双向绑定 |
| `a-bind:gap="state.gap"` | 动态属性 |
| `a-class:active="state.on"` | 动态 class(只作用于原生控件) |
| `a-prop:label="state.label"` | 子组件 props |

组件标签只接受静态 prop 与 `a-prop:` / `a-on:`(`a-html`、`a-ref`、`on*` 会被拒绝)。

## 3. 表达式

字面量 · 路径/下标 · `!` `-` · `+ - * / %` · `==`(严格)· 比较 · `&&` `||` `??` · 三元 ·
数组 · 括号 · 函数调用(作用域内,含零参 `now()`)· `$t(key, ...)`。

**禁止**:赋值、`new`、`this`、链式调用。ref/computed 在表达式根部自动解包。
`a-for` 遍历数组得到元素;遍历对象得到**键名**(与 Vue 不同)。

## 4. setup 契约

```ts
import { reactive, ref, computed, watch, effect, onMount, onUnmount } from 'ada:surface'

export default {
  name: 'Counter',
  components: { Child },              // 子组件(模板里用大写标签)
  setup(props, ctx) {
    const state = reactive({ n: 0 })
    const double = computed(() => state.n * 2)
    ctx.log(...)                       // 日志
    ctx.t('key', arg)                  // i18n(模板用 $t)
    ctx.api.call('svc', 'method', args)          // 调 Go 服务(同步,阻塞渲染)
    await ctx.api.callAsync('svc', 'method', a)  // 异步(Promise,独立 goroutine)
    ctx.on('event', fn)                // 订阅宿主广播
    ctx.emitHost('page.open')          // 派生到宿主的事件(page/drawer 开合等)
    ctx.toast('已保存')                // 窗口底部提示
    ctx.emit('change', payload)        // 子 → 父
    ctx.onCleanup(fn)                  // 卸载清理
    function inc() { state.n++ }
    return { state, double, inc }      // 模板可见的绑定
  },
}
```

- `ctx.theme()` / `ctx.theme('fg')`:宿主令牌(见 `references/ui-plugin.md` §5);
- `ctx.pluginId`:当前插件 id;
- 慢任务必须 `callAsync`;`call` 会阻塞渲染。

## 5. 控件

### 布局

| 控件 | 关键属性 |
|---|---|
| `Column` / `Row` | fill / fill-x / fill-y / center / gap / gap-x / gap-y / padding(1/2/4 值) / width / height / min-width / max-width / grow / basis / align / justify / background / hover-background / cursor / opacity / z-index / radius / border / border-color / clip / shadow |
| `Scroll` | grow(填满) / max-height(不足时按内容) / background / radius / border |
| `Spacer` / `Divider` | Spacer 宽高;Divider `color` / `height` |
| `Split` | `size`(第一面板宽,a-model 双向) / `vertical`;恰好两个子节点 |

容器**只在绑定了 `a-on:click` 时**才参与点击命中。

### 文本与图标

| 控件 | 关键属性 |
|---|---|
| `Text` | 内容(子文本) / font-size / font-weight / bold / italic / underline / color / hover-color / align / padding / grow / single-line / max-lines / line-height / max-width |
| `Icon` | name(Lucide 名,如 `list-todo` / `chevron-down` / `check-circle-2` / `file-text` / `search`) / size / font-size / color |

### 按钮、输入、集合

| 控件 | 值与事件 | 额外属性 |
|---|---|---|
| `Button` / `PrimaryButton` | `a-on:click`;label = 子文本 | —— |
| `TextInput` | 文本;`input`、`submit`(回车) | placeholder |
| `NumberInput` | 数值;`input` | min / max / step |
| `Slider` / `Stepper` | 数值;`input` | min / max / step |
| `Switch` / `Checkbox` | 布尔;`change` | Checkbox 有 `label` |
| `Segmented` / `Tabs` | 选中项文本;`change` | `options="小,中,大"` |
| `Table` | 选中行下标;`change({value})` | `a-bind:rows` / `columns="标题…"` / `fields="字段…"` / `follow-end` |

### 反馈

| 控件 / API | 用法 |
|---|---|
| `AlertDialog` | `a-model` 开关(双向) / `title` / `message` / `buttons="取消,确定"` / `a-on:action({index,label})` |
| `Modal` | `a-model` 开关(双向) / `width` / `height`;子节点即内容;Esc/点遮罩写回 `false` |
| `Progress` | `value`(0..1) / `width` |
| `Popover` | **两个子节点**(锚点 + 面板);`a-bind:open` / `placement` / `a-on:change({open})` |
| `ctx.toast(msg)` | 窗口底部提示 |

## 6. 动画(可选,别滥用)

- `animate="200"`:属性值变化时平滑过渡(`AnimateTo` / `AnimateColor`);
- `animate-ease`:`out`(缺省)/ `in` / `in-out` / `linear`;`animate-delay`;
- `transition` + `enter` / `exit`:属性变化 **+ 出现/消失**的过渡(比 `animate` 多支持退出副本);
- 可动画属性:`opacity`、`width`/`height`、`background`、`border-color`、`color`;
- `x` / `y` / `scale` / `rotate` / `blur`:独立变换;`keyframes` / `timeline`:关键帧与多轨;
- 父容器 `stagger="30"`:子项按顺序递增进入/离开延迟。

系统要求减少动效时,颜色/透明度仍过渡,尺寸类直接到位。

## 7. 样式(scoped)

只允许 `.class { 属性: 值 }`,属性走白名单(font-size / font-weight / color / background /
hover-background / gap / padding / width / height / radius / border / border-color / clip /
cursor / opacity / z-index / animate* / transition* / enter* / exit* / x / y / scale / rotate /
blur / keyframes* / timeline* / stagger* / shadow* / single-line / max-lines / line-height / grow)。

颜色写 `#hex` 或有限命名色。**令牌按组件隔离,静态属性优先于 class 令牌。**

## 8. i18n

```aui
<i18n>{ "zh-CN": { "hello": "你好 {0}" } }</i18n>
```

模板 `{{ $t('hello', name) }}`;脚本 `ctx.t('hello', name)`。
回退顺序:组件 → 应用级 → key 本身(带告警)。占位符 `{0}` `{1}`。

## 9. 组件协作

```aui
<!-- 父 -->
<Child a-prop:items="state.list" a-on:pick="onPick" />
<!-- 子:ctx.emit('pick', { id: item.id }) -->
```

子实例按渲染路径复用,props 响应式更新,卸载自动清理订阅与清理函数。
`a-key` 不参与实例身份:重排或头部插入会让条目状态跟随下标——需要稳定状态时别靠它。

## 10. 调试

```powershell
adat lint <dir>                        # 编译诊断(EUISTRUCT/EUITEMPLATE/EUIEXPR/EUISTYLE…)
adat render <dir> -entry X             # headless 首帧树
adat inspect <dir> -entry X -live 2s   # 持续检查(stats + 树)
adat watch <dir> -entry X              # 热重载(模板变状态保留;脚本变重跑 setup)
```

错误码:`EUISTRUCT` 结构 · `EUITEMPLATE` 指令/标签/属性 · `EUIEXPR` 表达式 ·
`EUISTYLE` 样式 · `EUISECURITY` on*/a-html · `EUIIMPORT` 裸包名导入 · `EUIARTIFACT` 产物摘要不符。
