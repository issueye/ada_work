# tool-a2ui-helper — A2UI 声明式界面

> 插件 id `a2ui-helper`（TS），`inject: tools + host`，
> `hostMethods: ["a2ui.render"]`，带 `ui/` 段（`A2uiInline.tsx`
> 由宿主直接内联挂载在发起该轮对话的消息流里，不占 `dialog.layer` 弹窗槽位，
> `ui.capabilities: host.a2ui.pending/action/cancel`）。
> 协议映射、覆盖面与安全口径见 [a2ui.md](a2ui.md)（A2UI v1.0，
> Apache-2.0，只读规范自研）。

## 1. 工具

| 工具 | 参数 | 行为 |
|---|---|---|
| `a2ui_render` | `surfaceId`、`title?`、`components[]`（扁平 id 组件，含 `id=root`）、`dataModel?`、`timeoutSeconds?` | 在主对话该轮助手消息下方内联渲染界面（不弹窗）并等待用户动作；回送 action 名/来源组件/context 与 dataModel 全量快照 |

- 简单提问（单选/多选/自由文本）优先 `ask_user`；A2UI 用于自由布局的
  表单、卡片、列表、页签。
- 组件限 Basic catalog 子集 14 个：Text/Image/Icon/Row/Column/List/
  Card/Tabs/Divider/Button/CheckBox/TextField/ChoicePicker/Slider，
  外加宿主扩展 Chart（见下）。Video/AudioPlayer/Modal/DateTimeInput
  未支持，校验期明示拒绝。
- Chart（宿主扩展，Basic catalog 无图表）：`variant` 限
  bar/line/pie/donut（别名组件 BarChart/LineChart/PieChart/
  DonutChart 等认）；`data` 可为 `[{label,value}]`、数字数组、
  `{labels, series:[{name, data}]}`（`datasets` 别名认）、
  `{甲: 10, 乙: 20}` 对象映射，或 `{"@path": "/stats"}` 绑定
  dataModel（运行时同口径归一）。下发前归一成
  `{labels, series:[{name, values}]}`；数据点 ≤60、系列 ≤6；
  饼/环负数或全零拒绝并明示。`title`、`height`（140–360，默认
  220）、`showLegend`（默认开，图例带数值/占比）、`showValues`
  （默认柱/饼开、折线关）可选。空数据渲染「暂无数据」空态，
  不画 NaN 图形；颜色只用宿主主题令牌（靛蓝+中性灰阶+语义色），
  深色自动跟随。
- 动态值：字面量、`{"@path": "/form/name"}`、
  `{"@call": "required", "args": {"value": {"@path": "/form/name"}}}`。
  `@call` 白名单：required/email/regex（安全子集）/formatString
  （`args.template` 里 `${/path}` 占位）/and/or（`args.values[]`）/
  not（`args.value`），模板内另有 `@index`。
- ChildList：`children: ["id1", "id2"]` 静态，或模板
  `children: {"path": "/items", "componentId": "tpl"}` 逐项展开，
  项内相对 `@path` 指当前项字段（相对路径只读，两向绑定请绑绝对路径）。
- 校验：输入组件带 `"@checks": [{"condition": {...}, "message": "..."}]`，
  错误贴组件下方；任一不过 Button action 不发出。
- 输入组件 `value` 用 `@path` 两向绑定 dataModel；Button
  `action: {name, context?}`，context 动态值点击时求值。
- 模型形态归一：下发前把常见写法归一成规范形态——ChoicePicker
  `options` 可为字符串数组、`[{text|name|label, value?}]`、`choices`/
  `items` 别名或 `{value: label}` 对象，`multiSelect` 等同 `multiple`；
  CheckBox `label` 可为 `{text}` 包装、`checked` 等同 `value` 绑定；
  组件名别名 Checkbox/TextInput/Select 等认。归一不了（空选项、
  value 重复、无 label）以 fail 明示修正口径，不渲染
  undefined/[object Object]。弹窗标题与正文同文案标题 Text 只留一份；
  title 缺失时首个标题 Text 提升为弹窗标题。
- 限额：组件 ≤200、树深 ≤12、载荷 ≤256 KiB；id 唯一、引用存在、无环。
  任一校验不过以 fail 明示原因且不下发，模型可修正后重试。
- 超时默认 300 秒、上限 900 秒，回 `timeout` 状态；用户取消回
  `denied`；无桌面宿主（扩展未声明）回 `denied` 明示，不假装渲染。

## 2. 通道

`ada rpc`（桌面）专用：工具经 `ada:host.invoke("a2ui.render")` 走反向
方法，桌面 hello 扩展名 `a2ui`（仅桌面声明，网关不转发）。桌面侧
pending 真源在 `ada_chat` 的 `app.A2UISurfaces`（参照提问队列）；
`ui/chat_retained.go` 在对应轮次（`BotID` + 助手消息 ID）的气泡下方调用
`plugins.DrawA2UIInlineRetained` 挂载独立的 `A2uiInline` 组件实例（props 传入
该条 surface），机器人模式与 AGENT 模式都会直接显示。动作经 `host.a2ui.action/cancel`
回送后 surface 出队、内联卡自动移除；工具超时/取消时 supervisor 调 `app.ExpireA2UI`
同步清理，轮次结束也会清本轮剩余 pending。身份由会话绑定决定，模型不能伪造归属。

## 3. 示例 surface（报名表单）

```json
{
  "surfaceId": "signup",
  "title": "活动报名",
  "components": [
    {"id": "root", "component": "Column", "children": ["head", "name", "mail", "sub", "pref", "budget", "actions"]},
    {"id": "head", "component": "Text", "variant": "h3", "text": {"@call": "formatString", "args": {"template": "你好，${/form/name}"}}},
    {"id": "name", "component": "TextField", "label": "姓名", "placeholder": "输入姓名",
     "value": {"@path": "/form/name"},
     "@checks": [{"condition": {"@call": "required", "args": {"value": {"@path": "/form/name"}}}, "message": "姓名必填"}]},
    {"id": "mail", "component": "TextField", "label": "邮箱", "placeholder": "you@example.com",
     "value": {"@path": "/form/email"},
     "@checks": [{"condition": {"@call": "email", "args": {"value": {"@path": "/form/email"}}}, "message": "邮箱格式不对"}]},
    {"id": "sub", "component": "CheckBox", "label": "订阅活动通知", "value": {"@path": "/form/subscribe"}},
    {"id": "pref", "component": "ChoicePicker", "label": "偏好时段",
     "options": [{"label": "上午", "value": "am"}, {"label": "下午", "value": "pm"}],
     "value": {"@path": "/form/pref"}},
    {"id": "budget", "component": "Slider", "label": "预算（元）", "min": 0, "max": 500, "step": 10,
     "value": {"@path": "/form/budget"}},
    {"id": "actions", "component": "Row", "children": ["ok", "later"]},
    {"id": "ok", "component": "Button", "text": "提交报名", "primary": true,
     "action": {"name": "submit", "context": {"source": "signup-form"}}},
    {"id": "later", "component": "Button", "text": "稍后再说", "action": {"name": "later"}}
  ],
  "dataModel": {"form": {"name": "", "email": "", "subscribe": false, "pref": "am", "budget": 100}},
  "timeoutSeconds": 300
}
```

用户点「提交报名」后工具结果含 `用户动作: submit`、context 与填好的
dataModel 快照；校验未过时动作不发出、错误贴在对应字段下方。

图表示例（柱状 + 环图，数据可改绑 `@path`）：

```json
{"id": "chart", "component": "Chart", "variant": "bar", "title": "月度报名",
 "data": [{"label": "一月", "value": 12}, {"label": "二月", "value": 18}]}
{"id": "share", "component": "Chart", "variant": "donut", "title": "来源占比",
 "data": {"@path": "/stats/sources"}}
```

## 4. 配置与 preset

无配置项。发布包 `rpcAllow` 含 `a2ui-helper`（只进 rpc 线，
headless agent/workspace 线不启用）；示例 `examples/rpc/rpc.preset.json`
启用并暴露 `a2ui_render` 工具。

## 5. 测试

```powershell
go test ./platform/bridge -run A2UI
go test ./plugins/seam/control -run A2UI
cd ada_chat; go test ./internal/app -run A2UI; go test ./internal/bot -run A2UI
```
