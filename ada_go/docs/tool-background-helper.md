# tool-background-helper.md — 后台命令/脚本

`plugins/tool/background-helper` 是 TS 工具插件:长命令/脚本经宿主 `ada:jobs` 在后台执行,
立即返回 `job id`,让模型继续当前轮;完成结果在下一次模型请求时自动注入同一会话。

后台 job 的状态在 agent 进程内存里(重启即丢),按会话隔离;`background_wait` 会占住
同一插件的 JS worker,此时该插件的 `llm/request` 改写会被跳过(见 [event-loop.md](event-loop.md))。

它解决的是「命令/脚本必须同步等待、把一轮对话卡住」的问题,不是又一条命令执行通道:
实际执行仍走 `seam/shell`(shell-local / shell-guard / sandbox / workspace 绑定),
本插件只负责排队、查询与把结果带回上下文。

## 工具

| 工具 | 参数 | 行为 |
|---|---|---|
| `background_run` | `command`(必填)、`label?`、`cwd?`、`timeoutSeconds?` | 启动后台任务,立即返回 `job-N`;默认超时 600s,最长 1800s |
| `background_status` | `id` | 查询状态与已有输出(不阻塞);已结束则标记结果已投递 |
| `background_list` | `includeDone?`(默认 false) | 列出当前会话的任务;默认只看运行中的 |
| `background_wait` | `id`、`timeoutSeconds?`(默认 300,最大 300) | 最多等 5 分钟;完成返回输出,超时返回「仍在运行」 |
| `background_cancel` | `id` | 取消仍在运行的任务(ctx 取消,shell-local 杀掉进程组) |

`background_run` 的 `command` 交给配置的解释器执行:
Windows 默认与 `shell-helper` 一致,使用系统 PowerShell
`powershell.exe -NoLogo -NoProfile -NonInteractive -Command`;其它平台默认 `/bin/sh -c`。
`program` / `args` 可在 preset 里覆盖(发布 preset 显式写同一组 PowerShell 参数;
`shell-local` 会把裸 `powershell.exe` 固定到 `%SystemRoot%` 系统路径)。`cwd` 是虚拟路径
(如 `/workspace/sub`),仍受 workspace 根约束。

## 完成结果自动注入

插件监听 `llm/request`;每次模型请求前,把该 `SessionID` 下**尚未投递**的结束任务
拼成一条 system 消息:

```text
【后台任务完成】
job-1 completed · `python build.py` · 12s
输出:
...
```

- 只投递一次;`background_status` / `background_wait` 已经返回过结果的任务不会再注入。
- 只投递到启动它的会话;不会串到同进程的其它对话。
- 注入位置是**请求最末尾**(`ada:prompt` 的 `appendSystemSection`):后台结果是「这次才有的
  新事实」,排在稳定内容与历史对话之后,变化只废掉自身之后的一小段——前面整段仍命中前缀缓存。
- 注入是 **post-next 追加**(priority 150 包住下游,`next` 返回后才追加,批2):
  `memory-helper`(120)同样 post-next 取 `lastUserText` 作自动召回 query,
  若在 `next` 前先追加完成结果,召回 query 会变成后台结果文本而非用户原话。
  下游报错时不取任务,完成结果留待下一次请求投递,不丢。
- 运行中的任务不自动注入(避免每轮塞进度);需要时用 `background_list` / `status`。
- 单条与整段都有输出预算,超出截断;`maxInjectBytes` 默认 16 KiB。

## 配置

```json
{
  "background-helper": {
    "program": "powershell.exe",
    "args": ["-NoLogo", "-NoProfile", "-NonInteractive", "-Command"],
    "maxConcurrent": 4,
    "defaultTimeoutSeconds": 600,
    "maxTimeoutSeconds": 1800,
    "maxInjectBytes": 16384,
    "injectCompletedResults": true
  }
}
```

`maxConcurrent` 限制每个 agent 进程同时运行的任务数;超过直接返回错误结果,
不会静默排队。`injectCompletedResults` 关掉后只保留 `status/list/wait` 查询。

## 与用户点「停止生成」的关系

后台任务不绑定单轮 prompt 的 ctx:`background_run` 使用
`context.WithoutCancel(callCtx)` 保留 workspace/身份值,再叠加自己的 timeout。
因此用户点「停止生成」不会杀掉已启动的后台命令;需要停时用 `background_cancel`。

## 已知边界

1. **job 在进程内存里**:agent 进程重启即丢;跨重启的持久任务应走 jobs/seam(尚未落地)。
2. **不持久化输出**:输出只在内存,大小受 shell `MaxOutputBytes` 限制。
3. **不自动回收记录**:已完成任务保留到进程退出,方便 `includeDone` 查看;没有 prune。
4. **命令仍受 shell 策略约束**:shell-guard/sandbox/approval 拒绝时,任务直接失败。
5. **不是终端**:没有交互 stdin;长驻交互进程应走 `Shell.Open` 或 jobs seam。

## 验证

```powershell
go test ./platform/bridge -run TestJSBackgroundHelper -v
go run ./cmd/ada plan --preset <启用了 background-helper 的 preset>
```
