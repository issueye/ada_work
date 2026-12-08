# ADR 0024:seam/shell 增加交互式 stdio(Open/Session),不新增 seam/worker

- 状态:**已接受**(2026-12-09 落地;实施记录与预算超限见 §7)
- 日期:2026-12-08
- 复议日期:2027-03-31
- 相关:AGENTS §5.1/§5.3/§12、[seam-api-security.md](../seam-api-security.md) §4、[seam-shell.md](../seam-shell.md)、[mmnode 设计](../../../ada_jsrt/docs/mmnode-design.md) §4.11

## 1. 背景

`ada_jsrt` 新增的 `mmnode`(只跑 TS 的迷你运行时)需要一个**父子进程通道**:父进程(agent)
发请求、子进程跑 TS 并回调父侧能力。`mmnode` 侧已经有 `mmnode serve`(JSON-RPC 2.0 NDJSON
over stdio)。缺的是父侧:**谁去 spawn 这个进程、谁给它接线**。

现状只有两条路,都不合适:

1. `seam/shell` 的 `Run`/`Stream` 是一次性的:要么整包输出,要么单向推 chunk。**没有写回 stdin
   的通道**,无法承载「请求/响应/通知」;
2. 换个插件自己 `os/exec`,就绕过了 `shell` 门、白名单、caps、审批与审计——违反 AGENTS §4 #6
   (出现第二条不受控路径)与 §5.6。

用户决策(2026-12-08):**给 `seam/shell` 加「交互式 stdio」形态**,不新增 `seam/worker`。

## 2. 决策

在 `seamshell.Shell` 上新增一个方法,与 `Run`/`Stream` 并列:

```go
// Session 是一条双向存活的外部程序会话(交互式 stdio)。
//
// 与 Run/Stream 的区别:Run/Stream 是「一次调用、整包或单向流」;Session 有可写 stdin,
// 调用方按自己的协议分帧。谁分帧、帧多大、超时多久属于调用方,seam 只保证字节流与生命周期。
type Session interface {
	// Write 写 stdin;实现必须尊重 ctx 与内部写超时,不能无限阻塞。
	Write(ctx context.Context, p []byte) (int, error)
	// Read 读 stdout 的下一段(不保证与写对齐);EOF 返回 io.EOF。
	Read(ctx context.Context, p []byte) (int, error)
	// Stderr 是已攒下的 stderr 尾部(有界),用于失败诊断。
	Stderr() []byte
	// Wait 等进程退出;ctx 取消/超时返回 error,进程由实现终止。
	Wait(ctx context.Context) (Result, error)
	// Kill 立即终止整棵进程树(幂等)。
	Kill() error
	// Close 释放管道与句柄;不隐式 Kill,调用方决定顺序。
	Close() error
}

type Shell interface {
	Run(ctx context.Context, cmd Command) (Result, error)
	Stream(ctx context.Context, cmd Command, onChunk func(Chunk) error) (Result, error)
	// Open 启动一条会话;cmd.Stdin 必须为空(交互式没有初始输入)。
	Open(ctx context.Context, cmd Command) (Session, error)
	Env() Env
}
```

配套约束(写进契约,实现必须遵守):

| 项 | 约定 |
|---|---|
| 门禁 | `Open` 与 `Run` 走**同一套**判定:`sandbox.Resolve(shell.exec)` → caps(`exec`)→ shell 门 → 白名单 → 审批。`shell-guard` 的 `check` 被两条路径共用,不复制 |
| 环境 | 与 `Run` 相同的受管 env(`Env()` 注册表) |
| 时限 | `cmd.Timeout` 解释为**空闲上限**:连续 `Timeout` 没有任何读写则视为超时(默认 120s),而不是总时长——交互式进程的生命周期本来就长;总时长由调用方的 ctx 控制 |
| 输出 | `Run`/`Stream` 的 4 MiB 整包上限**不适用于** `Session`(它不攒 stdout);`Stderr` 保留有界尾部(默认 4 KiB) |
| 脱敏 | **不对会话做字节级脱敏**。`shell-redact` 的正则替换会把分帧的 JSON 改坏(引号/转义被替换),订阅规范改为:调用方只把**结构化通知**交给 `mmnode/log`,在那一层脱敏 |
| 观测 | `shell-observe` 对 `Open` 发 `shell/start`,`Wait/Close` 发 `shell/exited`(带 exit/duration/bytes),与一次性命令同一事件名与字段 |
| 进程树 | 与 `Run` 一致:超时/取消/`Kill` 杀整棵树(POSIX `Setpgid`、Windows Job Object) |

改动面(全部因为接口 +1 方法而必须补实现):

| 位置 | 改动 |
|---|---|
| `plugins/seam/shell` | 接口 + `Session` 类型 + 错误码复用;224 → 约 290 行(预算 400) |
| `plugins/provider/shell-local` | `Open` 实现(`StdinPipe`/`StdoutPipe`/`StderrPipe` + 空闲计时 + `terminate`);628 → 约 720 行(预算 800) |
| `plugins/policy/shell-guard` | `Open` 复用 `check`;约 +15 行 |
| `plugins/policy/caps-gate` / `shell-redact` / `shell-observe` | `Open` 直通或观察;各 +10~20 行(redact 只透传,见上表) |
| 测试 fake | `fakeShell` 补 `Open`(2 处 + bridge 的 1 处) |
| `docs/seam-api-security.md` §4.1 / `docs/seam-shell.md` | 契约与实现状态 |

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 新增 `seam/worker` | 独立契约 `Spawn/Call/Notify/Close`,`shell` 完全不动 | 契约更干净,但要新增一个 seam + provider + policy + 契约文档,而 `worker` 的本质就是「一条受管的子进程 + 双向字节流」,与 shell 的命令执行是同一件事;两条 seam 会让「外部程序」出现两种门禁 |
| B. 用 `Stream` 的回调反写 | `onChunk` 里返回要写入的字节 | `Stream` 的回调是 **pull**(谁消费谁慢),不是 push;而且 `onChunk` 返回 error 语义是「终止命令」,塞写回会让失败语义搅在一起 |
| C. `provider/mmnode-worker` 自己 `os/exec` | provider 内直接起进程 | 绕过 `shell` 门/白名单/caps/审批/审计,出现第二条不受控路径(AGENTS §4 #6);而且 `sandbox.Resolve` 只有 shell 策略在调 |
| D. 只做 inproc(不开进程) | `mmnode.Serve` 嵌入宿主 | 拿不到「崩溃隔离」,而崩溃隔离正是这次的首要动机(见 mmnode 设计 §4.11「为什么需要」) |

## 4. 影响面

- `seamshell.Shell` 是**公开接口**,加方法是破坏性变更:仓库内 6 个实现/装饰器 + 3 处测试 fake
  必须同批改完,否则编译失败(这是好事:不会有实现静默漏掉门禁)。
- 预算:`seam/shell` 290/400(实际 255,**未超**)、`shell-local` 720/800(实际 **1163**,超了,**见 §7 的例外申请**)。
- 门禁不变:`guard.ps1` 的红词/依赖/预算检查照跑;`ada inspect --chain` 快照会多出 `Open`
  直通的链路记录,需同步快照。
- 无新依赖、无新协议、无数据迁移。

## 5. 回滚方式

- 删除 `Shell.Open`/`Session` 与 `shell-local` 的实现、4 个 policy 的 `Open` 分支、3 处 fake;
  `mmnode` 退回 inproc-only(设计文档 §4.11 的 stdio 传输关闭)。
- 无持久化数据,`git revert` 即可;若已发布 `mmnode serve`,它本身仍可用(只是父侧改成嵌入)。

## 6. 复议条件

- 出现第二个需要「受管交互式子进程」的消费者(例如 `jobs` 的交互升级),把本契约抽成 `seam/worker`
  更划算时;
- 或会话数/字节数配额需要在**策略层**统一(而不是调用方自理)时。

## 7. 实施记录(2026-12-09)

### 7.1 落地内容

| 位置 | 改动 |
|---|---|
| `plugins/seam/shell` | `Session` 接口 + `Shell.Open` + `SessionStderrBytes=4 KiB`;255 行(预算 400) |
| `plugins/provider/shell-local` | 新增 `invocation.go`(共用 prepare:校验/目录/env/shell 展开)与 `session.go`(`Open` + 空闲计时 + stderr 尾部 + stdout 泵);`Run/Stream` 改为走同一份 prepare |
| `plugins/policy/shell-guard` | `Open` 复用同一个 `check`(sandbox → caps → shell 门 → 白名单 → 审批) |
| `plugins/policy/caps-gate` | `shellGate.Open` 复用 `judge`(exec 能力) |
| `plugins/policy/shell-observe` | `Open` 包一层 `observedSession`:结束时记一条 `op=open`,`Close`/`Wait` 只记一次 |
| `plugins/policy/shell-redact` | `Open` 只透传(不做字节级脱敏,见 §2 脱敏一栏) |
| 测试 fake | `shell-guard`/`caps-gate`/`shell-observe`/`shell-redact`/`bridge` 五处补 `Open` |
| 契约文档 | [seam-api-security.md](../seam-api-security.md) §4.1/§4.2/§4.5、[seam-shell.md](../seam-shell.md) §2/§4.2/§5/§6.1 |

### 7.2 实现时定下的细节(契约未写死的部分)

1. **stdout 走泵 + channel**:`Session.Read` 必须能被 ctx 打断,而管道读不能设 deadline;
   所以由一个泵 goroutine 把 stdout 切成 ≤64 KiB 块投到 channel(16 块 ≈ 1 MiB),
   `Read` 从 channel 取并就地拷进调用方的 buffer。`Read` 可重入(内部有缓冲),
   并发 `Read` 由 mutex 串行。
2. **写不可取消**:`Write` 用「goroutine 写 + select ctx」,ctx 结束只保证调用方不再等;
   底层写可能仍在飞,由下一次 `Close/Kill` 收尾。`writeMu` 保证不交错。
3. **空闲计时**:`time.Timer` 在每次成功读/写后 Reset;超时先 `terminate` 整棵树,
   `Wait` 返回 `ETIMEOUT`(非零退出码仍不算 error)。
4. **stderr 只要尾部**:4 KiB 环形缓冲,失败诊断用;不参与协议。
5. **观测只记一条**:一次性命令的 Run/Stream 是「一次调用」，会话是「一段存活」;
   订阅方拿到的 `op=open` 记录带 exit/duration/bytes,与 run/stream 同字段。

### 7.3 预算例外申请

`shell-local` 实际 **1163** 行(预算 800,超 45%):

| 文件 | 行数 | 说明 |
|---|---|---|
| `shell_local.go` | 646 | Run/Stream/输出收集/环境/managedEnv(原有,重构掉 prepare 后略降) |
| `session.go` | 344 | Open + 会话:stdout 泵、空闲计时、写/读的 ctx 语义、进程收尾 |
| `invocation.go` | 66 | Run/Stream/Open 共用的准备路径 |
| `process_*.go` | 107 | 进程树终止(平台相关,原有) |

申请:**`shell-local` 预算改为 ≤ 1250 行**(复议日期与本文档一致:2027-03-31)。
理由:会话形态不是「再加一个方法」——它要同时管泵、空闲计时、双向 ctx 语义与进程树,
把其中任何一块挪走都会让「门禁只有一条路径/准备只有一份」失效(拆目录不算拆分,AGENTS §5.3)。
替代方案(否决):把会话实现挪到 `provider/mmnode-worker`——那会让 shell 门禁出现第二条路径,
正是本文档 §3 方案 C 否决的做法。