# RPC 连接（rpc-link）

`ada_go/plugins/ui/rpc-link/` 是桌面内置的纯 UI 插件（`kind:"ui"`，槽位 `page.main`，组件
`RpcLink`，能力 `host.rpclink.get` / `host.rpclink.start` / `host.rpclink.stop`）。页面可
**多选桌面已有机器人**，但这些机器人**聚合在同一个客户端出口下**：局域网只监听一个地址，
中继只使用一个房间，不再按机器人生成端口号或派生房间号。移动端先连接这个客户端，再从
客户端里查看机器人和各机器人的会话目录。

## 界面

- 页面列出桌面已有的全部机器人（带工作区）；当前活动会话所属的机器人默认勾选，可继续勾选
  或取消其它机器人。支持多选，已选数量实时显示。
- **局域网**：只有一个监听地址，默认 `0.0.0.0:17890`（也接受裸端口 `17890`，归一为
  `0.0.0.0:17890`）。监听非回环地址必须设置访问令牌；只监听 `127.0.0.1` / `localhost`
  可免令牌。端口填 0 时由系统分配一个实际端口。就绪后从实际监听地址推导手机可填的
  `host:port`（`0.0.0.0` / `::` 枚举本机非回环单播地址）。
- **中继**：中继地址按 `host[:port]`、`tcp://host[:port]` 或 `tls://host[:port]` 填（省略端口补
  `17900`），归一后保留 `tls://` 前缀；房间号 1–64 个字符。无论选几个机器人，都只连接
  中继的这一个房间。`tls://` 直接对接独立 `ada-relay -tls-cert -tls-key` 的 TLS 端口，
  `host[:port]` / `tcp://` 仍是明文；移动端中继地址同样可填 `tls://`。
- 访问令牌同时用于 `ada rpc` 的 RPC hello 校验与中继握手；令牌保存在
  `<配置目录>/rpc-link.json`（0600），不进日志。界面按最小明文入口提示中继为明文 TCP：
  仅应放在可信网络或 VPN/SSH 隧道内；公网部署请使用独立 `ada-relay` 的 TLS 端口并填写
  `tls://` 地址，TLS 只保护客户端到中继的链路，令牌校验仍保留。
- 运行中隐藏选择/编辑表单，显示一个「客户端出口」状态（启动中 / 运行中 / 启动失败）、
  这一个地址/房间与已包含的机器人列表；可「停止客户端连接」或顶部「刷新状态」。`page.close`
  时停止 1 秒轮询。

## 后端与生命周期

`cmd/ada_chat/main.go` 创建插件宿主后调用 `host.SetRPCLinkBackend(supervisor)`；
`bot.Supervisor` 的 `RPCLinkInfo` / `RPCLinkStart` / `RPCLinkStop` / `RPCLinkClose`
实现 `plugins.RPCLinkBackend`。`Host.Stop` 与 `Supervisor.Close` 都会回收全部资源；
关闭后不允许再启动。

每次启动会：

1. 校验配置（`normalizeRPCLinkConfig`）：单一 LAN 地址/端口与非回环令牌要求、中继地址归一与
   房间校验；同时确认所选机器人的工作区有效，并按机器人 ID 排序；
2. 把含 `botIds` 的配置持久化到 `<配置目录>/rpc-link.json`；
3. 为每个机器人各启动一条 **stdio** `ada rpc` agent：用同一 `Prefs.RuntimePath` /
   `ADA_BOT_RUNTIME` 可执行文件与 `rpcArgs()`（没有 `-listen` / `-relay` 参数），以
   `EffectiveWorkspace(bot)` 为工作目录、`baseEnv(bot)` 为环境（模型供应商/密钥、权限、
   插件停用列表、MCP/定时任务文件、编排插件与技能路径等）；逐机器人 hello 成功后才对外
   开启服务。子进程不占任何端口；
4. 全部就绪后只绑定**一个** `net.Listen("tcp", cfg.Listen)`，或调用 `hostrelay.RunAgent`
   注册**一个** `cfg.Room`。当前手机连接断开后出口继续等待重连；全部 HTTP/中继服务与
   子进程在 Stop/失败时关闭并回收。

`bot/rpc_link_gateway.go` 实现聚合协议。对外仍是同一条 control-rpc 线：

- `client.bots.list` 返回 `[]control.ClientBotInfo`（ID/名称/描述/模型/工作区）；
- `session.list` **读桌面 `App.Sessions`**（经 `App.OnUI` 在 UI 线程取持久化会话，而不是子
  agent 的内存 `session.list` 表）；`SessionInfo.ID = control.JoinClientSessionID(botId, App会话数字id)`，
  `SessionInfo.BotID` 标记归属。这样桌面已有的历史会话才会出现在手机里，刚启动的
  子 agent 也不会因为内存会话表为空而显示 0 条；
- `session.create` 参数带 `botId`，经 `App.NewGatewaySession` 在桌面会话目录里建记录（不改变
  桌面活动的 `ActiveID`、不截走桌面视图），返回 App 会话数字 id 的聚合键；`session.load/prompt/
  inject/cancel/close` 收到聚合键后，用 `App.SessionByID` 找到 `Session.RPCSessionID`，再调用
  该机器人子 agent 的 `session.load` 等——旧桌面会话的文件历史（JSONL）就通过它恢复。
  没有 `RPCSessionID` 的新会话在首次 prompt 时由子 agent `session.create` 创建并写回
  `App.SetSessionRPCID`；prompt 前调 `App.BeginGatewayTurn` 在桌面对应会话里追加 user 消息
  与流式 assistant 占位，prompt 的每个子 agent update 经 `Supervisor.applyControlUpdateToApp`
  回填桌面 Message（工具/思考/用量/注记），结束时 `BotTurnDone`/`BotTurnFailed`；
- 子进程的 `control/update` 事件在 `SessionID` 上换成聚合键后发给当前手机；权限 / 提问的反向
  请求同样替换 `sessionId`，回答按原 request id 返回该机器人。子 agent 的原始 rpcSessionId
  到 App 数字会话聚合键有缓存映射（流式 update 不逐事件回 UI 线程），缓存未命中才
  `App.OnUI` 查一次；
- 桌面自己的 `Supervisor.rpcUpdate` 也会把同一份实时 update 镜像进
  `gateway.forwardGatewayUpdate(bind.BotID,u)`：手机打开一个正在桌面端生成的会话后，能继续
  收到 user/message、assistant/delta、工具、上下文注入与回顾事件，而不是停在 `session.load`
  时的历史快照。手机自己 prompt 的子 agent 路径跳过 user/message 回显，避免重复气泡；
  手机自己发起的 prompt 也会经 `BeginGatewayTurn` + `applyControlUpdateToApp` 落到桌面
  App.Session，桌面端可见同一轮的用户消息、流式回复与工具卡。若该会话此时正在桌面端生成，
  手机端 prompt 会被拒绝并提示等本轮结束（`session.load` 查看不受影响）；
- hello 带访问令牌校验与令牌一致的 `ServerCaps` 并集（公开给「能力」页）；该 hello 不向
  机器人声明桌面专属 host 扩展，避免它调用网关没有代理的反向能力。连接只在 hello
  鉴权通过后发布：发布前出站 update/汇报不推送、反向权限/提问请求 fail-closed
  报错，错误令牌摘掉旧信任，断开即清；无令牌配置也要先 hello 才发布/可用。

`RPCLinkInfo` 的 `state` 是聚合出口状态（`stopped` / `starting` / `running` / `error`），
`running` 表示当前有活动出口（含启动中）；`members` 是已包含的机器人，`address`/`addresses`
或 `relay`/`room` 是唯一出口。一次只允许一轮启动；停止清空成员与出口。子进程仍是独立
`ada rpc` agent（使用对应机器人的工作区、模型、权限、插件与 session-jsonl 目录）。
不把桌面现有 stdio 连接直接暴露到网络：读取旧会话历史时由子 agent 从 JSONL 恢复；手机
打开一个桌面端正在生成的会话时，桌面 `Supervisor.rpcUpdate` 的流式 update 会镜像过来
（桌面端的审批弹窗仍由桌面自己回答，不自动转成手机待确认卡）。桌面退出时全部连接结束；
重启桌面不会自动开启，配置与所选机器人仍在页面回填。

## 宿主服务

| 能力 | 参数 | 返回 |
|---|---|---|
| `host.rpclink.get` | 无 | `RPCLinkInfo`（已有机器人 `bots`、候选 `botId`、配置、`members`、单一 `address(es)`/`relay`/`room`） |
| `host.rpclink.start` | `{botIds:[...], config:{mode, listen?, relay?, room?, token?}}` | `RPCLinkInfo`；校验/启动失败返回错误 |
| `host.rpclink.stop` | 无 | `RPCLinkInfo`（`stopped`，成员与出口清空） |

`RPCLinkStart` 在 UI 线程按 `botIds` 取 `*app.Bot`、读取环境和工作区后，才启动网关。插件
不直接访问 `app.App`。`RPCLinkConfig` 可带 `botIds` 持久化选择；没有选择时界面把当前会话
机器人作为默认勾选。测试可注入 `plugins.RPCLinkBackend` 替身，经真实插件装载验证多选、
单出口、LAN→停止→中继。

## 测试

- `ada_chat/internal/bot/rpc_link_test.go`：用当前测试二进制作为 stdio 的假 `ada rpc`（按
  control-rpc 应答），预置 `App.Sessions` 覆盖「桌面已有会话可见」、`RPCSessionID` → 子 agent
  `session.load` 的历史恢复、唯一 LAN 地址（端口 +1 拨不通）、成员列表、`client.bots.list`、
  聚合会话 id 的 create/load/prompt 与 update 路由、中继同一房间、启动失败状态与配置校验。
- `ada_chat/internal/ui/rpc_link_test.go`：替身后端走真实插件装载与整页槽位，验证默认当前会话
  机器人、再勾第二台、多个机器人共用 1 个出口（无 17891/办公室-2）、停止与返回。
- `ada_mobile/client_hierarchy_test.go`：移动端连接客户端后展示两个机器人及各自会话；按
  机器人新建会话、互不覆盖同名原始 id；同时覆盖 `ada_mobile/internal/ada` 的 `ListBots`。

已知边界：令牌按 `ada rpc` CLI 的约定经 `-token` 传入（当前聚合网关只在 hello 参数里校验，
不经命令行）；配置文件为 0600 且日志不打印令牌。内嵌 `ada relay` 只有明文 TCP；公网请
用独立 `ada-relay` 的 TLS 端口与 `tls://` 地址（见 `ada_go/docs/relay-server.md`）。
