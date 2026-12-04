# seam/ask — 向用户提问与通知

> 目录：`plugins/seam/ask`；服务名 `ask`；实现：`provider/ask-cli`（终端）、
> `provider/control-acp`（ACP 客户端，`_ada/ask` / `_ada/notify`）。
> 工具侧：`tool/ask-helper`。

提问是**交互**，不是审批：审批是 fail-closed 的门禁（拒绝是安全结果），
提问的「用户没回答」只是超时/取消，由调用方决定怎么回给模型。
一次可以问多题（表单式），通道负责一次收齐所有回答。

## 1. 契约

```go
type Option struct { ID, Label, Description string }

type Question struct {
    ID            string
    Question      string
    Options       []Option
    AllowFreeText bool
}

type Request struct {
    SessionID string
    Questions []Question
    Timeout   time.Duration // 0 = 5 分钟
    Details   map[string]any
}

type ItemAnswer struct { ID, OptionID, Text string }
type Answer struct { Answers []ItemAnswer } // 顺序与 Questions 一致

type Notification struct { SessionID, Title, Text, Level string }

type Asker interface {
    Name() string
    Ask(ctx context.Context, req Request) (Answer, error)
    Notify(ctx context.Context, n Notification) error
}
```

- `Registry.Register` / `Get`：选择规则与其它 seam 一致，按名字排序取第一个；
  ACP 通道固定叫 `acp-client`，CLI 叫 `cli`。
- 校验：至少一题、最多 10 题；题目 `id` 缺省补 `q1..`，不可重复；`question` 非空；
  选项 `id`/`label` 非空且不重复；每题要么有选项，要么允许自由输入。
- 回答校验：每道题都要有回答；`OptionID` 必须属于该题；空回答按 `EINVALID` 拒绝
  （调用方不能把「没答」当成「用户选了空」）。
- 超时映射：`context.DeadlineExceeded` → `ETIMEOUT`；`context.Canceled` → `ECANCELED`；
  没有通道 → `EUNIMPLEMENTED`。

## 2. 实现

| 实现 | 行为 |
|---|---|
| `ask-cli` | 逐题打印问题与编号选项，逐题读一行；支持编号、选项 id/label 或自由文本；超时/EOF 报错 |
| `control-acp` | 通过 ACP 反向方法 `_ada/ask` 一次发出所有题目、一次收齐回答；`_ada/notify` 发通知；`BindAsk` 注册为 `acp-client` |

### 2.1 ACP 扩展

请求（agent → client）：

```json
{
  "sessionId": "s1",
  "questions": [
    {"id": "q1", "question": "要继续吗?", "options": [{"id": "yes", "label": "继续"}, {"id": "no", "label": "停止"}], "allowFreeText": true},
    {"id": "q2", "question": "还有什么补充?", "allowFreeText": true}
  ],
  "timeoutSeconds": 300
}
```

响应：

```json
{"outcome": "answered", "answers": [{"id": "q1", "optionId": "yes", "text": "继续"}, {"id": "q2", "text": "无"}]}
{"outcome": "cancelled"}
```

`_ada/notify` 参数：`{sessionId, title, text, level}`，客户端不返回内容。
两个方法都是项目扩展，不占用 ACP 标准方法名；客户端不支持时按错误处理。

### 2.2 桌面通道（ada_chat）

ACP 请求到达后，`ada_chat` 把提问放进 `app.Questions`，再由 ada_t 插件
`chat-ask`（`AskForm.aui`，槽位 `dialog.layer`）渲染成表单：

- 组件读到 `host.ask.pending`，收到 `ask` 事件即打开；多题时「上一题 / 下一题 / 提交回答」，
  提交前逐题校验；关闭、Esc 或点遮罩按取消处理；
- 回答经 `host.ask.answer` 回到 `app.AnswerQuestion`，再路由给等待中的 ACP 请求；
- 待答真源在 `app.Questions`，插件重载或晚装载不会丢问题；通知仍由宿主直接转成 toast。

## 3. 与审批的边界

- **审批**（`seam/approval`）：高风险操作前的门禁，只允许 allow/deny，超时按拒绝。
- **提问**（`seam/ask`）：向用户要信息，可以带选项或自由输入；超时按取消。
- 提问不要用来「请求授权」；授权仍走 approval，审计与拒绝矩阵才有据可依。

## 4. 测试

```powershell
go test ./plugins/seam/ask ./plugins/provider/ask-cli ./plugins/provider/control-acp
go test ./plugins/tool/ask-helper
```

覆盖：多题校验与选项去重、缺题/越界选项拒绝、超时/取消映射、无通道、通知内容必填；
CLI 的逐题编号/选项名/自由输入/多题/超时/通知输出；ACP 的题目与回答映射、取消映射、
通知参数与 `BindAsk` 注册。
