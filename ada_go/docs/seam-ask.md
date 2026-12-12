# seam/ask — 向用户提问与通知

> 目录：`plugins/seam/ask`；服务名 `ask`；实现：`provider/ask-cli`（终端）、
> `provider/control-rpc`（控制端点，`ask.request` / `notify`）。
> 工具侧：`tool/ask-helper`。

提问是**交互**，不是审批：审批是 fail-closed 的门禁（拒绝是安全结果），
提问的「用户没回答」只是超时/取消，由调用方决定怎么回给模型。
一次可以问多题（表单式），通道负责一次收齐所有回答；每题还可以单选或多选。

## 1. 契约

```go
type Option struct { ID, Label, Description string }

type Question struct {
    ID            string
    Question      string
    Options       []Option
    AllowFreeText bool
    Multiple      bool // 可勾选多项;默认单选
}

type Request struct {
    SessionID string
    Questions []Question
    Timeout   time.Duration // 0 = 5 分钟
    Details   map[string]any
}

type ItemAnswer struct {
    ID        string
    OptionID  string   // OptionIDs 的第一项
    OptionIDs []string // 多选;单选时只有一项
    Text      string
}
type Answer struct { Answers []ItemAnswer } // 顺序与 Questions 一致

type Notification struct { SessionID, Title, Text, Level string }

type Asker interface {
    Name() string
    Ask(ctx context.Context, req Request) (Answer, error)
    Notify(ctx context.Context, n Notification) error
}
```

- `Registry.Register` / `Get`：选择规则与其它 seam 一致，按名字排序取第一个；
  控制端点通道叫 `control-rpc`，CLI 叫 `cli`。
- 校验：至少一题、最多 10 题；题目 `id` 缺省补 `q1..`，不可重复；`question` 非空；
  选项 `id`/`label` 非空且不重复；每题要么有选项，要么允许自由输入。
- 回答校验：每道题都要有回答；选项必须属于该题；空回答按 `EINVALID` 拒绝
  （调用方不能把「没答」当成「用户选了空」）。
- **多选**（`Multiple`）：回答里选几项都行，至少一项；单选题目收到多项按 `EINVALID`
  拒绝（`该题是单选,不能选多项`）。回答归一：`OptionIDs` 是权威列表，`OptionID`
  永远等于它的第一项——只填 `OptionID` 的旧通道在多选题里也合法，会被补成
  `OptionIDs=[那一项]`；重复项按一项算。多选同样允许「只回自由文本、一项都不勾」。
- 超时映射：`context.DeadlineExceeded` → `ETIMEOUT`；`context.Canceled` → `ECANCELED`；
  没有通道 → `EUNIMPLEMENTED`。

## 2. 实现

| 实现 | 行为 |
|---|---|
| `ask-cli` | 逐题打印问题与编号选项，逐题读一行；支持编号、选项 id/label 或自由文本；多选一行写多个（逗号/顿号分隔，如 `1,3`），整行都认得才算多选，认不出时退回自由输入或报错；超时/EOF 报错 |
| `control-rpc` | 把 `ask.Request` 经 `ask.request` 一次发给控制端、一次收齐回答；`notify` 发通知；`BindAsk` 注册为 `control-rpc` |

### 2.1 控制端点扩展

请求（agent → client）：

```json
{
  "sessionId": "s1",
  "questions": [
    {"id": "q1", "question": "要继续吗?", "options": [{"id": "yes", "label": "继续"}, {"id": "no", "label": "停止"}], "allowFreeText": true},
    {"id": "q2", "question": "要开哪些检查?", "multiple": true, "options": [{"id": "unit", "label": "单元测试"}, {"id": "lint", "label": "静态检查"}]}
  ],
  "timeoutSeconds": 300
}
```

响应：

```json
{"outcome": "answered", "answers": [
  {"id": "q1", "optionId": "yes", "text": "继续"},
  {"id": "q2", "optionIds": ["unit", "lint"], "optionId": "unit", "text": "单元测试、静态检查"}
]}
{"outcome": "cancelled"}
```

`multiple` 与 `optionIds` 都是**可选**字段：不带 `multiple` 的题按单选，只有
`optionIds` 的回答按多选列表取。`notify` 参数：`{sessionId, title, text, level}`，
客户端不返回内容。两个方法都是项目扩展，不占用标准方法名；客户端不支持时按错误处理。

### 2.2 桌面通道（ada_chat）

`ask.request` 到达后，`ada_chat` 把提问放进 `app.Questions`，再由内置 ada_t 插件
`ask-helper`（`AskForm.aui`，槽位 `dialog.layer`）渲染成表单：

- 组件读到 `host.ask.pending`，收到 `ask` 事件即打开；多题时「上一题 / 下一题 / 提交回答」，
  提交前逐题校验；关闭、Esc 或点遮罩按取消处理；
- 单选每题点一下即替换；题目带 `multiple` 时是勾选（再点取消多项），提交回
  `optionIds` 列表，单选仍回 `optionId`；
- 回答经 `host.ask.answer` 回到 `app.AnswerQuestion`，再路由给等待中的请求；
- 请求里的超时（`time.Duration`，JSON 里是纳秒）随 `ask.request` 一起下发，
  桌面按剩余时间展示提示、到点同样按取消处理：不会出现「agent 已超时回模型、
  表单还挂在屏幕上等人」；
- 待答真源在 `app.Questions`，插件重载或晚装载不会丢问题；通知仍由宿主直接转成 toast。

## 3. 与审批的边界

- **审批**（`seam/approval`）：高风险操作前的门禁，只允许 allow/deny，超时按拒绝。
- **提问**（`seam/ask`）：向用户要信息，可以带选项、多选或自由输入；超时按取消。
- 提问不要用来「请求授权」；授权仍走 approval，审计与拒绝矩阵才有据可依。

## 4. 测试

```powershell
go test ./plugins/seam/ask ./plugins/provider/ask-cli ./plugins/provider/control-rpc
go test ./platform/bridge -run Ask
cd ada_chat; go test ./internal/bot -run RPCAsk; go test ./internal/plugins -run Ask
```

覆盖：多题校验与选项去重、缺题/越界选项拒绝、多选归一与「单选收多项」拒绝、
超时/取消映射、无通道、通知内容必填；CLI 的逐题编号/选项名/自由输入/多题/多选分隔/
超时/通知输出；控制端点的题目与回答映射、`multiple`/`optionIds` 透传、取消映射、
通知参数与 `BindAsk` 注册；桌面的选项点选、多选勾选与回传、翻页、取消。
