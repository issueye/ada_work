# A2UI v1.0 插件 MVP — 分析与协议映射

> 状态:MVP(批 1–3 落地中)。工具面见 [tool-a2ui-helper.md](tool-a2ui-helper.md)。
> 协议出处:A2UI v1.0 规范 <https://a2ui.org/specification/v1.0-a2ui/>(Apache-2.0)。
> 本实现**只读规范自研**,不搬运上游实现代码;组件/函数名与消息名按规范词表对齐,
> 桌面渲染映射到宿主主题令牌与 mygo 组件。

## 1. 为什么是插件,不进内核

A2UI 是「agent 生成声明式 UI、渲染器呈现、用户动作回送 agent」的协议。
本仓已有同形通道:`ask-helper`(提问表单)证明「工具 → 反向方法 → 桌面 pending
队列 → dialog.layer 插件渲染 → 回答回送工具结果」整链可复用。A2UI 只是把
「固定表单」换成「声明式组件树 + 数据模型」,不需要内核新契约:

- agent 侧:`ada_go/plugins/tool/a2ui-helper`(TS 工具 `a2ui_render` + 校验 +
  `ui/A2uiInline.tsx` 内联渲染器,同一插件双面);
- 通道:反向方法 `a2ui.render`(seam/control 词表 `MethodA2UIRender`,
  hello 登记表扩展名 `a2ui`,仅桌面声明);
- 桌面:`app` 层 A2UI pending 队列(记录 `BotID`/`Turn`),主对话在对应轮次
  消息流内联挂载 `A2uiInline` 组件(`plugins/a2ui.go` 暴露
  `host.a2ui.pending/action/cancel`),动作回送工具结果。
- 内核 contract v1、插件等级、consent 面均不变:新权限面只有清单声明的
  `hostMethods: ["a2ui.render"]` 与 `ui.capabilities: host.a2ui.*`,
  走既有 consent/热重载扩大判定。

与 TSX 插件的关系:TSX 是「插件作者写代码」,A2UI 是「模型运行时生成数据」。
模型产出的是受限声明(白名单组件/函数/限额),不是代码——渲染器不执行
模型给的任何脚本,`@call` 只认白名单纯函数。这也是它与 ask 的分工:
ask 是固定题型(单选/多选/自由文本),A2UI 是自由布局的表单/卡片/列表;
简单提问仍优先 ask_user,不要用 A2UI 模拟一题一答。

## 2. 协议映射表

规范六条 agent→renderer 消息与四条 renderer→agent 消息,在 MVP 里的落点:

| 规范消息 | 方向 | MVP 落点 |
|---|---|---|
| `createSurface` | agent→renderer | `a2ui_render` 入参 `surfaceId/title` + 桌面 pending 入队;内联卡挂载即建面 |
| `updateComponents` | agent→renderer | 入参 `components`(扁平 id 列表)一次下发;MVP 不做增量更新,改面=再调一次工具 |
| `updateDataModel` | agent→renderer | 入参 `dataModel` 一次下发;用户输入两向绑定写回本地模型,action 时整表快照回送 |
| `deleteSurface` | agent→renderer | action/取消/超时/轮次结束即删面(pending 队列出队,内联实例随消息快照更新移除) |
| `callRendererFunction` | agent→renderer | **未覆盖**:MVP 无 agent 主动调渲染器函数的通道 |
| `agentFunctionResponse` | agent→renderer | **未覆盖**:随上一条,无对应请求故无响应 |
| `action` | renderer→agent | Button 点击:`host.a2ui.action` → 反向方法返回 `{outcome:"action", action:{name,sourceComponentId,context}, dataModel}` 作工具结果 |
| `callAgentFunction` | renderer→agent | **未覆盖**:渲染器不反调 agent 函数;`@call` 只跑本地白名单纯函数 |
| `rendererFunctionResponse` | renderer→agent | **未覆盖**:同 callRendererFunction |
| `error` | renderer→agent | 校验失败在工具入参阶段以 fail 明示(不下发);渲染期未知组件占位明示不崩;取消/超时以 denied/timeout 状态回送,不伪造 action |

一次 `a2ui_render` = 一个 surface 的完整生命周期(create+components+dataModel
合并下发,action/cancel/timeout 删面)。这是对规范流式消息的**同步化简**:
工具调用本身就是等待点,与 ask_user 的阻塞语义一致;多 surface 并发、
增量 patch、面内多轮交互不在 MVP 内(见 §6)。

## 3. Basic catalog 覆盖

规范 18 组件,MVP 支持 14,未支持 4 明示拒绝(工具校验期报错并列名,
不静默丢弃):

| 组件 | MVP | 渲染映射(宿主令牌/mygo) |
|---|---|---|
| Text | ✅ | `Text`,variant h1–h5/caption/body 映射字号字重,`text-fg/text-tertiary` |
| Image | ✅ | `Image`(fit contain/cover);url 只透传,不代理下载 |
| Icon | ✅ | `Icon name` 透传 lucide 名;未知图标名占位明示 |
| Video | ❌ | 未覆盖:桌面无视频控件,校验期拒绝 |
| AudioPlayer | ❌ | 未覆盖:同上 |
| Row | ✅ | `Row`,窄窗自动换行堆叠(flex-wrap) |
| Column | ✅ | `Column` |
| List | ✅ | `Column/Row` + ChildList 模板展开 |
| Card | ✅ | 边框+`bg-elevated` 容器,单 child 或 children |
| Tabs | ✅ | `Tabs` 页签条 + 当前页 child |
| Divider | ✅ | `Divider` |
| Modal | ❌ | 未覆盖:A2UI 界面直接内联在主对话中渲染,不再叠弹窗 |
| Button | ✅ | `Button/PrimaryButton`,点击发 action;`@checks` 不过时贴点报错不发 |
| CheckBox | ✅ | `Checkbox`,两向绑定 `@path` |
| TextField | ✅ | `TextInput`,variant shortText/longText/number/obscured,两向绑定 |
| DateTimeInput | ❌ | 未覆盖:桌面无日期时间控件,校验期拒绝(可用 TextField+regex check 替代) |
| ChoicePicker | ✅ | 单选 radio 行/多选 checkbox 行,两向绑定;dropdown 变体按 radio 行渲染并明示 |
| Slider | ✅ | 宿主无原生 Slider:步进按钮 + NumberInput + 进度条组合,两向绑定,明示非拖拽 |
| Chart(宿主扩展) | ✅ | Basic catalog 无图表,宿主扩展组件:bar/line/pie/donut,Canvas 自绘,主题令牌色,图例带数值/占比;data 归一见 tool 文档 |

函数(规范 15 个含 `@index`):MVP 白名单 7 个——`required`、`email`、
`regex`(安全子集,见 §5)、`formatString`、`and`、`or`、`not`;
模板作用域内另支持 `@index`(当前模板项下标)。未覆盖:`length`、
`numeric`、`formatNumber`、`formatCurrency`、`formatDate`、`pluralize`、
`openUrl`(渲染器不替模型开外链;需要时把 URL 放 Text 让用户自行处理)。
未白名单的 `@call` 在校验期拒绝,不降级执行。

## 4. 数据绑定与结构口径

- **扁平 id 组件**:`components` 是数组,每项 `{id, component, ...props}`,
  父子关系靠 id 引用(`children`/`child`/Tabs 的 `child`),不嵌套对象。
  根组件 id 固定 `root`。
- **动态值**:prop 值可以是字面量、`{"@path": "/form/name"}`(数据模型
  JSON Pointer 风格路径,模板内可用相对路径指当前项字段)、
  `{"@call": "formatString", "args": {...}}`。
- **ChildList**:静态 `["id1","id2"]`,或模板
  `{"path": "/items", "componentId": "tpl"}`——对 path 指向的数组逐项
  实例化模板组件,项内 `@path` 相对路径解析到当前项,`@index` 为下标。
- **`@checks`**:输入组件或 Button 可带
  `"@checks": [{"condition": {"@call": ...}, "message": "..."}]`;
  渲染器实时求值,错误贴在组件下方;任一 check 不过时 Button action
  不发出并定位首个错误(贴点,不弹窗)。
- **action**:Button 的 `action: {name, context?}`;context 里的动态值
  点击时求值。回送含 action 名、来源组件 id、context 与 **dataModel
  全量快照**(含用户两向绑定写入),模型据此继续。

## 5. 安全与限额

模型产出按不可信输入处理,校验在 TS 工具侧(下发前)与桌面侧(入队前)
各做一层,任一层拒绝都明示原因:

- 组件白名单(MVP 14 个 + Chart 扩展)与函数白名单(7 个 + `@index`);未知组件/
  函数拒绝,不渲染不执行。
- id 唯一、引用存在(children/child/tabs/模板 componentId)、无环;
  组件数 ≤ 200、树深 ≤ 12、载荷 JSON ≤ 256 KiB、dataModel 深度 ≤ 8。
- `@path` 只认 `[A-Za-z0-9_./-]` 形态,拒绝 `..` 与超长路径;
  两向绑定只写 dataModel,不触达宿主状态。
- `regex` 安全子集:模式 ≤ 200 字符,拒绝反向引用与嵌套量词
  (`(a+)+` 形态,防 ReDoS);求值输入截断 4000 字符。
- Image url 只透传给宿主 Image 组件;不执行脚本、不开外链
  (`openUrl` 未覆盖)、不读文件。surface 内容不进记忆/日志正文。
- 身份由会话绑定决定(同 ask):模型不能伪造归属机器人/轮次;
  轮次结束 pending 自动清理,迟到的 action 宽容丢弃不报错。
- 超时默认 300 秒、上限 900 秒(同 ask);超时/取消明示状态回送,
  不伪造用户动作。

## 6. 未覆盖(明示)

- 增量消息:`updateComponents`/`updateDataModel` 的流式 patch、多 surface
  并发、面内多轮交互(action 后保面更新)——MVP 一次工具调用一个面。
- `callRendererFunction`/`agentFunctionResponse`/`callAgentFunction`/
  `rendererFunctionResponse` 四条函数互调消息。
- 组件:Video、AudioPlayer、Modal、DateTimeInput。
- 函数:length、numeric、formatNumber、formatCurrency、formatDate、
  pluralize、openUrl。
- 网关/移动端渲染:扩展只在桌面声明;无桌面宿主时工具明示拒绝
  (同 bot-helper 口径),不回退文本假装渲染。
- 自定义 catalog、主题下发(catalogId/theme):MVP 固定 Basic catalog
  子集 + 宿主主题令牌,模型不能指定样式令牌之外的视觉。

## 7. 示例 surface(表单)

见 [tool-a2ui-helper.md](tool-a2ui-helper.md) §3 的完整入参示例:
标题 + 姓名/邮箱 TextField(带 required/email checks)+ 订阅 CheckBox +
偏好 ChoicePicker + 预算 Slider + 提交/取消 Button。
