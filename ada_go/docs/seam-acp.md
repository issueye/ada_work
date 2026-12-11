# seam/acp — ACP client 反向能力（**已被 seam/host 取代**）

> **状态：已删除（ADR 0026 S4，2026-12-08）。** 本文件保留为历史说明：ACP 的
> `fs/read_text_file`、`fs/write_text_file`、`terminal/*` 与扩展命名空间门禁都已移除，
> 现行契约见 [seam-host.md](seam-host.md)。下文仅记录删除前的形状，不要按它实现。

> 契约来源：[rpc-control-layers.md](rpc-control-layers.md)、ACP（Agent Client Protocol）。
> 本页记录**已实现子集**、与 `seam/fs` / `seam/shell` 的边界、以及安全约束。

## 1. 它是什么

ACP 是双向的：client（编辑器）在 `initialize` 里声明自己能不能代做文件与终端，
agent 再通过反向请求使用这些能力：

| 方法 | 方向 | 能力位 |
|---|---|---|
| `fs/read_text_file` | agent → client | `clientCapabilities.fs.readTextFile` |
| `fs/write_text_file` | agent → client | `clientCapabilities.fs.writeTextFile` |
| `terminal/create` / `output` / `wait_for_exit` / `kill` / `release` | agent → client | `clientCapabilities.terminal` |
| `bot/list` / `bot/send` / `bot/read` / `bot/add` / `bot/update` / `bot/wake` | agent → client | `clientCapabilities._meta.ada_chat.extensions` 含 `bot` |
| `team/info` / `team/memory/*` | agent → client | `clientCapabilities._meta.ada_chat.extensions` 含 `team` |

`seam/acp` 把这组能力收敛成语言中立的 Go 契约，`provider/control-acp` 的
`Endpoint` 实现它；宿主（`ada acp`）在连接建立后把实现绑定到 `acp` 服务。

## 2. 契约

```go
type Capabilities struct {
    ReadTextFile  bool
    WriteTextFile bool
    Terminal      bool
    Extensions    []string // client 声明的扩展命名空间
}

type Client interface {
    Capabilities() Capabilities

    ReadTextFile(ctx, sessionID, path string, line, limit int) (string, error)
    WriteTextFile(ctx, sessionID, path, content string) error

    CreateTerminal(ctx, sessionID string, req TerminalRequest) (terminalID string, err error)
    TerminalOutput(ctx, sessionID, terminalID string) (TerminalOutput, error)
    WaitForExit(ctx, sessionID, terminalID string) (ExitStatus, error)
    KillTerminal(ctx, sessionID, terminalID string) error
    ReleaseTerminal(ctx, sessionID, terminalID string) error
}
```

- **能力是连接级**，不是会话级：`initialize` 之后由 client 声明，端点在
  整个连接生命周期内保持；`ada acp` 一个进程只有一个连接。
- **所有方法都要求 `sessionID`**：ACP 用会话限定文件与终端的归属。
- **路径是客户端视角的绝对路径**，不是 `seam/fs` 的虚拟路径。
- `Registry` 负责「当前连接」：`Set` 绑定、`Dispose` 解绑；没有连接时
  `Get` 返回 `EUNIMPLEMENTED`。解绑按绑定代数判断，不比较 client 接口值
  （实现值可能不可比较），旧连接的 Dispose 也不会清掉新连接。
- **扩展调用必须声明命名空间**：`HostInvoker` 是可选接口（不并进 `Client`，
  没有扩展能力的宿主仍满足基础契约）；`Invoke` 只允许 client 在
  `_meta.ada_chat.extensions` 里声明过的前缀（如 `bot`）；`sessionId` 由端点注入，
  参数里自带会被拒绝。标准能力仍走强类型方法，不经过这条通道。
- **脚本入口是 `ada:host.invoke`**：TS 插件通过它调用 `HostInvoker`，会话 id 由桥
  从当前工具调用补全；宿主在阻塞期间用当前 `CallInfo` 发 `tools/progress` 心跳
  （`ada:tools.reportProgress` 未开放，桥内部完成）。这样 `bot-helper` 等工具可以
  完全用 TS 实现，Go 只保留 ACP 客户端与桥接。

## 3. 为什么不接入 seam/fs、seam/shell

这是有意的取舍，不是遗漏：

1. **路径语义不同**：`seam/fs` 用 `/workspace/...` 虚拟路径，真实宿主根由
   workspace/fs provider 内部解析且不对外暴露；ACP 要求传绝对路径。
   把虚拟路径硬转成绝对路径等于绕过 workspace 的授权与解析。
2. **能力是可选且可能不存在**：`seam/fs` 必须有且只有一个底座实现；
   ACP 的客户端文件能力可能完全没有，不能作为底座。
3. **终端的策略在 client**：`terminal/*` 的沙箱/权限由编辑器负责；把它伪装成
   `seam/shell` 会形成第二条不受本仓库 `shell-guard` 控制的执行路径。

因此本契约**显式消费**：需要编辑器能力的工具/插件 `inject "acp"`，按
`Capabilities` 判断后调用；没有能力时回退到本地 `fs`/`shell` 或直接报错，
由调用方决定，而不是框架偷偷替换。

## 4. 错误语义（fail-closed）

| 情况 | 返回 |
|---|---|
| client 未声明对应能力 | `EUNIMPLEMENTED`（调用方应回退或禁用该工具能力） |
| 缺少 `sessionID` / `path` / `terminalID` / `command` | `EINVALID` |
| 连接不可用、传输错误、client 未返回 `terminalId` | `EUNAVAILABLE` |

能力位在调用前检查，未声明时不会向 client 发出请求（否则会得到
`MethodNotFound`，白白浪费一次往返）。

## 5. 删除前的落地情况（历史）

| 组件 | 状态 |
|---|---|
| `plugins/seam/acp` | ✅ 契约 + `Registry` + 插件（**已删除**） |
| `control-acp` 实现 | ✅ capability 记录 + 7 个反向方法（**已删除**） |
| `ada acp` 绑定 | ✅ 有 `acp` 服务时 `Registry.Set(endpoint)`，退出时解绑（**已改为 `host` 服务 + 自研 RPC**） |
| `tool/host-helper` | ~~✅ 消费 `acp` 服务：`host_read_file` / `host_write_file` / `acp_run`~~ **插件已删除**(2026-12-09) |
| `tool/bot-helper` | ✅ **TS** 消费 `acp` 扩展：`bot_list` / `bot_send` / `bot_read` / `bot_add` / `bot_update` / `bot_wake`（现走 `ada:host.invoke`，见 [tool-bot-helper.md](tool-bot-helper.md)） |
| `tool/team-helper` | ✅ **TS** 消费 `team` 扩展：`team_info` / `team_memory_*`（现走 `ada:host.invoke`，见 [tool-team-helper.md](tool-team-helper.md)） |
| 单元测试 | ✅ 能力门禁、参数映射、terminal 全流程、扩展命名空间、Registry 生命周期（**随包删除**） |

## 6. 安全边界

- 路径与命令由 agent 生成，client 负责最终授权；agent 侧仍应遵守自己的
  workspace/审批策略，不能因为「client 会拦」就跳过本地策略。
- `terminal/create` 的 `env` 可能带 secret：调用方应只传必要变量；
  不要把 token 写进命令行（会进 client 的终端历史/日志）。
- 输出可能很大：`OutputByteLimit` 是 client 侧上限，调用方仍需按工具输出上限截断。

## 7. 删除前尚未做（历史）

1. 没有按会话选择「编辑器文件 or 本地文件」的路由策略；
2. `session/new` / `session/load` 的 `mcpServers` 尚未实现：非空时显式返回
   `EUNIMPLEMENTED`，不再静默忽略客户端配置；
   需要 MCP 工具时走 agent preset 的 `mcp-client` 插件（进程级连接，见
   [mcp-client.md](mcp-client.md)），两者不是同一层。
3. 终端输出没有接入 `control/update`。

## 8. 验证（历史命令，已无对应包）

> 下面这些测试路径随 `seam/acp`、`control-acp`、`jsonrpc2` 一起删除，**不能再运行**。
> 现行控制协议的验证见 [rpc-control-layers.md](rpc-control-layers.md) §7。

```powershell
# 历史命令（仅记录删除前的验证方式）
go test ./plugins/seam/acp ./plugins/provider/control-acp
go test ./platform/bridge -run 'TestTSBotHelper|TestHostAcpInvoke'
go test -race ./plugins/seam/acp ./plugins/provider/control-acp
go run ./cmd/ada plan --preset examples/acp/acp.preset.json
```
