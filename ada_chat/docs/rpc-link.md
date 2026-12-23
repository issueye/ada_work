# RPC 连接（rpc-link）

`ada_go/plugins/ui/rpc-link/` 是桌面内置的纯 UI 插件（`kind:"ui"`，槽位 `page.main`，组件
`RpcLink`，能力 `host.rpclink.get` / `host.rpclink.start` / `host.rpclink.stop`）。从左侧
插件面板的「RPC 连接」进入，**多选桌面已有的机器人**，为每个机器人各开启一个可供移动端
连接的 RPC 入口：

- **局域网直连**：让 `ada rpc` 监听 TCP（等价于每台机器人各一条 `ada rpc ... -listen 地址 [-token 令牌]`）。
- **中继连接**：让电脑端主动连中继并注册房间（等价于每台机器人各一条 `ada rpc ... -relay 地址 -room 房间 [-token 令牌]`）。

## 界面

- 页面列出桌面已有的全部机器人（带工作区）；当前活动会话所属的机器人默认勾选，可继续勾选
  或取消其它机器人。支持多选，已选数量实时显示。
- **局域网**：监听地址默认 `0.0.0.0:17890`（也接受裸端口 `17890`，归一为 `0.0.0.0:17890`）。
  监听非回环地址必须设置访问令牌；只监听 `127.0.0.1` / `localhost` 可免令牌。多选时按机器人
  ID 升序从基础端口依次 +1（第二个机器人用 17891、第三个 17892……；填端口 0 则由系统分别
  分配）。每个机器人实际监听地址会按其 stdout 回显推导手机可填的 `host:port`（`0.0.0.0` /
  `::` 枚举本机非回环单播地址）。
- **中继**：地址按 `host` 或 `host:port` 填（省略端口补 `17900`），基础房间号 1–64 个字符。
  多选时第一个机器人用原房间号，其余使用「基础房间号-机器人ID」，界面逐条展示实际房间号。
- 访问令牌同时用于 `ada rpc` 的 RPC hello 校验与中继握手；令牌保存在
  `<配置目录>/rpc-link.json`（0600），不进日志。中继和局域网提示都明确说明中继为明文 TCP，
  只应放在可信网络或 VPN/SSH 隧道内。
- 运行中隐藏选择/编辑表单，展示「连接结果」：每个机器人的状态（连接中 / 运行中 / 启动失败）、
  PID、手机要填的地址/房间与最近状态；可「停止全部连接」或顶部「刷新状态」。`page.close` 时
  停止 1 秒轮询。每个成功启动的独立进程都按自己的机器人配置运行。

## 后端与生命周期

`cmd/ada_chat/main.go` 创建插件宿主后调用 `host.SetRPCLinkBackend(supervisor)`；
`bot.Supervisor` 的 `RPCLinkInfo` / `RPCLinkStart` / `RPCLinkStop` / `RPCLinkClose`
实现 `plugins.RPCLinkBackend`。`Host.Stop` 与 `Supervisor.Close` 都会回收子进程；
关闭后不允许再启动。

每次启动会：

1. 校验配置（`normalizeRPCLinkConfig`）：LAN 地址/端口与非回环令牌要求、中继地址归一与
   房间校验；同时确认所选机器人的工作区有效，并按机器人 ID 排序；
2. 按机器人数量计算监听端口计划/房间号计划，并把含 `botIds` 的配置持久化到
   `<配置目录>/rpc-link.json`；
3. 为每个机器人各解析同一 `Prefs.RuntimePath` / `ADA_BOT_RUNTIME` 可执行文件，以
   `EffectiveWorkspace(bot)` 为工作目录、`baseEnv(bot)` 为环境（模型供应商/密钥、权限、
   插件停用列表、MCP/定时任务文件、团队插件与技能路径等），执行
   `rpcArgs() + [-listen 地址 | -relay 地址 -room 房间] + [-token 令牌]`；
4. 逐行读取每个子进程的 stdout/stderr：LAN 的 `RPC 服务: tcp://…` 或中继的
   `中继: 已连接中继…` 把该机器人的目标状态置为 `running`；中继失败保持 `starting`
   （`RunAgent` 自己退避重连）；意外退出置为 `error` 并保留最后一行原因。停止时对全部子进程
   Kill 并等各自 `Wait` 回收，再清空目标列表。

`RPCLinkInfo` 的 `state` 是目标聚合状态（`stopped` / `starting` / `running` / `error`），
`running` 表示是否有任意目标进程仍存活；`targets` 是逐机器人状态（含 `running`、`pid`、
`address`/`addresses`、`relay`/`room`、`message`）。一次只允许一轮启动：有目标进程还在运行时
不能再 Start，必须先 Stop；部分目标启动失败时其余目标继续，失败原因保留在对应目标上。
子进程是**独立 `ada rpc` agent**，不是把桌面现有 stdio RPC 连接直接暴露到网络；它使用对应
机器人的工作区、模型、权限和插件配置，但移动端会话不与桌面窗口状态自动同步。桌面退出时
全部连接结束；重启桌面不会自动开启，配置与所选机器人仍在页面回填。

## 宿主服务

| 能力 | 参数 | 返回 |
|---|---|---|
| `host.rpclink.get` | 无 | `RPCLinkInfo`（已有机器人 `bots`、候选 `botId`、配置、逐机器人 `targets`） |
| `host.rpclink.start` | `{botIds:[...], config:{mode, listen?, relay?, room?, token?}}` | `RPCLinkInfo`；校验/启动失败返回错误 |
| `host.rpclink.stop` | 无 | `RPCLinkInfo`（`stopped`，目标列表清空） |

插件宿主只读 UI 快照里的机器人列表；`RPCLinkStart` 在 UI 线程按 `botIds` 取 `*app.Bot` 后，
才允许 `bot.Supervisor` 读取环境、工作区和设置。插件不直接访问 `app.App`。`RPCLinkConfig`
可带 `botIds` 持久化选择；没有选择时界面把当前会话机器人作为默认勾选。

## 测试

- `ada_chat/internal/bot/rpc_link_test.go`：校验规则；端口/房间计划；用当前测试二进制当假的
  `ada rpc` 覆盖 LAN 与中继的参数、环境/工作目录、就绪/停止与失败退出；多选 LAN 的递增端口
  与多选中继的派生房间、配置写盘。
- `ada_chat/internal/ui/rpc_link_test.go`：用替身后端走真实插件装载 + 整页槽位，验证已有机器人
  多选（默认当前会话、再勾第二台）、LAN→停止→中继、令牌透传与返回对话回收 page.main。
- 既有 `TestBuiltinPluginsActuallyLoad` 同时确认插件被内置入口装载。

已知边界：令牌按 `ada rpc` CLI 的约定经 `-token` 传入，因此会出现在对应子进程命令行里；
配置文件为 0600 且输出日志不打印令牌，但本机其它同一用户进程仍可从进程参数看到。
