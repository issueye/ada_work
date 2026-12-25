# 机器人/编排私有目录与工作区解绑（设计）

> 2026-12-25 更新：项目组已被机器人编排替代（批1/批2，不兼容）。本文是历史设计记录，
> 下文「项目组/team home」指旧实体；现行编排目录在 leader 家目录
> `bots/<leader id>/orchestration/`，共享记忆作用域为 `leader:<leaderId>`，
> 旧 `teams/` 家目录不删除、启动时明示路径。现行口径见 [../README.md](../README.md)「机器人协作」。

> 状态：**已实现（2026-12-11）** — 方案 A 落地：技能/记忆/MCP/任务/定时任务都在家目录，
> 项目级 `.ada` 保留在项目里，启动时一次性迁移旧数据。决策 3（无项目目录）与 6（会话拆分）未做，见 §11。
> 相关：`internal/app/skill_scope.go`、`platform/host/cli` 的技能作用域
> 结论先行：走**方案 A**（cwd 仍是项目目录，家目录走绝对路径注入，改动面最小）；
> 方案 B 更彻底，但要改 `ada:fs` 的虚拟根语义，见 §4。
> 2026-12-15 更新：团队记忆已并入宿主统一记忆 `memory.Store`（`team:<id>` 作用域）；
> 本文表格里的 team home `memory.json` / `MEMORY.md` 只作为一次性升级导入的旧文件保留，
> 运行期唯一来源是 `<HomeRoot>/memory.json`。
> 2026-12-20 更新：`task-helper`（agent 工具与桌面任务卡）已整体移除，`ADA_RPC_TASKS_FILE` 不再注入。
> 下文关于 `task-helper` 读写任务清单的内容只记录旧版实现；`data/tasks.json` 的旧数据迁移与
> `.adabot` 打包兼容路径保留，仅用于无损升级存量数据，不再有运行时插件写入或展示它。

---

## 1. 现在是什么样

已实现，现状见 §3 目标模型与 §11 实施记录。

## 2. 问题

立项问题已解决，原文靠 git。

## 3. 目标模型

两个目录，各管一件事：

| 名词 | 是什么 | 归谁 | 可不可搬 |
|---|---|---|---|
| **机器人目录**（bot home） | 这个机器人的家：技能、记忆、MCP、任务清单、定时任务、会话缓存 | ada | 可（按 id 定位，不随项目走） |
| **项目组目录**（team home） | 这个组的家：共享技能、团队记忆、成员个人记忆、共享插件、MCP、任务产物与副本 | ada | 可 |
| **项目目录**（原「工作区」） | agent 干活的地方：fs/shell 的根，可以是一个 git 仓库 | 用户 | 换一个不影响上面两个 |

关键约束：

- 家目录用 **id** 定位（改名、换项目、换机器都不变）；项目目录用**路径**定位，可以随时换、可以为空。\n- **项目组可以指定自己的路径**（`Team.Home`）：留空按 id 落在 `<数据目录>/teams/<id>`，填了就用那个目录（必须是已存在、别的组没占用的）。机器人不必单独指定——它的路径就是 `<数据目录>/bots/<id>`，整体跟着设置里的「数据目录」走。
- 家目录里的东西**不随项目目录的增删而增删**；删项目目录 = 删一堆源码，不是删机器人。
- 家目录默认在配置目录旁，可选自定义根（与现有 `Prefs.BotRoot`「机器人根目录」是一类东西，
  建议合并成 `Prefs.HomeRoot`）。

### 3.1 目录布局（提案）

```text
<配置目录>/ada_chat/                      # 已有:config.json / state.json
  .ada/skills/                            # 全局技能(不变)
  home/                                   # 新增:家目录根(可自定义)
    bots/<botID>/
      skills/<技能>/SKILL.md               # 私有技能(替代 .ada/bot-skills/<id>)
      data/memory.json                    # 个人长期记忆
      data/mcp.json                       # MCP 配置
      data/tasks.json                     # 任务清单
      data/schedules.json                 # 定时任务
      plugins/                            # 机器人自带插件(可选,见决策 4)
    teams/<teamID>/
      skills/                             # 组内共享技能
      memory.json / MEMORY.md             # 团队记忆(直接放组家目录根,没有 data/)
      mcp.json                            # 共享 MCP
      plugins/                            # 共享插件
      tasks/<id>/{brief.md,meta.json,result.md,...}
      copies/task-<id>/                   # 任务副本(从项目源复制)
```

- **成员个人记忆一律落在各自的 `home/bots/<id>/memory.json`**，团队不再有
  `memory/private-<id>.json`。这不只是搬家：它让「任务副本里读回记忆」这件事
  从「物化到副本再合并」变成「读写同一个文件 + 一把锁」（§6.3）。
- **`bots/` 名字冲突要处理**：`bot_bundle.go` 现在把导入默认落点叫 `bots/<名字>`
  （工作区根）。家目录根叫 `home/`，两者不撞；但语义上要改名，避免以后有人以为
  `bots/x` 是某个机器人的家（见决策 2）。

## 4. 两种实现路线（这是要拍板的第一件事）

### 方案 A：cwd 仍然是项目目录，家目录走**绝对路径注入**（推荐，风险最小）

`ADA_WORKSPACE` 保持 = 项目目录（`/workspace` 仍是它），只把上面表里那几份 `.ada` 数据
搬到家目录，并把宿主注入的路径从虚拟路径改成绝对路径：

| 注入项 | 现状 | 方案 A |
|---|---|---|
| `ADA_SKILL_BOT` / `_BOT_ROOT` / `ADA_BOT_ID` | `<ws>/.ada/bot-skills/<id>` | `<botHome>/skills`（`_ROOT` 可去掉） |
| 记忆 | 每机器人一份 `data/memory.json` | 已改为宿主统一记忆服务（`memory.Store`），不再注入路径 |
| `ADA_RPC_MCP_FILE` | 不注入（`mcp-client` 缺省 `.ada/mcp.json`）；团队里注入 `<ws>/.ada/mcp.json` | 一律注入 `<botHome>/mcp.json` |
| 任务/定时任务 | TS 里硬编码 `/workspace/.ada/*.json` | 新增 `ADA_RPC_TASKS_FILE` / `ADA_RPC_SCHEDULES_FILE`，插件改成读注入的绝对路径（缺省仍是原虚拟路径） |
| 团队个人记忆 | `/workspace/.ada/team/memory/private-<id>.json` | 并入统一记忆（scope=`bot:<id>`） |
| `ADA_RPC_PLUGIN_DIRS` | 团队里 `<ws>/.ada/plugins` | 追加 `<teamHome>/plugins`；项目插件仍在项目里（决策 4） |

配套（必需，否则插件读不到家目录）：

- `ada:fs` 的 `readRoots`/`writeRoots` 增加 `<botHome>`（机制已有，ADR 0031/0032），
  **只对宿主注入的那几个文件名开写**，不能让模型随便写家目录。
- `task-helper` / `schedule-helper` / `memory-helper` / `mcp-client` 增加「绝对路径」支持，
  缺省值保持虚拟路径（没有新注入时行为完全不变，向后兼容）。
- 团队里那两条「停用 task/schedule」可以解除——各写各的家目录，不再共写（需要并发测试）。
- 会话缓存：把 `session-jsonl.dir` 指到 `<botHome>/sessions`（发布 preset 里串到包路径的
  相对值要改成宿主注入的绝对值）。

代价：五个插件要知道「文件可能在绝对路径」；`ADA_WORKSPACE` 与家目录的关系要靠文档说清楚。

### 方案 B：cwd 改成家目录，项目目录作为**第二个 fs 根**（更彻底，代价大）

让 `/workspace` = 家目录，项目目录以绝对路径（或新增 `/project` 虚拟根）交给 fs/shell。
好处是 `.ada/tasks.json` 这类**硬编码路径不用改**（家目录里就有一份 `.ada/`），
插件改动最小；坏处是所有「工作区 = cwd」的既有语义、提示词、文档、沙箱策略、
`ADA_WORKSPACE` 的含义、以及每个工具的描述都要重写，且 shell 的默认 cwd 要另外指定。

**不推荐现在做**：收益是省掉五个插件的绝对路径支持，代价是全链路的契约变更（需要 ADR）。
先按方案 A 解绑，等家目录稳定后如果仍然觉得 `/workspace` 名不副实，再议。

## 5. 「解绑」之后这些行为要跟着改

1. **改工作区不再重启也丢不了东西**：家目录不变，只换 cwd → 进程重启，技能/记忆照旧。
2. **机器人可以没有项目目录**（决策 3）：没有项目时 `/workspace` 落到哪、文件工具报什么错，
   要有明确行为（建议：落到家目录但只读，工具提示「先给这个机器人指定项目目录」）。
3. **项目组 = 项目源目录 + 组家目录**：`Team.Workspace` 语义改成「项目源」，任务副本
   从项目源复制到 `<teamHome>/copies/task-<id>/`；团队任务产物也进组家目录。
4. **删项目组**只删组家目录（可选）与元数据，成员机器人和它们的家目录原地不动。
5. **`.adabot` 改成导出家目录**（v2）：包 = `home/` 整棵 + `manifest.json`；项目目录不进包
   （现在也不进）。导入 = 写家目录 + 可选建项目目录。旧 v1 包继续可读。
6. **技能作用域重新定义**（决策 5）：全局 / 团队 / 机器人 / 项目（若保留）。
   今天 `<teamWs>/.ada/skills` 同时充当「项目技能」和「组共享技能」两个角色，解绑后必须拆开：
   组共享技能进 `<teamHome>/skills`，项目技能留在 `<project>/.ada/skills`。
   ada_go 的技能占位符因此要多一个 `${TEAM_PATH}`；`${WORKSPACE_BOT_PATH}`
   （工作区下的机器人目录）随解绑失去意义，要废弃并在一版之后拒绝。

> 注意第 6 条会碰 seam 级的技能作用域契约（`docs/seam-ask`/技能文档、`ada_go` 的
> `resolveSkillScopes`）。如果只做机器人级解绑、团队仍走「团队工作区」的旧路径，
> 可以先跳过它——这是 P3 之后的事，别把一次改造摊成两次大改。

## 6. 迁移（存量数据怎么搬）

**实现口径：一次性的静默搬家，不保留副本、不做审计、不提供回滚命令。**

启动时 `App.restore` → `normalizeRestored` 之后执行 `migrateLegacyHomes()`：

1. 每个机器人：`<旧目录>/.ada/bot-skills/<id>/` → `<botHome>/skills/`（永远是它自己的）。
2. 同一个目录只归它时（`workspaceOwnerAlone`），再把 `memory.json` / `mcp.json` /
   `tasks.json` / `schedules.json` 搬进 `<botHome>/data/`。共用目录**不搬**——
   搬家等于抢别人的数据，宁可留给用户自己决定。
3. 项目组：`<组项目>/.ada/team/` 合并进 `<teamHome>/`（memory.json、MEMORY.md、tasks/、copies/），
   `<组项目>/.ada/mcp.json` 搬成 `<teamHome>/mcp.json`；成员的
   `memory/private-<id>.json` 分发到各自 `<botHome>/data/memory.json`
   （目标已有就按记录 id/updatedAt 合并，不整文件覆盖），旧文件删除。
4. 幂等：目标已存在就跳过；跨盘 rename 失败退回复制 + 删除源；任何失败都不阻塞启动。
5. 不写审计文件、不保留 `*.migrated-*` 副本、没有 `--rollback`：旧位置是临时数据，
   文件还在 `git` 或用户的备份里。**迁移前建议备份 `<项目>/.ada`**。

### 6.1 不做兼容读

新代码只认家目录。旧 `.ada` 里的技能/记忆不会两边都读——那样「数据在哪」又会变成两套答案。
项目自带的 `.ada/skills`、`.ada/plugins` 仍从项目目录读，这是**项目数据**，不是机器人数据。

### 6.2 任务副本不搬记忆

任务进程直接读写宿主统一记忆（`memory.Store`，有写锁）；副本里不再物化记忆、
也不再读回合并。副本物化/合并逻辑已删除。
## 7. 分阶段落地

已落地，记录见 §11。

## 8. 影响面（文件级）

已落地，以代码为准。

## 9. 决策记录

| # | 问题 | 结论 | 为什么 |
|---|---|---|---|
| 1 | 走哪个路线 | **方案 A**（cwd=项目，家目录走绝对路径） | `/workspace` 语义不动，改动集中在宿主注入的 5 个路径；可随时回退 |
| 2 | 家目录根默认放哪 | **用户可选，默认 `<配置目录>/ada_chat/home/`**（设置页「数据目录」，与 `Prefs.BotRoot` 合并） | 配置目录常在 C 盘，机器人数据（含任务副本）应该能挪到工作盘 |
| 4 | 项目级 `.ada` 留不留 | **保留在项目里**，解绑只管机器人级数据 | 项目自带插件/技能是「这个工程的开发环境」，跟着仓库走才对 |
| 3 | 机器人能不能没有项目目录 | **未做**（仍需项目目录） | 新建机器人第一步要选目录；想放开得先定「无项目时 /workspace 落哪」，留到下一轮 |
| 5 | 技能作用域重排 | **已做**：global / bot / team / workspace / plugin，`${TEAM_PATH}` 新增、`${WORKSPACE_BOT_PATH}` 移除 | 团队共享技能进组家目录，项目技能留在项目里 |
| 6 | 会话历史拆不拆 | **未做**（仍放 `state.json`） | 与解绑无关，单独一次改造更安全 |

## 10. 风险与边界

- **绝对路径写权限被撑大**：`fs-local` 的 `WriteRoots` 现在包含三处技能目录与
  `<botHome>/data`（后者的白名单按**目录**放行，不是按文件名）。所以 data 目录里只放
  memory/tasks/schedules 这四份清单，不放别的东西；组家目录与 MCP 配置**不在**白名单里
  （mcp-client 是 Go 插件，自己读文件）。
- **同一目录多机器人共用**：迁移时识别并提示，不自动拆（拆错了等于删数据）。
- **跨卷**：家目录与项目目录不在同一卷时，任务副本复制变慢；`copy` 模式本来就是复制，可接受。
- **Windows 路径大小写/中文**：家目录 root 的用户可配置，必须用 `filepath` 全链路，不能拼字符串。
- **与「全局技能」重复**：全局技能已经在家目录根旁边，布局上要一次说清三层关系，别做出四套。
- **迁移不可逆**：静默搬家、不保留副本、没有回滚命令；只在运行日志里留一行「搬了 N 个机器人」。\n  迁移前请自行备份 `<项目>/.ada`。

## 11. 实施记录（2026-12-11）

已落地（方案 A）：

| 位置 | 变化 |
|---|---|
| `ada_chat/internal/app/home.go` | 家目录路径层：`HomeRoot` / `BotHome` / `TeamHome` 与全部派生路径；`Prefs.HomeRoot` 可自定义 |
| `skill_scope.go` / `capabilities.go` | 技能发现改成「项目 + 组 + 机器人」三层；缓存按目录集合，失效一次清空 |
| `supervisor.baseEnv` | 注入 `ADA_SKILL_BOT` / `ADA_SKILL_TEAM` / 四份清单绝对路径 / 三处插件目录；去掉 `ADA_SKILL_BOT_ROOT`、`ADA_BOT_ID`、团队固定停用 |
| `app/bot_task_*` / `app/schedules.go` / `plugins/{task,mcp,schedule}.go` | 团队记忆、任务产物、副本、清单全部改读家目录 |
| `app/bot_task_copy.go` | 删掉「个人记忆物化到副本」「结束读回合并」40 行；副本不再复制技能 |
| `app/bot_bundle.go` | 包升 v2 = 家目录整棵（`files/data/*`、`files/skills/*`、`files/plugins/*`），MCP 仍不进包；导入不再问目标文件夹 |
| `app/migrate.go` | 启动时一次性把旧 `<项目目录>/.ada` 搬进家目录；共用目录不抢共享清单；只搬不复制 |
| `ada_go/platform/host/cli` | `envOverrides` 认四份清单(必须是绝对路径)并把父目录加进 fs 白名单；技能作用域 5 层、`${TEAM_PATH}` |
| `ada_go` 插件 | `task-helper` / `schedule-helper` 接受 `file` 配置；`skill-helper` 的 scope 变 `workspace/bot/team`，写入目录 `scaffoldWorkspace/scaffoldBot/scaffoldTeam` |
| `ada_plugin` | 占位符：新增 `${TEAM_PATH}`，删除 `${WORKSPACE_BOT_PATH}` |
| 界面的包 | 机器人 `.adabot` = 机器人家目录；项目组 `.adateam` = 组资料 + 组家目录（技能/团队记忆/插件；成员、MCP、tasks/copies 不进包） |
| 界面 | 常规设置新增「数据目录」（`Prefs.HomeRoot`，留空显示并跟随默认 `home/`）；机器人行 tooltip 显示家目录；**项目组对话框可填/可选「项目组路径」**（`Team.Home`），团队页概览显示「项目目录 + 组家目录」；旧数据搬家后弹一次 toast |

未做：机器人「没有项目目录」（决策 3）、会话历史按机器人拆分（决策 6）、
迁移回滚（设计里明确不做：只搬不保留副本，迁移前请自行备份）。
