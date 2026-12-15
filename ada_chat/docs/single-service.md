# 单一服务与统一记忆：可行性设计

> 状态：**P0 已实现（2026-12-14）**：`memory.Store` 接口 + 内置文件实现 + `host.memory.*`
> + memory-helper 客户端切换；**P1 团队记忆并入同一 Store 已实现（2026-12-15）**；
> 单进程（方案 B）仍是设计。
> 需求原话：「只通过 ada_chat 启动 agent 程序来提供单一服务，如统一的记忆系统；
> 通过启动一个单一的二进制，所有会话的记忆进行统一管理」。
> 归属判定：宿主生命周期与身份在 `ada_chat`；记忆能力横跨宿主与 agent，属于
> 「宿主能力 + agent 插件」，不是内核机制（AGENTS §3 决策树第 3/6 条）。

## 0. 实施状态（2026-12-14 更新）

- `ada_chat/internal/memory`：`Store` 接口 + `LocalStore`（原子快照、倒排索引、
  CJK 二元组、作用域、一次性旧文件导入）。
- `ada_chat/internal/bot/memory_host.go`：`host.memory.*` 七个方法，身份从
  「agent 会话 → 机器人」绑定解析，agent 只能写自己的 `bot:` 作用域。
- `memory-helper` 已改为宿主客户端：无 `path`/本地缓存；headless（`ada agent`）
  不再提供记忆（已确认的取舍）。
- **不兼容变更**：`memory-helper.path`、`ADA_RPC_MEMORY_FILE`、每机器人
  `data/memory.json` 的读写路径全部移除；旧文件只做一次性导入。
- 界面：用户菜单 →「记忆」整页（搜索/作用域筛选/统计/删除单条），直接读同一个 Store。
- 2026-12-15：团队记忆已并入同一 Store（`team:<id>`）：`team_memory_*`、团队页「共享记忆」
  和记忆页读同一份 `memory.json`；旧的 team home `memory.json` 只在升级时一次性导入，
  team 导出包改用统一记忆快照。细节见 [team-items.md](team-items.md)；
- 未做：单进程（P2+）。

## 0.1 结论（设计时的判断）

| 问题 | 结论 |
|---|---|
| 「所有会话共享一套记忆」能不能做？ | **能，而且不需要先改进程模型**。现成的 `host.*` 反向能力（`docs/seam-host.md`）+ `memory-helper` 就是接入点。 |
| 「所有会话只跑一个 agent 进程」能不能做？ | **技术上可行，但成本不在协议，在「会话级配置」**：权限、模型、技能作用域、MCP、任务清单、插件目录现在都是**进程级 env**；单进程要逐项下沉到会话。另有单点故障与 JS 运行时串行的风险。 |
| 推荐路径 | **先做统一记忆服务（宿主侧、单写者），再单独评估单进程**。两者互不阻塞：统一记忆做完，单进程只是「谁承载它」的选择，风险大的那一步可以先不做。 |
| 「只通过 ada_chat 启动」 | 统一记忆做成 **ada_chat 进程内服务** 时完全满足：不新增常驻进程，服务随桌面启停，CLI 无宿主时回落文件模式。 |

一句话：**把「统一服务」和「单进程」拆开**。前者收益大、风险低；后者是另一项工程，
建议先 spike 再决定，不要一起做。

## 1. 现状（事实，带位置）

### 1.1 进程模型

- `ada_chat` 的 `Supervisor` **按工作目录分组**起进程：同目录的机器人共享一个
  `ada rpc` 进程（`ada_chat/internal/bot/supervisor.go` 的 `instance`）。
- 每个进程通过环境变量拿到**一整套**机器人级配置（`supervisor.baseEnv`）：
  `ADA_GO_AGENT_PRESET`、`ADA_RPC_MEMORY_FILE`、`ADA_RPC_MCP_FILE`、
  `ADA_RPC_TASKS_FILE`、`ADA_RPC_SCHEDULES_FILE`、`ADA_SKILL_BOT/TEAM/GLOBAL`、
  `ADA_RPC_PLUGIN_DIRS`、`ADA_RPC_DISABLE_PLUGINS`、`ADA_LLM_*`、`ADA_BOT_PERMISSION`。
- 结论：**进程 ≈ 一台「机器人实例」**，会话只是实例里的线程级对象。

### 1.2 记忆现状

- 记忆在 **agent 进程内的 TS 插件** `memory-helper`：读 `data/memory.json`（宿主注入绝对路径），
  自带内存缓存 + 每次请求尾部注入召回（`llm/request` waterfall，`appendSystemSection`）。
- 团队记忆是**宿主侧**的另一套：`ada_chat/internal/app/team_memory.go` 写
  `home/teams/<id>/memory.json`，渲染 `MEMORY.md`，模型通过 `team_memory_*` 工具调用。
- 结果：
  - 同一个机器人的并发会话（同一进程内）共享缓存，没问题；
  - **不同机器人、不同项目组之间没有任何共享**，全局偏好只能每个 bot 各存一份；
  - 同一台机器上 N 个进程各自把整份 JSON 读进内存并各自维护缓存；
  - 「统一记忆」在全仓库没有归属：既不在宿主，也不在某个服务里。

### 1.3 已有但未用上的能力

- `session.Meta` 已有 `Workspace` / `Model`（`plugins/seam/session/session.go`），
  `session.create` 已支持传 `cwd` 并**按会话绑定工作区**（`plugins/core/agent-control`），
  文档也明确「多会话同进程、A 在 repo、B 在 docs」是 `workspace` 的设计目标
  （`docs/workspace-plugin.md` §1）。
- `host.*` 扩展方法是普通 RPC 方法：agent → 宿主，`sessionId` 由适配器填入，
  宿主在 `hello` 里声明扩展名，**未声明一律 `EUNIMPLEMENTED`（fail-closed）**
  （`docs/seam-host.md` §3/§4）。`bot.*` / `team.*` / `bus.*` 已经这么用。

也就是说：**多会话共享一个进程在协议层是通的，工作区绑定也已经具备**；缺的是
「会话级配置」与「记忆服务的归属」。

## 2. 目标与非目标

### 2.1 目标（可检验）

1. 所有会话（不同机器人、不同项目组、桌面与 CLI 任务）读写**同一个记忆服务**，宿主侧
   **只有一个写者**；不存在两个进程同时改同一份数据。
2. 跨会话召回：一个机器人记下的偏好，另一个机器人（或同一个的另一个会话）能按规则检索到。
3. 服务生命周期只由 `ada_chat` 决定：不新增常驻守护进程，桌面退出即停；CLI 无宿主时行为不变。
4. 迁移不丢数据：现有 `home/bots/*/data/memory.json`、`home/teams/*/memory.json` 一次性导入，
   原文件保留为备份。
5. 失败可见：服务不可用时**显式报错**（fail-closed），不静默改回「各写各的」。

### 2.2 非目标

- 不做跨机器同步、云记忆、账号体系。
- 不引入新的常驻进程（独立 memory daemon 明确不做：违背「只通过 ada_chat 启动」）。
- 不改 `seam/fs`、`seam/shell` 的公开方法；不在 kernel 里加任何记忆概念。
- 不在这一轮决定向量库/嵌入模型（见 §6 开放问题）。

## 3. 方案对比

| 方案 | 做法 | 优点 | 代价 / 风险 | 结论 |
|---|---|---|---|---|
| **A. 宿主侧记忆服务**（推荐先做） | `ada_chat` 进程内 `memorysvc`：单写者、单库、按 scope 分区；agent 经 `host.memory.*` 调用 | 单写者天然成立；跨进程、跨项目组统一；生命周期随桌面；不改进程模型 | 宿主多一块存储与检索；agent 无宿主时需回落文件 | **采用** |
| **B. 单 agent 进程 + 进程内记忆** | 一个 `ada rpc` 承载所有会话，记忆服务放进程内 | 只有一个二进制、一个写入点 | 会话级配置改造；JS 单线程串行；单点故障；重启影响全部 | 先 spike，后决定 |
| C. 共享文件 + 文件锁 | 多个进程直接读写同一 JSON，加锁 | 改动最小 | 仍然是多写者；跨进程缓存不一致；锁语义脆弱 | **否决** |
| D. 独立 memory 守护进程 | 单独二进制常驻 | 关注点分离 | 多一个进程与生命周期，违背需求前提 | **否决** |

## 4. 方案 A：宿主侧统一记忆服务

### 4.1 结构

```text
ada_chat (唯一宿主，单进程)
  internal/memory/            新包：存储 + 索引 + 检索 + 迁移
    store.go                  snapshot + 追加日志 + 原子写
    index.go                  倒排 / trigram 索引（无第三方依赖）
    service.go                查询、写入、去重、预算、可见性
    migrate.go               从各 data/memory.json / teams/*/memory.json 导入
  internal/plugins/host.go    hello 里声明 memory 扩展 + 注册 host.memory.* 方法
        │  RPC (host.memory.search / write / update / forget / list / stats)
        ▼
agent 进程（每个 workspace 一个，数量不变）
  plugins/tool/memory-helper 当宿主声明 memory 时走服务；否则回落现有 JSON 模式
```

- **不新增进程**：service 在 `ada_chat` 里，随 UI 线程之外的独立 goroutine + 请求队列运行，
  不阻塞界面帧（现有 `onUI` 只用于身份查询）。
- **agent 侧只改一个插件**：`memory-helper` 的数据访问换成「有宿主服务用服务，没有就回落文件」。
  召回仍在 `llm/request` 尾部注入，预算（4 KiB）与去重规则不变。

### 4.2 数据模型

单库（一个文件），记录带 scope：

```json
{
  "id": "01J...",
  "scope": "global | bot:12 | team:3 | session:sv-9",
  "text": "用户偏好中文回答",
  "tags": ["preference"],
  "importance": 4,
  "createdAt": "2026-12-14T03:00:00Z",
  "updatedAt": "2026-12-14T03:00:00Z",
  "source": "agent | user | retrospect | team",
  "hash": "sha256(text) 前 16 位"
}
```

- **可见性**：读 = `global` + 自己的 `bot:<id>` + 所在 `team:<id>` + 当前 `session:<id>`；
  写必须显式带 scope，越权写拒绝（`memory.denied`）。
- **团队记忆**：并入同一库，scope=`team:<id>`，`MEMORY.md` 变成生成视图；
  「团队记忆只由宿主写」的既有规则保持不变。
- **去重**：同 scope 下 `hash` 相同则更新 `updatedAt` 而不是新增；跨 scope 不合并
  （同一个偏好在 bot 与 team 各一份是合法的，检索时按 scope 权重排序）。

### 4.3 存储与检索（不引入第三方依赖）

- **写入**：`snapshot.json`（全量、原子 rename）+ `journal.jsonl`（追加、fsync 可选）。
  启动时 snapshot + journal 重放；journal 超过阈值或启动时压缩。
- **索引**：内存倒排索引（tag）+ trigram 索引（正文，CJK 友好，不需要分词器）。
- **检索**：`query` → 取 trigram 交集候选 → 打分（词面覆盖 + importance + 时间衰减 + scope 权重）
  → 截断到预算。默认返回 5–10 条、单条 ≤ 400 字。
- **规模假设**：单机 1 万条、200 字/条 → 约 2 MB 数据 + 索引，进程内内存可接受；
  超过 10 万条再评估换 SQLite（那时按 AGENTS §12 走 ADR，引入 `modernc.org/sqlite`）。
- **耐久**：每次写入后 journal 追加；`daily-backup` 在启动时把 snapshot 复制到
  `memory/backup-YYYYMMDD.json`，保留 7 份。
- **损坏恢复**：journal 解析失败时截断到最后一条合法记录并记日志；snapshot 损坏则
  从备份恢复，绝不静默清空。

### 4.4 协议（新增 host 扩展 `memory`）

| 方法 | 参数 | 返回 |
|---|---|---|
| `host.memory.search` | `{query, scopes?, limit?, budgetBytes?}` | `{records:[...], usedBytes}` |
| `host.memory.write` | `{scope, text, tags?, importance?, source?}` | `{id, deduped}` |
| `host.memory.update` | `{id, text?, tags?, importance?}` | `{ok}` |
| `host.memory.forget` | `{id}` 或 `{scope, tags?}` | `{deleted}` |
| `host.memory.list` | `{scope?, limit?, offset?}` | `{records, total}` |
| `host.memory.stats` | `{}` | `{count, byScope, bytes, lastWriteAt}` |

- 宿主在 `hello` 的 `extensions` 里加 `memory`；未声明时 `memory-helper` 回落文件模式
  （CLI/测试不受影响）。
- `sessionId` 由适配器填入；宿主用**会话绑定表**（supervisor 已有的 session→bot 映射）
  解析身份，解析不到就 `memory.denied`，不允许「匿名全局写」。
- 错误码沿用现有 seam 错误码：`memory.not_found` / `memory.denied` / `memory.invalid` /
  `memory.unavailable`。

### 4.5 迁移

1. 启动时扫描 `HomeRoot/bots/*/data/memory.json`、`HomeRoot/teams/*/memory.json`。
2. 逐条导入（scope 按目录推导），`hash` 去重；写 `memory/.migrated` 标记。
3. 原文件**原地保留**，并在文件头写 `"migratedTo": "memory.db"` 字样？不：JSON 不能加注释，
   改为在 `memory/` 下记一份 `migration-report.json`（来源、条数、时间）。
4. 机器人包 `.adabot` 导出改为**从服务查询该 bot 可见 scope** 生成 `data/memory.json`，
   保证旧包格式仍可读；导入仍先写文件再导入服务（或直接写服务）。
5. 回滚：`memory/.migrated` 存在时服务才启用；删除该标记即回落文件模式（数据仍在原文件里）。

### 4.6 工作量与风险

| 项 | 估算 |
|---|---|
| `internal/memory`（存储/索引/检索/迁移） | ~800–1000 行 + 测试 |
| host 扩展注册与身份解析 | ~200 行 |
| `memory-helper` 双模式 | ~150 行 TS |
| 设置/统计入口（可选） | ~200 行 UI |
| 迁移与回滚测试 | ~400 行 |

风险：
- **检索质量**：trigram 对中文召回不如分词，先把「词面覆盖 + tag + importance」做对，
  向量检索留到 §6。
- **scope 越权**：身份解析必须 fail-closed；用现有审批/提问的 session 绑定做单一来源。
- **写放大**：每次 `memory_write` 一次 RPC，延迟目标 P95 < 10ms（本机 IPC），可接受。

## 5. 方案 B：单一 agent 进程（评估）

### 5.1 已经具备的部分

- 一条 RPC 连接可以承载多个会话（`session.create/prompt/cancel/close`）。
- `session.create` 可以带 `cwd`，`workspace` 服务按会话绑定（`docs/workspace-plugin.md`）。
- `fs-local` / `shell-local` 已经通过 `workspace.ResolveHost(ctx, …)` 按调用 ctx 解析根，
  不是写死进程 cwd。

### 5.2 硬缺口：会话级配置

| 配置 | 现在来源 | 单进程要求 | 涉及位置 |
|---|---|---|---|
| 权限 / 沙箱模式 | `ADA_BOT_PERMISSION` → 进程内 `policy/fs-sandbox` 构造 | 每会话 profile；fs/shell guard 按调用 ctx 取模式 | `plugins/policy/fs-sandbox`、`shell-guard`、`sandbox` registry |
| 模型 / 供应商 / thinking / apiKey | `ADA_LLM_*` → provider 配置 | 每会话 profile；`llm` 请求按会话选 provider/model | `plugins/provider/llm-openai`、`core/agent-loop` |
| instruction | `ADA_BOT_INSTRUCTION` → `core/system-prompt` | 每会话 profile | `plugins/core/system-prompt` |
| 技能作用域 | `ADA_SKILL_*` 目录 → `applySkillScopes` 进程配置 | 每会话目录集合；`skill-helper` 按会话取 | `platform/host/cli`、`plugins/tool/skill-helper` |
| 记忆 / MCP / 任务 / 定时任务路径 | `ADA_RPC_*_FILE` → 插件 config | 每会话路径；插件按会话取 store | `memory-helper`、`mcp-client`、`task-helper`、`schedule-helper` |
| 插件目录 / 停用列表 | `ADA_RPC_PLUGIN_DIRS` / `_DISABLE_PLUGINS` | 装配期全局，运行期按会话过滤 | `platform/host/cli`、`platform/assemble` |
| 审批 / 提问路由 | 已按请求 id（`team-bot` 修复） | 单进程内按 session 归属 | `seam/approval`、`seam/ask`、`control` |

估算：**约 10 个消费点**需要从「进程 env / 装配期配置」改成「按 `session.Meta` 的 profile 解析」，
并且 `session.Meta` 要扩字段（`BotID`、`TeamID`、`Permission`、`Instruction`、`Paths`…）。
这是一次**协议 + 5 个插件**的改动，不是小修。

### 5.3 风险

1. **JS 运行时是单线程**（moejs）：多个会话同时跑轮次会串行；一个长时间的 JS 调用会
   卡住所有会话。当前「每 workspace 一进程」正好用进程边界隔离了这一点。
2. **单点故障**：进程崩溃/被升级重启 = 所有机器人一起断；现在的保活与重启都是
   实例级（`supervisor`），改成进程池后语义要重写。
3. **状态共享**：memory-helper、mcp-client、task/schedule 都有进程内缓存，按会话分片后
   等于在进程内做「多租户」，一个切片泄漏会影响别人。
4. **审批/提问/任务**：copy 任务当前是独立进程（独立 workspace + 独立权限），单进程需要
   in-process 子会话 + 每任务 workspace 绑定，语义与失败隔离都要重新验证。

### 5.4 折中：进程池

先不做「一个进程」，而做**按项目组分池**：同一个项目组（同一 workspace、同一套
配置/技能/MCP）合并进一个进程，不同项目组仍分开。收益（进程数下降、记忆/启动开销下降）
拿到了，风险（跨组共享运行时）不引入。统一记忆服务（方案 A）与池大小无关，仍然成立。

### 5.5 可行性判定

- **协议层可行**；**工程成本集中在会话级配置下沉**；**主要风险是运行时串行与单点故障**。
- 建议：先做 A；B 用一次 spike 验证两件事：
  1. 单进程同时跑 2 个 bot 各 1 轮，P95 时延与两进程相比退化 ≤ 30%；
  2. 一个插件 panic/阻塞时，其他会话是否仍可继续（失败隔离）。
  两项都过，再按「组内合并 → 全量」分两步走；任一不过，停在进程池。

## 6. 开放问题（需要拍板）

1. **默认可见性**：`global` 记忆是否所有 bot 可读？建议「读：global + 自己 bot + 自己 team」，
   写必须显式 scope；跨团队共享默认关闭。
2. **谁能写 global**：只允许用户/宿主，还是允许 agent（带审批）？建议先只允许宿主与用户
   （`retrospect` 写 bot scope）。
3. **团队记忆写权限**：保持「宿主单写者」，agent 只能读；`team_memory_*` 工具仍走宿主。
4. **检索是否引入向量**：先不做；需要时按 AGENTS §12 引入依赖并写 ADR（嵌入模型、
   维度、索引存储、离线可用性）。
5. **单进程下 bot 重启语义**：会话级「软重启」（清缓存 + 重建 provider）还是整池重启？
6. **迁移后的旧文件**：保留多久、是否在 UI 里提供「导出为 JSON」。

## 7. 分期与验收

| 期 | 内容 | 验收 |
|---|---|---|
| P0 | 宿主记忆服务（A）：库/索引/scope/身份/迁移；`memory-helper` 双模式 | 两个不同项目的机器人互相检索到 `global` 记忆；并发写 1000 条无丢失；迁移后条数一致；无宿主环境测试全绿 |
| P1（2026-12-15 已实现） | 团队记忆并入服务；`.adateam` 记忆快照改从统一记忆生成/读入 | 团队记忆与 bot 记忆同库不同 scope；旧 `.adateam` 仍可导入（见 [team-items.md](team-items.md)） |
| P2 | 单进程 spike（2 bot / 2 workspace / 并发 + 失败演练） | §5.5 两条判据 |
| P3 | 进程池（同项目组合并） | 进程数下降、时延不退化、单 bot 故障不扩散 |
| P4 | （可选）全量单进程 | 与 P3 同判据，且重启/升级路径验证 |

回滚：P0/P1 删 `memory/.migrated` 即回落文件模式（原文件未删）；P2 起每期都有
`--single-process=false` 的开关，默认关闭。

## 8. 参考

- `ada_chat/internal/bot/supervisor.go`：进程分组、`baseEnv`、看门狗。
- `ada_chat/internal/app/home.go`：家目录布局（`bots/<id>/data/memory.json`、`teams/<id>/memory.json`）。
- `ada_chat/internal/app/team_memory.go`：宿主侧团队记忆（单写者）。
- `ada_go/docs/seam-host.md`：`host.*` 扩展方法与 fail-closed 边界。
- `ada_go/docs/workspace-plugin.md`：多会话同进程的工作区绑定。
- `ada_go/docs/seam-session.md`：`session.Meta` 与并发语义。
- `ada_go/docs/prompt-cache.md`：为什么召回必须走请求尾部注入。
- `ada_chat/docs/team.md` §4：团队记忆与个人记忆的现有分工。
