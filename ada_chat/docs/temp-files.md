# 机器人的临时文件边界

> 状态：已实现（2026-12-15）。适用于 `ada_chat` 启动的每个机器人，以及编排
> copy 任务里的任务级机器人实例。

## 规则

机器人产生的所有**临时文件**只能放在当前工作区的 `.ada_tmp/` 目录下：

- 文件工具统一使用 `/tmp/...`。`/tmp` 映射到当前工作区根的 `.ada_tmp`；提示词会
  同时给出实际宿主路径。`workspace-release` preset 的 workspace-guard 会另外拒绝
  直接写 `/workspace/.ada_tmp` 的路径，所以统一走 `/tmp` 最稳妥。
- 独立机器人的"当前工作区"就是它自己的目录；编排 `shared` 任务使用编排的基准
  工作区；`copy` 任务使用本次任务副本的 `.ada_tmp`，不会回写基准项目。
- 不得把临时文件写到工作区根、系统临时目录（`TEMP`/`TMP`/`TMPDIR`）、桌面、下载、
  用户目录或其他任意位置。
- 最终交付物按任务要求写入目标路径，不属于临时文件，也不要放进 `.ada_tmp`。
  `.ada_tmp` 不是交付物，不要提交或写进交付说明。

## 宿主怎么保证

1. **每轮系统提示**：`baseEnv` 把临时文件规则追加到 `ADA_BOT_INSTRUCTION`，即使
   机器人自己的 instruction 为空或写了冲突路径，也会收到“优先于上面冲突写法”的
   规则；规则里给出当前工作区实际 `.ada_tmp` 的宿主路径和 `/tmp` 虚拟路径。
2. **启动前建目录**：`Supervisor` 启动机器人（或任务实例）前创建当前工作区的
   `.ada_tmp`；copy 任务因此创建的是任务副本自己的目录。
3. **锁住默认临时目录**：机器人进程的 `TEMP`、`TMP`、`TMPDIR` 都设置为当前
   工作区的 `.ada_tmp`。机器人自己的环境变量不能覆盖它们（`reservedBotEnv`），
   写命令时也无法在命令级 env 里改走（`shell-local.buildEnv` 在合并 extra 后写回）。
4. **工具路径**：`fs-local` / `shell-local` 默认的 `/tmp` 根是工作区的 `.ada_tmp`；
   `node:os.tmpdir()` 返回 `/workspace/.ada_tmp`。发布 preset 和宿主绑定都用这个
   目录名。
5. **任务产物隔离**：`bot_task_copy.go` 复制、变更检测和应用都排除 `.ada_tmp`，因此
   临时文件不会成为写集外改动，也不会从任务副本回写基准项目。旧的 `.ada-tmp`
   只作为升级前残留继续排除，不再作为临时目录使用。

相关实现：
`internal/app/workspace_temp.go`、
`internal/bot/workspace_temp.go`、
`internal/bot/supervisor.go`、
`internal/app/bot_task_copy.go`、
`ada_go/platform/host/cli/cli.go`、
`ada_go/plugins/provider/{fs-local,shell-local}`、
`ada_jsrt/jsrt/nodemods/src/os.js`。

## 边界

宿主能硬性保证默认临时目录、`/tmp` 映射和禁止覆盖临时目录环境变量；但"某个文件
算不算临时文件"仍是语义判断，取决于机器人遵守每轮系统提示。需要长期保留的
项目文件、用户要求的最终交付物仍按任务目标路径写入。
