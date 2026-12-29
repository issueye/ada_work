# shell-helper:把 shell seam 暴露成模型工具(TS 实现)

`plugins/tool/shell-helper` 属于 **tool 插件**,当前用 **TypeScript** 实现:它把 `seam/shell`
的命令执行映射成模型可调用的 `run_shell`。启用它是「agent 可以执行命令」的唯一显式开关;
是否真的允许某条命令、在哪个目录、能跑多久,由 shell 实现与策略(`shell-guard`、`sandbox`、
可选的 `approval`/`caps`)决定。本插件不做白名单、审批或沙箱判断。

Go 版本已删除:插件目录只保留 `plugin.json` 与 `plugin.ts`,由 esbuild 编译、moejs 执行。

## 配置

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `program` | Windows `powershell.exe`;其他 `/bin/sh` | 执行命令的 shell 程序,必须无空白;经 `shell-local` 的 Program 校验 |
| `args` | Windows `["-NoLogo","-NoProfile","-NonInteractive","-Command"]`;其他 `["-c"]` | 传给 shell 程序的固定前缀,命令本身作为下一个参数 |
| `maxTimeoutSeconds` | 120,上限 1800 | 单条命令允许的最长秒数;工具参数可再缩短 |

默认 shell 由宿主注入的 `__adaOS` 决定(`ada:shell` 的 `platform()`),preset 仍可覆盖
`program`/`args`。Windows 优先使用系统自带的 `powershell.exe`：固定加上
`-NoLogo -NoProfile -NonInteractive -Command`，不加载用户配置、不等待交互输入；其他平台用
`/bin/sh -c`。
发布脚本在 Windows 也使用同一组 PowerShell 参数;早期 release preset 覆盖为 `cmd.exe /C`,
与工具说明不一致(模型按 PowerShell 语法写的命令在 cmd 下必然失败),现已统一。
`background-helper` 的宿主默认解释器同样改为这组 PowerShell 参数,不再回落到 `cmd.exe /C`。
命令形态是 `program + args + command`,例如 Windows 上实际执行:

```text
powershell.exe -NoLogo -NoProfile -NonInteractive -Command echo probe-ok
```

因此管道、重定向由 shell 解析。工作目录通过 seam 的虚拟路径传递:留空是 `/workspace`,
相对目录会变成 `/workspace/<dir>`;`shell-local` 会把它解析到工作区真实路径并校验符号链接。

## 为什么需要扩展 moejs / bridge

旧 `ada:shell` 只有 `run(program,args,dir)`:

- 固定 30s 超时;
- 只返回 stdout 字符串;
- 非零退出直接抛错,工具无法拿到退出码;
- `ctx.tool` 没有超时参数,脚本工具无法设置 `ToolDef.Timeout`;
- 脚本工具只能返回字符串,不能声明 `denied`/`error`/`timeout`、`Details` 或 `Terminate`。

本次扩展了执行层,而不是把 shell 逻辑塞回 Go:

| 扩展点 | 位置 | 作用 |
| --- | --- | --- |
| `Host.ShellExec` | `ada_jsrt/jsrt` | 新增 `__adaHost.shellExec(program,args,dir,options)` |
| `ada:shell.exec` | `platform/bridge` | 返回 `{stdout,stderr,exitCode,truncated,durationMs,enforced,backend,mode}` |
| `ada:shell.platform()` | `platform/bridge` | 暴露宿主 `GOOS`,供 TS 选择默认 shell |
| `ctx.tool.spec.timeoutMs` | `ada_jsrt/jsrt` + `platform/bridge` | 映射为 `tools.ToolDef.Timeout` |
| 结构化工具结果 | `platform/bridge` | JS 返回 `{status,content,details,terminate}` 时映射为 `tools.Result` |

`ada:shell.run` 保持旧契约,已有 `git-helper`/`command-helper` 不受影响。

## 工具参数

| 参数 | 必填 | 说明 |
|---|---|---|
| `command` | 是 | 要执行的命令,经本机 shell 解析,支持管道与重定向 |
| `title` | 是 | 给这次命令起的简短卡片标题;只用于工具卡片展示,不参与执行。必须非空，缺失或空白时工具在启动命令前报错 |
| `dir` | 否 | 相对工作区的目录;留空表示工作区根目录 |
| `timeoutSeconds` | 是 | 最长运行秒数,必须显式带超时;不给走宿主默认 60 并在结果明示,给过大钳制到 `maxTimeoutSeconds` 并明示原值→实际值,绝不无限等待。长任务用 `background_run`(同口径必填超时)或拆分 |

`input.required` 为 `["command", "title", "timeoutSeconds"]`；处理函数还会拒绝 `title` 只有空白的调用，避免
参数校验被绕过时直接执行命令。标题只进卡片，真正的 shell 参数不变。工具描述与纪律口径同步写明
必须带超时、长任务用 background 或拆分、超时后不要原样重试。

## 结果与事件

工具结果包含 stdout、stderr、退出码与截断提示;`Details` 字段带 program、dir、exitCode、
耗时、实际超时值 `timeoutSeconds`(含 `timeoutClamped`/`timeoutDefaulted` 标记)、
`enforced`(是否 OS 级隔离)与 sandbox mode。退出码为 0 返回 `StatusOK`;非零退出码
返回 `StatusError`(正文仍保留 stdout/stderr/`[exit N]`,让模型与界面都能识别失败,而不是把
起不来的 shell 绿勾成「已完成」)。超时/取消返回结构化 `StatusTimeout` 结果:已运行多久、
超时上限、命令摘要、最后输出尾段齐全,进程树已杀(Windows Job Object/Unix 进程组,不留孤儿),
文案明示不要原样重试、拆小范围或用 `background_run`;不再只剩 `context canceled`。
`ada:shell.exec` 同步/异步与 `ada:jobs` background 同口径(默认上限+钳制+实际值明示+结构化超时);
PTY/交互长驻会话(`Open`+`NoIdleTimeout`)除外明示,只有空闲上限、总时长归调用方。

桌面宿主经自研 RPC 收到工具过程（`control.Update` 的 `tool/call` / `tool/result`）；
`ada rpc` 把 `tools/pre-execute` / `tools/result` 作为控制层事件转发：

| 事件 | 载荷 |
| --- | --- |
| `tool/call` | `id`、`name`、`args` |
| `tool/result` | `call.id`、`result.status`（`ok`/失败）、`result.content`、`result.details` |
| `tool/progress` | `call.id`、`text`、`details`（状态仍是运行中） |

ada_chat 按 `turn` + `toolCallId` 更新对话里的工具卡片;卡片默认折叠,标题行显示工具名、参数摘要、
 状态和耗时,`run_shell` 的参数摘要优先取 `title`(旧记录没有 title 时回退 `command` 兼容显示);
  新的模型调用必须传 `title`;点击标题才展开参数与结果。
并行的工具调用按 id 合并,结果到达的顺序不影响卡片顺序。

## 安全边界

- 默认发布 preset(`agent-release`)启用的沙箱是 `sandbox-none`(**policy-only**,不做 OS 级隔离),
  模式为 `workspace-write`。`run_shell` 能执行任意命令,权限等同当前用户;设置页/README 必须
  明确提示这一点。
- 只读模式(`read-only`)下,`shell-guard` 的白名单会成为命令门:没有列入 `allow` 的程序会被拒绝。
  需要命令执行时不要把 preset 切到只读模式。
- 启用 `caps-gate` 后,`shell-guard` 还会要求调用者具备 `exec` 能力;本仓库发布 preset 未启用它。
- 没有接 `approval` 时,策略拒绝一律 fail-closed;本仓库不提供 GUI 审批,因此不启用审批插件。
- 命令输出回到模型的体积上限为 64 KiB(UTF-8 安全截断);`shell-local` 自身还有 4 MiB 上限并置
  `Truncated`。
- **输出编码在 shell-local 里就归一成 UTF-8**。Windows 上 `powershell.exe`/`cmd.exe` 等程序
  按**控制台代码页**写管道时(中文系统常见 GBK),这些字节原样变成字符串后过 JSON 边界会被替换成
  U+FFFD。现在 `Run`/`Stream` 的结果在返回前做一次转码:合法 UTF-8 原样通过(git / node /
  配了 `PYTHONUTF8` 的 python 走这条),不合法才按代码页解码(RPC 与 OEM 都试,取可疑字符更少的
  那一份,实现在 `shell-local/text_windows.go`,用 syscall 调 `MultiByteToWideChar`,不新增依赖)。
  **PowerShell 另走一层显式 UTF-8**：GUI 起的 agent 没有控制台，Windows PowerShell 5.1 的
  `[Console]::OutputEncoding` 可能是 ANSI 936，会把 git 的 UTF-8 中文按 GBK 解码成另一串
  **合法 UTF-8** 的 mojibake，绕过程序末尾的「非法 UTF-8 才转码」兜底。`shell-local`
  在 Windows 下对 PowerShell 的 `-Command` 脚本前置
  `try { [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false) } catch {}; $OutputEncoding = ...;`
  再执行用户的脚本，因此 `run_shell` 与后台 job 的 PowerShell 通道都会用 UTF-8 读写（不依赖
  `chcp`，不改用户命令，`-File`、`cmd`、`sh` 不受影响）。不过 `chcp` 这类进程级控制台状态仍不碰。

- **Windows 系统 shell 不按 PATH 猜测**:`shell-local` 把 `cmd`/`cmd.exe` 固定到
  `%SystemRoot%\System32\cmd.exe`,把 `powershell`/`powershell.exe` 固定到
  `%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe`(显式带路径的 program 原样使用)。
  否则用户环境把 nvm 等工具的 `bin` 目录前置后,同名 `cmd.exe` 兼容垫片会被当成系统 shell,
  在裁剪过的环境中可能以 `0xC0000142` 退出。子进程另用 `CREATE_NO_WINDOW` 启动,桌面机器人
  由 `CREATE_NO_WINDOW` 拉起时不再尝试分配控制台;受管环境补齐 `SYSTEMROOT`/`WINDIR`/
  `COMSPEC`/`SYSTEMDRIVE` 系统默认值。

> 注意:`shell-helper` 把 `program`/`args` 直接交给 shell 实现,**不会设置 `Command.Shell=true`**。
> 因此 `shell-guard.allowShell` 对 `run_shell` 不构成门禁;真正的 workspace-write 放行由
> `sandbox-none` 完成。发布前若要收紧,应在 `shell-guard` 中增加针对 shell 程序的显式门禁,
> 或改为设置 `Command.Shell` 并走 `shell-local.allowShell`。

## 示例

```powershell
go run ./cmd/ada up --preset examples/shell-helper-ts/shell.preset.json
go run ./cmd/ada agent --preset examples/shell-helper-ts/shell.preset.json -message "执行命令"
```

示例 preset 组合了 agent 栈、shell 栈与 TS `shell-helper`;回放脚本让模型调用
`run_shell` 执行 `echo shell-helper-ts`。

## 测试

```powershell
go test ./platform/bridge -run 'JSTool|JSShell'
go test ./platform/host/cli -run 'ToolShell'
go test ./plugins/...   # 不再有 shell-helper 的 Go 包
```

覆盖:Windows 默认 PowerShell、`run_shell` 的必填 `title` 参数、`ada:shell.exec` 结构化结果、
`ctx.tool` 超时映射、结构化工具结果
(`error`/`details`/`terminate`)、TS 插件端到端调用真实 `shell-local`。跨 JSON 边界的
shell 输出在 bridge 内再限 256 KiB(stdout+stderr),避免把 4 MiB 大对象塞进 JSON。
