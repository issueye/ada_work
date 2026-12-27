# seam-host：宿主反向能力契约

> 归属：`plugins/seam/host`（契约 + Registry，无实现）。实现是 `provider/control-rpc` 的
> `HostAdapter`/`Asker`；宿主入口在 `platform/host/rpc`。
> 背景：ADR 0026 用自研 RPC 成为唯一宿主协议，`seam/rpc` 的 `fs/*_text_file`、`terminal/*` 与
> 扩展命名空间门禁随之删除。

## 1. 服务

- 服务名 `host`，插件 id `seam-host`，`plugin.json` 提供 `host`。
- `Registry`：一个进程同时只有一条控制连接，`Set`/`Dispose` 绑定；没有连接时 `Get` 返回 `EUNIMPLEMENTED`。

## 2. 契约

```go
type Capabilities struct {
  ReadTextFile  bool
  WriteTextFile bool
  Extensions    []string // 信息性声明（bot/bot.task/ask/bus/memory/skill 等），不是调用门禁
}

type Client interface {
  Capabilities() Capabilities
  ReadTextFile(ctx, sessionID, path string, line, limit int) (string, error)
  WriteTextFile(ctx, sessionID, path, content string) error
}

type HostInvoker interface { // 可选
  Invoke(ctx, sessionID, method string, params map[string]any, out any) error
}
```

## 3. 线方法（自研 RPC）

| 方法 | 方向 | 说明 |
|---|---|---|
| `fs.read` | agent → 宿主 | `{sessionId,path,line,limit}` → `{text}`；宿主未声明时 `EUNIMPLEMENTED` |
| `fs.write` | agent → 宿主 | `{sessionId,path,content}`；同上 |
| `ask.request` | agent → 宿主 | `ask.Request` → `ask.Answer`（`ask` seam 的通道实现） |
| `notify` | agent → 宿主 | `ask.Notification`，单向 |
| `bot.*` / `bot.task.*` / `bus.*` / `host.memory.*` | agent → 宿主 | 普通扩展方法，`sessionId` 由适配器填入；宿主在 `hello` 里声明扩展名（`bus` 见 `ada_chat/docs/message-bus.md`） |
| `skill.write` | agent → 宿主 | `{sessionId,name,id,description,body}` → `{id,written,existing}`；只写当前会话绑定机器人的私有技能目录，同名不覆盖（`existing=1`）；回顾生成落盘前过生成侧门禁（结构/密钥 PII/同主题近重复，批 C）；宿主在 `hello` 里声明 `skill` 扩展 |
| `skill.list` | agent → 宿主 | `{sessionId}` → `{skills:[{id,name,description,scope}],total}`；只读列当前机器人可见技能（上限 100），回顾判定前注入已有清单防同主题换 id 重复生成；不回正文与宿主路径 |
| `bot.task.*` | agent → 宿主 | 机器人编排：`create/info/assign/list/progress/steer/result/cancel/resolve/stopSession`；leader 身份由会话绑定推导，`assign` 的 `to` 必须是名单成员数字 `botId`（不接受名字），支持 `reuseSessionId` / `branchFromSessionId`；现行口径见 `ada_chat/docs/orchestration.md`，工具面见 [tool-bot-task-helper.md](tool-bot-task-helper.md) |
| `session.permission` | agent → 宿主 | 审批请求/应答（`BindApproval`） |

`terminal/*` **不存在**：ADR 0026 判定它是绕过 shell-guard 的第二条执行路径，且没有消费者。

## 3.1 方法级授权（hostMethods）

TS 插件经 `ada:host.invoke(method, params)` 调扩展方法前，`ada:host`
贡献者在 dispatch 前按清单 `hostMethods` 校验：条目是精确方法名
（`bot.send`）或尾部通配前缀（`memory.*`、`bot.task.*`），通配只许
尾部 `.*`，裸 `*` 非法。**未声明 = 零反向方法，内置插件也不例外**，
没有兼容名单；未声明的方法以 `EDENIED` 拒绝，文案列出已声明条目。
声明 `host:["host"]` 只开放 `ada:host` 入口，不等于可调全部方法；
声明了 `hostMethods` 却没在 `host` 开 `host` 命名空间，清单校验期报错。
安装 consent 与热重载权限扩大判定都覆盖 `hostMethods`；内置插件的
声明覆盖由 `catalog.TestBuiltinTSPluginsDeclareHostMethods` 静态扫描
源码实际调用核对（含冗余声明报错）。宿主侧 `hello` 的 Extensions
仍是信息性声明，不是门禁——门禁在调用方插件的清单一侧。反向方法登记表机制（hello 登记、例外、新增口径）见 [plugin-api-reference.md](plugin-api-reference.md) §3，方法操作表在技能 `references/host-methods.md`。

## 4. 边界

- 路径是宿主视角的绝对路径，不接入 `seam/fs` 链；需要工作区策略的文件操作仍走 `seam/fs`。
- 未声明的能力一律 `EUNIMPLEMENTED`（fail-closed），不静默回退。
- 扩展方法名是普通 RPC 方法名，不再有 `_ada/*` 前缀与 `_meta.ada_chat.extensions` 白名单；调用方授权走清单 `hostMethods`（§3.1）。
