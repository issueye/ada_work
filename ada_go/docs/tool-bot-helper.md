# bot-helper — 桌面宿主的机器人操作

> 契约来源：[seam-acp.md](seam-acp.md) 的扩展命名空间、`ada_chat` 的 ACP 客户端。
> 本页记录已实现的 `bot_list` / `bot_send` / `bot_read`、身份归属与安全边界。

## 1. 它解决什么

`ada` 进程 (ACP agent) 默认只认识自己的工作区；它不知道桌面宿主里还有哪些机器人，
也不能给别的机器人发消息。`bot-helper` 通过 ACP client 的反向扩展把这两件事暴露给模型：

| 工具 | 作用 | 宿主方法 |
|---|---|---|
| `bot_list` | 列出机器人：id、名字、描述、工作目录、模型、运行状态、当前标记 | `bot/list` |
| `bot_send` | 以**当前会话所属机器人**的身份给目标机器人发一条消息 | `bot/send` |
| `bot_read` | 读取目标机器人最近一条会话的末尾消息，用于查看回复 | `bot/read` |

`bot_send` 不等待回复：目标机器人如果空闲就立刻开始一轮；如果正在生成，消息进入它的
待发送队列，当前这一轮结束后再发。`bot_read` 让发送方可以再次调用、查看对方的回复；
消息只读，不会改变目标会话状态。

## 2. 身份与目标

- **发送方不能由模型指定**：`bot/send` 的 `sessionId` 由 ACP 会话绑定，宿主据此找到
  发起这一轮的机器人；模型只能选 `to`（目标 id 或唯一名字），不能冒充别的机器人。
- `to` 先按整数 id 解析，再按名字（忽略大小写、要求唯一）解析；重名时要求改用 id。
- 不允许发给自己；正文上限 8000 字符；空白消息直接拒绝。
- 目标会话默认复用最近一条未归档会话；`newSession: true` 时强制新建，适合把跨机器人
  协作与目标机器人自己的对话分开。没有会话时自动新建。
- 消息正文带 `【来自 X】` 前缀，让目标机器人看到来源，也让界面能区分普通用户消息。
- `bot_read` 默认读目标最近一条会话的 10 条（最多 50 条）；传入 `targetSessionId`
  可读取 `bot_send` 返回的那条会话，避免目标机器人之后又开了新会话。会话必须属于
  目标机器人；没有会话时返回空列表。它读取的是目标机器人的会话内容，只应在同一
  桌面用户的机器人之间使用。

## 3. 能力与失败语义

```text
没有 ACP 连接            → StatusDenied(ACP client 不可用)
client 没声明 bot 扩展   → StatusDenied(宿主没有声明 bot 扩展)
宿主返回 EUNIMPLEMENTED  → StatusDenied
参数/目标/正文错误        → StatusError
```

工具只有在 preset 里启用 `bot-helper` 且宿主是 `ada_chat` 时才有意义。其他 ACP client
（编辑器、CLI）没有 `bot/*` 方法时调用会得到 `MethodNotFound`，不会回退到文件或 shell。

## 4. ACP 扩展协议

client 在 `initialize` 的 `clientCapabilities._meta.ada_chat.extensions` 里声明 `bot`：

```json
{
  "clientCapabilities": {
    "_meta": { "ada_chat": { "extensions": ["bot"] } }
  }
}
```

方法参数由端点统一加 `sessionId`，调用方不能自带：

```text
bot/list  {}                                  → { "bots": [ {id,name,description,workspace,model,state,self} ] }
bot/send  {to,text,newSession?}               → { "to": {id,name,...}, "sessionId": 9, "queued": false }
bot/read  {to,targetSessionId?,limit?}         → { "to": {...}, "sessionId": 9, "messages": [ {role,text,streaming} ] }
```

`seam/acp` 的 `HostInvoker.Invoke` 只允许 client 已声明的命名空间；标准能力（fs/terminal）
仍走各自的强类型方法与能力位，不经过这条通道。

## 5. 启用与验证

`examples/acp/acp.preset.json` 与发布包的 `acp-release.preset.json` 已启用它；
`agent-release` 不启用（非桌面场景没有 bot 扩展）。

```powershell
go test ./plugins/tool/bot-helper ./plugins/provider/control-acp ./plugins/seam/acp
go run ./cmd/ada plan --preset examples/acp/acp.preset.json
```
