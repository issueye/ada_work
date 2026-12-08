# tool-host-helper — 宿主反向能力的文件工具

> 契约：[seam-host.md](seam-host.md)；通道：[rpc-control-layers.md](rpc-control-layers.md)。
> 插件 id `host-helper`，TS 实现，`inject: tools + host`。

## 1. 它解决什么

宿主可以在 `hello` 里声明 `fs.read` / `fs.write` 反向能力。`host-helper` 把这些能力
暴露成模型工具，让 agent 使用**宿主自己的文件视图**，而不是 `seam/fs` 的工作区视图。

它不是第二条不受控的 fs 通道：

- 路径由宿主自己的策略裁决（工作区、只读、审批）；
- 没有控制连接、宿主未声明能力、或缺少会话上下文时，工具**拒绝**，不回退到本地 fs；
- `terminal/*` 与 `acp_run` 已按 ADR 0026 删除：终端是绕过 shell-guard 的第二条执行路径，
  且没有消费者；需要命令执行时用 `shell-helper`（走 `seam/shell`）。

## 2. 工具

| 工具 | 参数 | 返回 |
|---|---|---|
| `host_read_file` | `path`（宿主视角绝对路径）、`line?`、`limit?` | 文件文本（超过 32K 字符截断） |
| `host_write_file` | `path`、`content` | `已写入 <path>(N 字节)` 或失败原因 |

## 3. 失败语义（fail-closed）

| 情形 | 结果 |
|---|---|
| 没有控制连接（`seam-host` 未绑定） | `denied`（"宿主反向能力不可用"） |
| 宿主未声明对应能力 | `denied`（"宿主未声明 fs.read/fs.write"） |
| 缺少会话上下文 | `denied`（"缺少会话"） |
| 宿主返回错误 | `denied`（能力/会话类）或 `error`（其它） |

## 4. 配置与启用

无配置项。preset 同时启用 `seam-host` 与 `host-helper`；宿主入口（`platform/host/rpc`
或 `ada_chat`）负责把连接绑定成 `host` 服务。
