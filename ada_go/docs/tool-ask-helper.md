# tool-ask-helper — 向用户提问与通知

> 插件 id `ask-helper`（Go），`inject: tools + ask`。契约见 [seam-ask.md](seam-ask.md)。

## 1. 工具

| 工具 | 参数 | 行为 |
|---|---|---|
| `ask_user` | `question` 或 `questions[]`（≤5 题，每题 `question`/`options[]`/`allowFreeText`）、`timeoutSeconds?` | 提问并等待回答；多题时一次收齐，回答按题号列出；有选项时默认只让用户选（可显式允许自由输入），没有选项时允许自由输入 |
| `confirm` | `question`（必填）、`timeoutSeconds?` | 是/否确认，等价于带「是/否」两个选项的提问 |
| `notify_user` | `text`（必填）、`title?`、`level?`（info/success/warning/error） | 单向通知，立即返回 |

- 选项按 `opt-1..opt-n` 编号；回答优先回选项的 label（例如「用户选择: 停止」）。
- 超时返回 `timeout` 状态（「等待用户回答超时」）；用户取消返回 `denied`（「用户取消回答」）；
  没有提问通道返回 `denied` 并说明原因，不假装用户回答。
- 超时默认 300 秒，最长 900 秒；`notify_user` 不等回答，工具超时 10 秒。

## 2. 通道

| 场景 | 通道 | 说明 |
|---|---|---|
| `ada agent`（终端） | `provider/ask-cli` | 打印问题与编号选项；支持编号、选项名或自由输入 |
| `ada acp`（桌面） | `provider/control-acp` | `_ada/ask` / `_ada/notify`；`ada_chat` 弹提问对话框、通知用 toast |

`ada_chat` 侧：提问弹窗支持选项按钮与输入框，「提交回答」发送文本，取消按取消处理；
通知展示后立即从队列丢弃，不打断对话。

## 3. 配置与 preset

无配置项。CLI 示例（`examples/agent/agent.preset.json`）启用 `seam-ask`、`ask-cli`、
`ask-helper`；ACP 示例（`examples/acp/acp.preset.json`）启用 `seam-ask` + `ask-helper`，
提问通道由 ACP 连接提供，不要把 `ask-cli` 装进 ACP preset（它的 stdin/stdout 是协议流）。

发布包的 `agentAllow` 含 `seam-ask` / `ask-helper`，默认随包启用；桌面端通过 ACP 使用。

## 4. 测试

```powershell
go test ./plugins/tool/ask-helper -v
go test ./plugins/seam/ask ./plugins/provider/ask-cli ./plugins/provider/control-acp
go test ./internal/app ./internal/ui -run 'Question|Notify'   # ada_chat
```

覆盖：选项编号与文案、自由输入、超时/取消状态、空问题/空通知、通知级别、
ACP 参数与绑定、桌面弹窗点选与通知 toast。

## 5. 已知边界

1. **桌面端只支持 ada_chat**：`_ada/ask` 是项目扩展，通用 ACP 客户端不认识，会返回方法不存在；
2. **一次只问一个问题**：CLI 串行化输入，桌面按队列逐个展示；
3. **没有历史记录**：问答只存在于当前轮，不进会话事件；需要留痕时用 `notify_user` 或记忆插件；
4. **超时上限 15 分钟**（seam 侧），工具参数上限 900 秒；等人的场景不要把超时开得太短。
