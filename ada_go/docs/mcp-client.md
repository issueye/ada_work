# MCP 客户端(mcp-client)

> 状态：**stdio + Streamable HTTP 第一刀已落地(TS 实现)**。插件连接 MCP server，把
> `tools/list` 的工具注册进 `tools` seam；MCP resources/prompts/通知刷新与
> 会话级 `mcpServers` 不在本刀范围。

## 1. 它是什么

`mcp-client` 是内置 TS 插件（`kind:"ts"`，注入 `tools`，可选依赖 `shell`/`fs`）。它在装配时按 preset
配置连接每个 MCP server，完成 `initialize` / `notifications/initialized` /
`tools/list`，然后把远端工具注册成模型可调用的工具：

```text
mcp__<server>__<tool>
```

调用时走同一个 `tools.Registry.Invoke`，所以 guard、审批、超时、`tool-helper`
的嵌套限制全部照常生效；它不是绕过工具策略的第二条路径。

## 2. 配置

参数放在 preset 的 `patch` 里（清单不写 config）：

```json
{
  "patch": {
    "mcp-client": {
      "prefix": "mcp",
      "startupTimeoutMs": 20000,
      "callTimeoutMs": 60000,
      "servers": {
        "filesystem": {
          "command": "npx",
          "args": ["-y", "@modelcontextprotocol/server-filesystem", "/workspace"],
          "env": { "MCP_LOG": "info" },
          "enabled": true
        },
        "remote": {
          "url": "https://mcp.example.com/mcp",
          "headers": { "Authorization": "Bearer ${MCP_TOKEN}" }
        }
      }
    }
  }
}
```

- `servers` 与 `mcpServers` 是同一形状的两种拼写；同时存在时只读 `servers`。
- **没有显式 `servers` 时**，插件经 `ada:fs` 读 `file`（缺省 `.ada/mcp.json`）。`ada rpc` 会在
  装配时把 `file` 指到 **启动时 cwd** 的 `.ada/mcp.json`（即用户项目目录），因为
  preset 装配会临时切到包目录；桌面 MCP 管理页写的也是这个文件。桌面端改完，
  重启机器人进程即可生效。文件格式是 `{"servers": {"<name>": {...}}}`。CLI 只把这个
  mcp.json 文件本身加入 fs-local 的只读白名单(不加入它所在目录,组家目录里的
  memory.json/tasks/copies 不会被顺带暴露)。
- `command` 走 stdio(经 `ada:shell.open` 走同一条 shell seam:沙箱/shell-guard/审批等策略照常生效,
  参数按数组传给进程;长期会话用 `NoIdleTimeout` 避免空闲被杀);`url` 走
  Streamable HTTP（POST JSON-RPC，响应可为 `application/json` 或
  `text/event-stream`）。两者只能选一个。
- `env` / `headers` / `args` 的值支持 `${VAR}` 展开(JS 侧通过 `ada:env.expand`,展开普通
  宿主环境变量,但拒绝 `ADA_LLM_API_KEY`/`ADA_SECRET_*` 等密钥类变量,不是放开 `process.env` 白名单)；**不要把 token 直接写进
  preset**（尤其是 `args`，会出现在进程列表里）。
- `enabled` 缺省为 `true`;设为 `false` 时进程启动会跳过该 server. 桌面 MCP 管理页的
  「停用/启用」写这个字段,保存后重启机器人生效。
- `timeoutMs` 可按 server 覆盖 `callTimeoutMs`。
- `startupTimeoutMs` 覆盖每个 server 的 initialize 与首个 `tools/list`。
- 默认 agent/桌面发布 preset 已启用本插件；没有 `.ada/mcp.json` 时注册 0 个工具，
  不会因为没配 MCP 而增加启动失败。
- 配置为空时插件挂载但注册 0 个工具；单个 server 连接/初始化/列工具失败只记日志并跳过
  （不拖垮 agent），其它 server 与内置工具继续可用。

### 2.1 桌面管理弹窗

A哒 左下角用户区的「MCP 服务器」是一扇独立弹窗(不混在常规设置里)，
由内置 UI 插件 `chat-mcp` **自己画**(`<Modal>` 在宿主的 `dialog.layer` 槽位上)：
标题、列表、表单、关闭与 Esc 都由组件负责。它列出当前会话所属机器人的
  MCP server，支持新增/删除、启用/停用与逐条「测试」(连接一次并统计 `tools/list`)，
  宽度和高度各占宿主窗口的 70%，内容超出时内部滚动。保存到 `.ada/mcp.json` 后页面提示“重启机器人进程生效”；
  agent 侧 `mcp-client` 在重启时读同一文件，所以不需要手改 preset。
  HTTP server 的 `headers` 也能在页面里编辑：新增 HTTP server 时可逐行填写 Header 名称与值，
  已有 HTTP server 的「编辑请求头」会读回原值，可增删行并应用；空名称、非法 Header 名称、
  大小写不敏感的重名与含换行的值会被拒绝（全空行忽略，空值允许）。值支持 `${VAR}` 引用环境变量。
  stdio 的 `env` 仍需直接编辑同一份 JSON。

弹窗的数据/写入与连接测试通过 `host.mcp.get` / `host.mcp.save` / `host.mcp.test` 提供；
页面本身不读文件、不执行 server。

## 3. 协议与工具映射

- `initialize` 声明 `protocolVersion: 2025-06-18`；server 返回版本后按协商版本继续。
- `tools/list` 支持 `nextCursor` 分页，最多 50 页。
- `tools/call` 的 `content` 映射：
  - `text` → 文本块；
  - `resource`（带 text）→ 文本，否则 `[resource] uri (mime)`；
  - `image` / `audio` → 只给摘要（mime + base64 长度），不内联二进制；
  - `structuredContent` → 追加 JSON 文本；
  - `isError` → `tools.StatusError`，内容仍回给模型。
- 单次工具输出上限 64K 字符，超出截断并标注。
- `annotations.readOnlyHint` 映射到 `ToolDef.ReadOnly`（参与审批/并行判定）。
- 工具名前缀可用 `prefix` 改；非法字符替换成 `_`，空段补 `x`。

## 4. 安全边界

- server 命令/URL 来自 preset，不是模型输入；模型不能新增 server。
- stdio 子进程拿到 shell-local 的受管环境快照(PATH/HOME/SystemRoot 等)加显式
  `env`(显式值由调用方负责,不把宿主未受管变量带进来),不继承父进程全部环境变量
  (避免把 API key 无差别交给 server)。
- server 的 stderr 保留尾部(4 KiB),读取/写入失败时并入错误;协议数据只走 stdout(不再原样转发到宿主 stderr)。
- 远端工具调用仍受 `tools.Registry` 的 guard/approval/timeout 链约束；
  审批策略需要 preset 挂 `approval-gate`。
- `tools/list` 与 `initialize` 都使用 `startupTimeoutMs`；同 server 的 stdio 调用按顺序执行,
  排队的调用从拿到执行权后才开始计超时。
- 本插件是内置 TS 实现(source 随仓库/发布包分发)，stdio 命令受 shell 策略约束；
  HTTP 请求直连(`fetch`)。
  第三方 MCP server 的安全由它自己的进程边界负责。

## 5. 已知边界

1. 只做 tools；MCP resources、prompts、sampling、roots 未接。
2. `notifications/tools/list_changed` 不刷新已注册工具（需要重启进程）。
3. HTTP 只支持 Streamable HTTP；旧版 HTTP+SSE（GET 事件流 + endpoint）不支持。
4. 协议没有会话级 `mcpServers`（`session.create` 也不带这个字段）；客户端要连接
   MCP 时走 preset 的 `mcp-client`。两者是不同层次：前者是“每个会话临时带
   server”（不存在），后者是“进程级装配”。
5. 连接是启动时建立的；server 中途退出后工具调用会返回可见错误，不会自动重连。
6. 工具输入 schema 原样透传；超出 `platform/kernel/schema` 子集的关键字不会被
   本插件校验（由模型/provider 侧按 JSON Schema 使用）。

## 6. 测试

```powershell
go test ./platform/bridge -run TestMCP -v
go test ./plugins/provider/shell-local ./platform/host/cli
```

| 用例 | 覆盖 |
|---|---|
| `TestMCPRegistersAndForwardsTools` | HTTP initialize/list、工具注册、调用、`isError` |
| `TestMCPSSEToolsList` | SSE 形状的 `tools/list` |
| `TestMCPMcpServersAliasAndPrefix` | `mcpServers` 别名与工具前缀 |
| `TestMCPLoadsServersFromFile` | 从 `.ada/mcp.json` 读取 server(精确文件 fs 白名单) |
| `TestMCPDefaultFile` | 未写 `file` 时默认读 `/workspace/.ada/mcp.json` |
| `TestMCPHeaderEnvExpand` | `headers` 里的 `${VAR}` 经 `ada:env.expand` 展开 |
| `TestMCPDisabledServerIsSkipped` / `TestMCPDisabledServerFromFile` | `enabled=false` 跳过 |
| `TestMCPBadServerIsSkipped` | server 500 时只跳过该 server |
| `TestMCPStdioRegistersAndForwardsTools` | stdio 经 `ada:shell.open` 初始化/列工具/转发调用 |

## 7. 预算例外

实现含 stdio/HTTP 两种传输与 SSE，非测试代码约 900 行，超过单插件 800 行预算；
例外与复议日期见 [ADR 0020](adr/0020-mcp-client-budget.md)。
