# RPC 连接（rpc-link）

`ada_go/plugins/ui/rpc-link/` 是桌面内置的纯 UI 插件（`kind:"ui"`，槽位 `page.main`，组件
`RpcLink`，能力 `host.rpclink.get` / `host.rpclink.start` / `host.rpclink.stop`）。从左侧
插件面板的「RPC 连接」进入，把当前机器人的配置变成一个可供移动端连接的 RPC 入口：

- **局域网直连**：让 `ada rpc` 监听 TCP（等价于 `ada rpc ... -listen 地址 [-token 令牌]`），
  手机端用「局域网模式」填地址与访问令牌。
- **中继连接**：让电脑端主动连中继并注册房间（等价于 `ada rpc ... -relay 地址 -room 房间
  [-token 令牌]`），手机端用「中继模式」填同一个中继地址、房间号与令牌。

## 界面

插件页默认把**当前活动会话所属的机器人**作为目标；切换会话会更新候选机器人。已开启的
服务仍属于启动时的目标（页面显示「正在提供：……」），停止后才能更换目标或模式。

- 局域网：监听地址默认 `0.0.0.0:17890`（也接受裸端口 `17890`，归一为 `0.0.0.0:17890`）。
  监听非回环地址必须设置访问令牌；只监听 `127.0.0.1` / `localhost` 可免令牌。启动后从
  实际监听的地址推导手机可填的 `host:port`（`0.0.0.0` / `::` 枚举本机非回环单播地址）。
- 中继：地址按 `host` 或 `host:port` 填（省略端口补 `17900`），房间号 1–64 个字符。
- 访问令牌同时用于 `ada rpc` 的 RPC hello 校验与中继握手；令牌保存在
  `<配置目录>/rpc-link.json`（0600），不进日志。中继模式及监听局域网的提示都明确说明
  中继当前是明文 TCP，只应放在可信网络或 VPN/SSH 隧道内。
- 运行中隐藏编辑表单，展示「运行中 / 启动中 / 中断」、PID、手机要填的地址/房间与最近
  状态；有「停止连接」和顶部「刷新状态」。`page.close` 时停止 1 秒轮询。

## 后端与生命周期

`cmd/ada_chat/main.go` 创建插件宿主后调用 `host.SetRPCLinkBackend(supervisor)`；
`bot.Supervisor` 的 `RPCLinkInfo` / `RPCLinkStart` / `RPCLinkStop` / `RPCLinkClose`
实现 `plugins.RPCLinkBackend`。`Host.Stop` 与 `Supervisor.Close` 都会回收子进程；
关闭后不允许再启动。

每次启动会：

1. 校验配置（`normalizeRPCLinkConfig`）：LAN 地址/端口与非回环令牌要求、中继地址归一与
   房间校验；
2. 持久化配置到 `<配置目录>/rpc-link.json`；
3. 用与普通机器人相同的 `Prefs.RuntimePath` / `ADA_BOT_RUNTIME` 解析运行时可执行文件，
   以 `EffectiveWorkspace(bot)` 为工作目录、`baseEnv(bot)` 为环境（模型供应商/密钥、权限、
   插件停用列表、MCP/定时任务文件、团队插件与技能路径等），执行
   `rpcArgs() + [-listen 地址 | -relay 地址 -room 房间] + [-token 令牌]`；
4. 逐行读取子进程 stdout/stderr：LAN 的 `RPC 服务: tcp://…` 或中继的 `中继: 已连接中继…`
   把状态置为 `running`；中继连接失败保持 `starting`（`RunAgent` 自己退避重连）；意外
   退出置为 `error` 并保留最后一行原因。用户停止则等 `Wait` 回收后置为 `stopped`。

状态值是 `stopped` / `starting` / `running` / `error`；`running` 布尔表示进程仍存活
（含 `starting`）。一次只允许一个连接；停止保留配置与上一次的目标机器人信息。
子进程是**独立的 ada rpc 进程**，不是把桌面宿主的 stdio RPC 连接直接暴露到网络；它使用
当前机器人的工作区、模型、权限和插件配置，但移动端会话不与桌面窗口的会话状态自动同步。
桌面退出时连接结束；重启桌面不会自动开启，配置仍在页面里回填。

## 宿主服务

| 能力 | 参数 | 返回 |
|---|---|---|
| `host.rpclink.get` | 无 | `RPCLinkInfo`（候选机器人、后端状态、手机地址等） |
| `host.rpclink.start` | `{botId, config:{mode, listen?, relay?, room?, token?}}` | `RPCLinkInfo`；校验或启动失败返回错误 |
| `host.rpclink.stop` | 无 | `RPCLinkInfo`（`stopped`） |

插件宿主只读 UI 快照里的当前会话/机器人；`RPCLinkStart` 在 UI 线程取到 `*app.Bot` 后，
才允许 `bot.Supervisor` 读取环境、工作区和设置。插件不直接访问 `app.App`。

## 测试

- `ada_chat/internal/bot/rpc_link_test.go`：校验规则；用当前测试二进制当假的 `ada rpc`
  覆盖 LAN 与中继的参数、环境/工作目录、就绪/停止与失败退出；LAN 地址与设置写盘。
- `ada_chat/internal/ui/rpc_link_test.go`：用替身后端走真实插件装载 + 整页槽位，验证
  默认值、LAN 启动后展示手机地址、停止后切中继、令牌透传与返回对话回收 page.main。
- 既有 `TestBuiltinPluginsActuallyLoad` 同时确认插件被内置入口装载。

已知边界：令牌按 `ada rpc` CLI 的约定经 `-token` 传入，因此会出现在本机进程命令行里；
配置文件为 0600 且输出日志不打印令牌，但本机其它同一用户进程仍可从进程参数看到。
