# 机器人家目录与工作区解绑

机器人的私有数据（技能、MCP、定时任务、插件）放在**家目录**，按机器人 id
定位；工作区只是 agent 读写的项目目录。换工作区、删项目目录都不动家目录，
改名、换机器也不影响定位。编排的共享目录落在 leader 家目录下，编排本身
见 [orchestration.md](orchestration.md)。

## 布局

家目录根默认是 `state.json` 旁边的 `home/`，可在常规设置「数据目录」改到
别的盘（`Prefs.HomeRoot`）；没有机器人时不预建空树，目录由写入方按需创建。

```text
<家目录根>/
  bots/<机器人 id>/
    SOUL.md                      # 人格/语气/价值观,注入在职责之前
    skills/<技能>/SKILL.md        # 私有技能，只给这个机器人
    data/
      mcp.json                    # 自己的 MCP 配置
      schedules.json              # 定时任务清单
      memory.json                 # 旧个人记忆文件，仅一次性导入统一记忆
      tasks.json                  # 旧任务清单，仅导入/打包兼容，不再有运行时读写
    plugins/<插件>/               # 机器人自带插件
    runs/session-<会话 id>.jsonl  # Run 事件日志（批 B/重构 2）：append-only 控制面真相（契约/汇报快照/结局），不进 fs 白名单
    data/memory/{user,project-<哈希>,task}.md  # 记忆块（批 D）：persona 即根目录 SOUL.md；见 memory-blocks.md
    data/tasks/session-<会话 id>/  # 任务工作台（批 D）：plan/notes/errors/deliverable 四文件，不进用户仓库
    orchestration/                # 仅 leader：编排共享目录
      skills/<技能>/SKILL.md      # 名单共享技能（leader 作用域）
      mcp.json                    # 编排共享 MCP
      plugins/<插件>/             # 编排共享插件（SharePlugins 开时交给进程）
      tasks/<任务 id>/            # 任务产物（brief/result/diff.patch 等）
      copies/task-<任务 id>/      # copy 任务副本
  teams/<旧项目组 id>/            # 旧数据：不再读写、不删除，启动时明示路径
```

路径层在 `internal/app/home.go`（`HomeRoot` / `BotHome` / `OrchHome` 与
派生路径）。为什么清单单独一层 `data/`：这几个 JSON 是插件经 `ada:fs`
读写的东西，而绝对路径白名单按**目录**放行；收进 `data/` 后只需放行这
一个子目录，不必把含技能、插件的整个家目录开成可写。

## 进程注入

agent 进程的 cwd 是项目目录，家目录文件不在 `/workspace` 下，宿主用
绝对路径环境变量注入（`internal/bot/supervisor.go` 的 `baseEnv`），
agent 侧在装配期展开并把目录加进 fs 只读/可写白名单：

| 变量 | 指向 |
|---|---|
| `ADA_SKILL_GLOBAL` | `<配置目录>/.ada/skills`（全局技能） |
| `ADA_SKILL_BOT` | 当前机器人私有技能目录 |
| `ADA_SKILL_LEADER` | 当前编排共享技能目录（任务进程用所属 leader 的，leader 常驻用自己的；普通成员常驻不注入） |
| `ADA_RPC_MCP_FILE` | 实际生效的 MCP 配置（任务/leader 用编排那份，其余用自己那份） |
| `ADA_RPC_SCHEDULES_FILE` | 自己的定时任务清单 |
| `ADA_RPC_PLUGIN_DIRS` | 四级插件目录带等级前缀按等级序：全局 `<配置目录>/.ada/plugins`、编排共享（开关开时）、项目 `.ada/plugins`、机器人自带（见 [plugin-levels.md](plugin-levels.md)） |

## 灵魂 SOUL.md

每个机器人家目录根有一份 `SOUL.md`:人格、语气与价值观——「它是谁」;
`Instruction`(系统提示词)是「它做什么」,存在 `state.json`。两者分开:
灵魂跨任务稳定、可以直接改文件,职责随角色走。

- **生成**:新建机器人时自动生成——显式给的灵魂(`bot_add` 的 `soul` /
  对话框「灵魂」页)> 角色模板带的 > 默认模板。
- **注入契约**:进程启动时拼进 `ADA_BOT_INSTRUCTION`,顺序恒为
  **SOUL 在前、Instruction 在后**(临时文件规则最后)。灵魂是底色,
  职责更具体,冲突时以靠后的职责为准。编排前置说明是每轮的用户消息
  前缀,排在两者之后。改灵魂与改提示词同理,下次进程启动生效。
- **编辑**:机器人对话框「灵魂」页查看/编辑(页内展开);清空保存删除
  文件。也可以直接改家目录里的文件。
- **缺失与超长**:老机器人没有该文件不报错,只注入职责;注入上限
  4096 字,超长截断并在注入文本末尾明示,文件原文不改。
- **独立**:leader 与成员各读自己家目录的 SOUL.md(任务进程克隆
  保留成员 id),编排共享目录里没有这一件。

长期记忆分两层：常驻记忆块（persona/user/project/task，批 D）在家目录
Markdown 文件里，见 [memory-blocks.md](memory-blocks.md)；可检索的统一
记忆在宿主 `memory.Store`（默认 `<家目录根>/memory.json`），作用域
`global` / `bot:<id>` / `leader:<leaderId>` / `session:<id>`，见
[single-service.md](single-service.md) 与
[tool-memory-helper.md](../../ada_go/docs/tool-memory-helper.md)。
`data/` 因此不只放清单：记忆块与任务工作台也在里面，模型经 fs 白名单
可读写（块写入正路是 `memory_write(block=…)`，宿主 enforce 容量/审计）。
项目自带的 `.ada/skills`、`.ada/plugins` 仍留在项目里跟着仓库走，
那是项目数据，不是机器人数据。

## 迁移与兼容

- 旧版 `<项目目录>/.ada` 里的机器人数据在启动时一次性静默搬进家目录
  （`internal/app/migrate.go`）：私有技能永远搬；记忆/MCP/任务/定时清单
  只在该目录只归它一个机器人时搬，共用目录不抢、留给用户决定。
  只搬不保留副本、不写审计、没有回滚命令；目标已存在就跳过，
  失败不阻塞启动。迁移前建议备份 `<项目>/.ada`。
- 旧个人记忆文件只做一次性导入统一记忆，原文件保留。
- 旧项目组家目录 `teams/` 不再读写也不删除；启动探测到旧项目组数据时
  备份原 `state.json` 并明示丢弃计数与旧目录路径（见
  [orchestration.md](orchestration.md) §11）。

## 边界

- 机器人仍需项目目录：没有项目时 `/workspace` 落哪未定，未做。
- 会话历史仍在 `state.json`，未按机器人拆分。
- `data/` 白名单按目录放行，所以里面只放清单文件，不放别的东西；
  编排目录与 MCP 配置不在模型可写白名单里（mcp-client 是 Go 插件，
  自己读文件）。
- 家目录根可配置，全链路用 `filepath` 拼路径，兼容 Windows 盘符与中文；
  跨卷时 copy 任务复制变慢，可接受。

## 状态所有权（重构 2）

家目录里三类状态的所有权定版：`runs/` 是控制面真相，`data/tasks/` workbench 可丢弃重建，`data/memory/` 记忆块与根目录 `SOUL.md` 是常驻真相；`state.json` 只是投影。启动跨存储对账口径见 [state-ownership.md](state-ownership.md)。
