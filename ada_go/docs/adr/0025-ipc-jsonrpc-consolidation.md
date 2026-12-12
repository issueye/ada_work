# ADR 0025:JSON-RPC 2.0 编解码下沉到 `ada_jsrt/ipc`,删除 `provider/jsonrpc2`

- 状态:**已落地(收窄版)**——`ada_jsrt/ipc` 只服务 mmnode 的内部通道,`ada_go` 不引用;见 §7.2
- 日期:2026-12-08
- 复议日期:2027-03-31
- 相关:AGENTS §5.1/§5.3、[rpc-control-layers.md](../rpc-control-layers.md) §1 第 4 层、[mmnode 设计](../../../ada_jsrt/docs/mmnode-design.md) §4.11

## 1. 背景

现在有两份 JSON-RPC 2.0 编解码,而且即将出现第三份:

| 位置 | 行数 | 用途 |
|---|---|---|
| `ada_go/plugins/provider/jsonrpc2` | 400 | RPC 传输层第 4 层(`host/rpc` 的 stdio、`control-rpc`、测试) |
| `ada_chat/internal/rpc/client.go`(内联) | 约 40 行编解码 | 桌面侧 RPC 客户端 |
| `ada_jsrt/ipc`(mmnode 设计新增) | 计划 400 | `mmnode serve` 与父进程的通道 |

三份实现会有三套行上限/`\r\n` 容错/`null` 结果/错误码细节。已经能看到漂移的证据:
`ada_chat` 的 `maxLine = 8 << 20` 是**手抄**的注释(「与 ada_go 的 jsonrpc2 默认值一致」),
它并不引用任何共享常量。

用户决策(2026-12-08):**合并**——把编解码下沉到 `ada_jsrt/ipc`,`ada_go` 的插件改为引用它。

## 2. 决策

1. 在 `ada_jsrt/ipc` 实现唯一的 JSON-RPC 2.0 编解码与连接(`Message`/`Error`/`Conn`/行上限)。
2. `plugins/provider/jsonrpc2` **删除**,其目录下不保留别名包。所有引用改为
   `github.com/issueye/ada_jsrt/ipc`:`host/rpc/serve.go`、`control-rpc`、`control-rpc` 的两个测试。
3. 导出的标识符**逐字保留**(见下表),这样改动是机械替换而不是重写:

| 旧(`jsonrpc2`) | 新(`ipc`) |
|---|---|
| `jsonrpc2.Conn` | `ipc.Conn` |
| `jsonrpc2.New(ctx, rw, opts...)` | 同签名 |
| `jsonrpc2.Message` / `Error` | 同 |
| `jsonrpc2.Handler` | 同 |
| `jsonrpc2.Option(s)` / `WithMaxLine` / `WithNotificationHandler` | 同 |
| `jsonrpc2.Code*` | 同 |
| `Version` / `defaultMaxLine` | `Version` / `DefaultMaxLine`(由私有改公开,`ada_chat` 要用) |

4. **依赖方向不变**:`ada_jsrt` 仍不依赖 `ada_go`;`ada_go` 早已 `require ada_jsrt`,
   这次只是多 import 一个子包,`kernel` 的依赖禁令(§5.1)不受影响——`kernel` 不 import `ipc`。
5. `ada_chat/internal/rpc/client.go` **本期不改**(它是独立 module、自己有行编解码、且不在
   `ada_go` 的依赖面里);但把 `maxLine` 改成引用 `ipc.DefaultMaxLine` 的注释指向本 ADR,
   实际引用留到它下一次动 RPC 时做,避免为常量改一个 module 的依赖。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 两份并存 | `ada_jsrt/ipc` 为 mmnode 写一份,`jsonrpc2` 不动 | 三套编解码、三处行上限;协议细节(容错、上限、错误码)必然漂移,而它们是**安全相关的边界** |
| B. 保留 jsonrpc2 作为别名包 | `provider/jsonrpc2` 里 `type Conn = ipc.Conn` 转发 | 别名包会长期存在,读者仍会以为有两份;而且 `plugin.json` 一致性测试要求目录要么是插件要么在 §5.4 白名单里 |
| C. 下沉到新 module `ada_rpc` | 第 6 个 `go.mod` | 多一层 `replace` 与发布;`ipc` 只服务 `ada_jsrt` 家族,没有第二个消费者 |
| D. 把 `ada_chat` 的客户端也一起换 | 本轮全清 | 它不依赖 `ada_go`,`maxLine` 手抄不影响正确性;为一行常量改 module 依赖收益为负 |

## 4. 影响面

- 删除 400 行 + 一个目录;`ada_jsrt/ipc` 新增约 400 行(预算 450)。
- `ada_go` 侧 3 个文件改 import 路径与限定符名;`control-rpc` 的 30+ 处
  `jsonrpc2.Code*`/`jsonrpc2.Error` 用 `gofmt -r` 或等价重命名一次改完。
- `plugins/provider/jsonrpc2` 不在 `builtins.Plugins()` 里(它没有 `plugin.json`),
  所以删除**不影响** `builtins-dump` 与发布包;`plugins/provider/rpcmap` 是同类「插件旁工具包」,
  它留在原地(语义是 RPC 映射,不是传输)。
- AGENTS §5.1 的依赖禁令表格需要一行说明:`plugins/*` 允许 import `ada_jsrt/ipc`(纯编解码)。
- 门禁:`go build ./...`、`go test -race ./...`、`guard.ps1` 全跑;`ada rpc` 端到端用例
  (`control_rpc_test.go`、`host/rpc` 的 Serve 测试)是这次的主回归。

## 5. 回滚方式

- `git revert` 一个提交;`ipc` 包保留但不被 `ada_go` 引用(mmnode 仍需要它),
  `jsonrpc2` 目录恢复。无数据迁移、无版本约束变化。

## 6. 复议条件

- `ada_chat` 要接 mmnode worker 时,顺带把它的客户端也换成 `ipc`(那就变成三处统一);
- 或出现第二套线格式需求(例如需要 msgpack/二进制帧)时,再评估是否抽象 `Transport` 接口。

## 7. 修订记录

### 2026-12-08(ADR 0026):收窄为「mmnode 内部通道」

ADR 0026 决定用自研 RPC 成为唯一宿主协议 作为宿主协议,`provider/jsonrpc2` 会在其 S4 阶段随
`control-rpc`/`rpcmap` 一起删除。原计划"把 JSON-RPC 2.0 编解码下沉 `ada_jsrt/ipc`、
`ada_go` 引用它"会变成**为即将删除的协议写编解码**,故收窄:

- `ada_jsrt/ipc` 只为 `ada_jsrt/mmnode` 的父子进程通道服务,不再承诺成为 `ada_go` 的依赖;
- `ada_go` 的插件仍不许 import `ada_jsrt/ipc`(AGENTS §5.1 的允许项在 ADR 0026 S4 后删除);
- `provider/jsonrpc2` 不搬去 `ada_jsrt`,而是由 ADR 0026 S4 直接删除;
- `ada_chat` 的 `maxLine` 手抄注释指向本 ADR,等它换自研协议时一并解决。

### 2026-12-09:落地记录(收窄版)

1. **「删 `provider/jsonrpc2`」已由 ADR 0026 S4 提前完成**:它随 `control-rpc`/`rpcmap` 一起删除,
   所以本次没有「改 3 处 import」这一步 —— 那条路径已经不存在了。
2. **`ada_jsrt/ipc` 已实现**(`ipc/ipc.go` + `ipc/conn.go` + 测试),标识符与 §2 第 3 条的表一致
   (`Conn`/`New`/`Message`/`Error`/`Handler`/`Option(s)`/`WithMaxLine`/`WithNotificationHandler`/`Code*`/
   `Version`/`DefaultMaxLine`)。`ada_go` 一行都没有引用它,§2 第 3 条对 `ada_go` 的替换要求自动失效。
3. **两处超出原计划**(按 mmnode 通道的健壮性要求,已写进 mmnode 设计 §4.11.1):
   - `Handler` 收 `Request{ID,Method,Params}` 而不是只收 params —— 取消帧要按 id 对上在途请求;
   - 帧超限/解析失败/版本不符**只回一条诊断帧并继续读**,不再断连;诊断帧不吃 `maxLine`,
     否则「超限」的告警会被上限自己吞掉。
4. **行数**:代码 517 行(conn.go 382 + ipc.go 135),超 §4 写的 450 预算 67 行,
   原因见上一条(诊断帧与续读是原实现没有的语义)。不另立预算例外:本包只服务 mmnode,
   与 `ada_go` 的 §5.3 无关,数字记在这里即可。
5. **`ada_chat` 的客户端仍不换**:§2 第 5 条不变(它是独立 module),等接 worker 时再统一。
