# M5 安全(第二刀:seam/shell)

> 契约来源:[seam-api-security.md](seam-api-security.md) §4。本页记录**已实现子集**、偏差与边界。
> `Command.Dir` 的 `/workspace` 可由 [workspace-plugin.md](workspace-plugin.md) 托管；cwd 限制仍不是 OS 级沙箱。
> `Open`(交互式会话)已随 **ADR 0024** 落地(2026-12-09):`Session` 契约 + `shell-local` 实现 + 4 个 policy 直通/观察,见 §6.1。

## 1. 范围

```
plugins/seam/shell/             契约:Command / Result / Chunk / Env / Session / Chain / seam 插件
plugins/provider/shell-local/   实现:无 shell 直接 exec、受管环境、超时、输出上限、流式、交互式会话(Open)
plugins/policy/shell-guard/     策略:只读白名单、shell 模式默认拒绝
```

装配关系与 fs 一致:`seam-shell` 提供 `*shell.Chain`;provider `Install` 实现;policy `Decorate`;消费者 `Get` 得到组装后的 `Shell`。

## 2. 契约要点(已实现)

| 类型/字段 | 说明 |
|---|---|
| `Command.Program` | 程序名/路径,**不含空白**;`echo; rm -rf` 这类串被拒绝(不交给 shell) |
| `Command.Args` | 直接 exec 参数,不经 shell 解析 |
| `Command.Dir` | 虚拟路径(`/workspace`、`/tmp`);`/host/<宿主绝对路径>` 默认关闭,仅完全权限打开;越界拒绝;缺省为 workspace 根 |
| `Command.Env` | 宿主变量快照只含受管变量(白名单 ∩ 宿主 + `ADA_*`);调用方显式传入的键值只作用于本次命令,但 `shell-guard` 会拒绝加载器/解释器/启动钩子类变量(`LD_PRELOAD`、`NODE_OPTIONS`、`GIT_SSH_COMMAND`、`PATH` 等);TEMP/TMP/TMPDIR 固定回工作区 `.ada_tmp` |
| `Command.Timeout` | 超时强制:缺省 120s 宿主默认上限;上限 30m,给过大钳制到上限(不报错、不无限等待),实际值进 `Result.Timeout` 明示(更长请走 jobs);`Open` 可传 `NoIdleTimeout(-1)` 表示不设空闲上限——PTY/交互长驻会话除外口径,总时长归调用方 ctx |
| `Result.Timeout` / `Result.TimedOut` | 实际生效超时上限(默认/钳制后)与是否因超时终止;超时结果仍带 `Duration`(已运行)与输出尾段,`ETIMEOUT` 文案明示上限/已运行/进程树已杀/不要原样重试,不带 `context canceled` 错误链 |
| `Command.Shell` | 默认 false;true 需要 `allowShell` 授权,否则 `EDENIED` |
| `Result.Facts` | 本次实际约束;未接沙箱时 `Enforced=false`,结果如实反映 |
| `Result.Truncated` | 输出超限(默认 4 MiB,可配)时置 true,命令被终止 |
| `Stream` | 按 pipe 读取块回调(**≤64 KiB**),同步回调形成回压;回调失败 → 终止命令 |
| `Open` | 交互式会话:`Session.Write/Read` 双向字节流,`Stderr()` 有界尾部(4 KiB);`Command.Timeout` 是**空闲上限**;`cmd.Stdin` 必须为空 |

## 3. 安全不变量(实现侧)

- **无 shell 默认**:`exec.CommandContext(program, args...)`,程序名有空白直接拒绝。
- **环境净化**:子进程 `Env` 的宿主部分只含受管变量;宿主 `SECRET`/未声明变量不可见(调用方显式传入的键值除外)。变量名匹配在
  Windows 上大小写不敏感;`PATH`/`PATHEXT` 缺失时补系统默认值(不覆盖显式值)。
- **命令级 env 拒绝表**:`shell-guard` 默认拒绝加载器/解释器/启动钩子类环境变量
  (`defaultDenyEnv`),`denyEnv` 可追加/显式空数组关闭;加载器注入不再是一条绕过白名单的执行路径。
- **超时终止**:`context.WithTimeout` + 显式 `terminate`;POSIX 用进程组杀整棵树,Windows 用 Job Object 整棵终止,不留孤儿。同步/异步/background 各形态同口径(默认上限+钳制+结构化超时结果),PTY/交互长驻会话(`Open`+`NoIdleTimeout`)除外明示。
- **输出上限**:收集器截断并取消命令;超限返回 `Truncated=true`(不是静默截断)。
- **工作目录**:虚拟路径解析,`..`/反斜杠/NUL/未知根拒绝。`Dir` 走 `/host/...` 时:
  工作区内的路径交回 `/workspace` 解析(保留符号链接检查);根外目录只在 `allowHost`
  打开(完全权限)时放行,其它档位明确 `EDENIED`,不退化成 git/命令自身的错误。
- **非零退出不是错误**:退出码是结果的一部分;seam 错误只表示「没跑起来/被拒绝/超时」。

## 4. 偏差与边界(诚实记录)

1. **Windows 进程树已接 Job Object**(`process_windows.go`:CreateJobObject + KILL_ON_JOB_CLOSE),
   POSIX 用 `Setpgid` + `kill(-pgid)`;另加 `exec.Cmd.WaitDelay=2s`,避免进程退出后管道被残留子进程拖住
   (`TestTimeout` 曾在整机负载下偶发 6s,现已降低该风险)。
2. **`Facts` 是 shell 本地类型**:sandbox seam 已落地,但 `Facts` 还没有从 `sandbox.Facts` 回填,
   `Enforced` 恒为 false、`Backend="none"`;设计要求的「Facts 来自 sandbox」未满足。
3. **没有事件**:`shell/start`、`shell/exited`、`shell/denied` 尚未发出(观测/审计缺口)。
4. **命令级 env 由 `shell-guard` 的白名单式拒绝表约束**:默认拒绝加载器/启动钩子变量,
   但还不是独立的 `shell-env` 策略文件;普通配置变量(TOKEN 等)仍按“调用方负责”放行。
5. **沙箱判定已接到 `sandbox.Resolve`**:`shell-guard` 先问 sandbox(操作/程序),再做 shell 门与白名单;程序级 jail 仍靠 OS 级后端(未实现)。
6. **能力位可选、审批已实现**:注入 `caps` 服务时,`shell-guard` 要求 principal + `exec` 能力(fail-closed);`approval` 升级已有;`allowShell` 仍是配置开关。
7. **流式顺序**:stdout/stderr 由两个 reader 并发推送,`Seq` 只保证每路递增,不保证两路全序。
8. **后台任务**:超过 30s 的命令被拒绝(未接 jobs seam)。
9. **Windows 路径特性只覆盖常见路径**:`/host` 支持盘符绝对路径(UNC 未支持);`Dir` 的符号链接
   已解析并校验 root(`TestDirSymlinkEscape`);完全权限的根外 `Dir` 不做符号链接限制(与文件访问一致)。
10. **Windows 环境变量名大小写与 PATH 兜底**:系统环境块常见写法是 `Path`/`SystemRoot`,而白名单按
    `PATH`/`SYSTEMROOT` 书写;实现按大小写不敏感匹配,避免整条 PATH 被丢弃导致
    `where`/`git`/`curl` 等外部命令全部「不是内部或外部命令」。若父进程完全没有 PATH/PATHEXT
    (被启动器/快捷方式裁剪),补 `%SystemRoot%\System32` 等系统目录与默认扩展名,但**不覆盖**
    显式 PATH——环境净化仍是策略默认值。

### 4.1 脱敏限制

`shell-redact`(模式表来自 `platform/redact`,与 `fs-redact` 共用)按**块**脱敏:若密钥被拆到两个流式块里仍可能漏;完整结果(stdout/stderr)在结束时统一脱敏。

### 4.2 `shell/observe` 事件

`policy/shell-observe` 在每次 Run/Stream 后 `Emit("shell/observe", payload)`:

| 字段 | 类型 | 说明 |
|---|---|---|
| `op` | string | `run` / `stream` / `open`(会话结束记一次) |
| `program` | string | 程序名;**不含 args**(参数可能含 secret) |
| `exit` | int | 退出码 |
| `bytes` | int64 | stdout+stderr 字节数 |
| `durationMs` | int64 | 执行耗时(毫秒) |
| `plugin` | string | 调用者插件 id |
| `error` | string | 失败文本(成功时缺省) |

观察不是门禁:`shell-guard`/`caps-gate` 的拒绝也会被记录(observe priority=250 最外层)。

## 5. 测试矩阵

| 场景 | 用例 |
|---|---|
| 基本执行:输出/退出码/耗时/Facts | `shelllocal.TestRunEcho` |
| 环境净化(宿主未受管变量不可见)与显式 env 注入 | `shelllocal.TestEnvIsolation` |
| Windows 变量名大小写(`Path`/`SystemRoot`) | `shelllocal.TestManagedEnvWindowsNameCase`、`TestRunSeesMixedCasePath` |
| PATH/PATHEXT 缺失时补系统默认值 | `shelllocal.TestManagedEnvWindowsPathFallback`、`TestManagedEnvWindowsPathKept` |
| `Program` 含空白拒绝 | `shelllocal.TestRejectsProgramWithSpace` |
| 超时(`ETIMEOUT`)且及时返回 | `shelllocal.TestTimeout` |
| 输出上限截断 | `shelllocal.TestOutputTruncation` |
| 流式 chunk + 汇总 | `shelllocal.TestStream` |
| `Shell=true` 默认拒绝 | `shelllocal.TestShellModeDenied` |
| 非零退出码是结果不是错误 | `shelllocal.TestNonZeroExit` |
| `Dir` 越界拒绝 | `shelllocal.TestDirEscape` |
| `/host` 工作目录:工作区内可进、根外默认拒绝、AllowHost 后放行 | `shelllocal.TestHostDir` |
| 只读白名单 / shell 授权 / 内核装配 / 无 provider | `shellguard.TestReadOnlyAllowlist`、`TestShellFlag`、`TestKernelIntegration`、`TestKernelWithoutProvider`、`TestProviderRequiresWorkspace` |
| 会话与一次性命令判定一致 / 空闲超时杀树 | `shellguard.TestOpenSameGateAsRun`、`shelllocal.TestSessionIdleTimeout`、`shelllocal.TestSessionEcho`、`shelllocal.TestSessionKill`、`capsgate.TestShellOpenAuthorization`、`shellobserve.TestObservesOpen`、`shellredact.TestOpenPassesThrough`;主动停止不重启见 `keeper.TestKeeperStopCancelsRestart`(已有) |

## 6. 下一步

1. `sandbox` seam + probe(landlock/bwrap/Job Object),让 `Facts` 真正回填;Windows 用 Job Object 杀树。
2. `shell/start`/`shell/exited`/`shell/denied` 事件与审计。
3. `policy/shell-env` 独立装饰器(env 过滤从 provider 移出)。
4. `seam/jobs`:长任务、后台、交互。
5. ~~caps broker~~ 已实现(可选注入);下一步把 `allowShell` 也纳入授权流程。
6. ✅ **`Open` 交互式会话**(ADR 0024,已实现 2026-12-09):接口 + `shell-local` 实现 + 4 个 policy 直通/观察;
   第一个消费者是 `ada_jsrt` 的 `mmnode serve`(父子 IPC)。注意它改的是公开接口,
   实现与装饰器必须同批改完,否则编译失败。

### 6.1 交互式会话(ADR 0024,已实现)

| 项 | 约定 |
|---|---|
| 形态 | `Shell.Open(ctx, cmd) (Session, error)`;`Session` = `Write/Read/Stderr/Wait/Kill/Close` |
| 与 `Run/Stream` 的差别 | 双向、长存活、由调用方分帧;不是「能力更强」 |
| 门禁 | 与 `Run` **同一个** `check`(sandbox → caps → shell 门 → 白名单 → 审批),不复制 |
| 时限 | `Command.Timeout` = **空闲上限**(连续无读写才判超时);`NoIdleTimeout(-1)` 取消空闲上限(只用于 Open);总时长归调用方 ctx |
| 输出 | 不适用 4 MiB 整包上限;`Stderr` 保留 4 KiB 尾部 |
| 脱敏 | `shell-redact` **透传**(字节级正则会改坏分帧);调用方在自己那层脱敏 |
| 空闲实现 | `shell-local` 用 `time.Timer` 在每次读写成功时 Reset;超时先 `terminate` 整棵树,`Wait` 返回 `ETIMEOUT` |
| 实现细节 | `prepare`(校验/目录/env/shell 展开)由 `Run/Stream/Open` 共用一份;`Open` 用 `StdinPipe/StdoutPipe/StderrPipe`,stdout 由单个泵线程进 channel(64 KiB × 16)供 `Read` 消费 |
| 观测 | `shell-observe` 在会话结束时记一条 `op=open`(`exit/duration/bytes/plugin` 与一次性命令同字段);`Close` 与 `Wait` 只记一次 |
| 重启 | 不在 provider:崩溃后的退避/熔断归桌面宿主的进程管理器(`ada_chat` 的 `Supervisor`/`Keeper`) |

## 7. 验证命令

```powershell
go test -race -count=1 ./plugins/...
go test -race -count=1 ./...
pwsh scripts/guard.ps1
```
