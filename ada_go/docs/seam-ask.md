# seam/ask — 向用户提问与通知

> 目录：`plugins/seam/ask`；服务名 `ask`；实现：`provider/ask-cli`（终端）、
> `provider/control-acp`（ACP 客户端，`_ada/ask` / `_ada/notify`）。
> 工具侧：`tool/ask-helper`。

提问是**交互**，不是审批：审批是 fail-closed 的门禁（拒绝是安全结果），
提问的「用户没回答」只是超时/取消，由调用方决定怎么回给模型。

## 1. 契约

```go
type Option struct { ID, Label, Description string }

type Request struct {
    SessionID     string
    Question      string
    Options       []Option
    AllowFreeText bool
    Timeout       time.Duration // 0 = 5 分钟
    Details       map[string]any
}

type Answer struct { OptionID, Text string }

type Notification struct { SessionID, Title, Text, Level string }

type Asker interface {
    Name() string
    Ask(ctx context.Context, req Request) (Answer, error)
    Notify(ctx context.Context, n Notification) error
}
```

- `Registry.Register` / `Get`：选择规则与其它 seam 一致，按名字排序取第一个；
  ACP 通道固定叫 `acp-client`，CLI 叫 `cli`。
- 校验：`question` 非空；没有选项时必须允许自由输入；选项 `id`/`label` 非空且不重复。
- 超时映射：`context.DeadlineExceeded` → `ETIMEOUT`；`context.Canceled` → `ECANCELED`；
  没有通道 → `EUNIMPLEMENTED`；空回答 → `EINVALID`。

## 2. 实现

| 实现 | 行为 |
|---|---|
| `ask-cli` | 终端打印问题与编号选项，读一行；支持编号、选项 id/label 或自由文本；超时/EOF 报错 |
| `control-acp` | 通过 ACP 反向方法 `_ada/ask` 提问、`_ada/notify` 通知；`BindAsk` 注册为 `acp-client` |

### 2.1 ACP 扩展

请求（agent → client）：

```json
{
  "sessionId": "s1",
  "question": "要继续吗?",
  "options": [{"id": "yes", "label": "继续"}, {"id": "no", "label": "停止"}],
  "allowFreeText": true,
  "timeoutSeconds": 300
}
```

响应：

```json
{"outcome": "answered", "optionId": "yes", "text": "继续"}
{"outcome": "cancelled"}
```

`_ada/notify` 参数：`{sessionId, title, text, level}`，客户端不返回内容。
两个方法都是项目扩展，不占用 ACP 标准方法名；客户端不支持时按错误处理。

## 3. 与审批的边界

- **审批**（`seam/approval`）：高风险操作前的门禁，只允许 allow/deny，超时按拒绝。
- **提问**（`seam/ask`）：向用户要信息，可以带选项或自由输入；超时按取消。
- 提问不要用来「请求授权」；授权仍走 approval，审计与拒绝矩阵才有据可依。

## 4. 测试

```powershell
go test ./plugins/seam/ask ./plugins/provider/ask-cli ./plugins/provider/control-acp
go test ./plugins/tool/ask-helper
```

覆盖：校验与选项去重、超时/取消映射、无通道、通知内容必填；CLI 的编号/选项名/自由输入/
超时/通知输出；ACP 的参数映射、取消映射、通知参数与 `BindAsk` 注册。
