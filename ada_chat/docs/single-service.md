# 单一服务与统一记忆

结论先行：**统一记忆已落地，单进程未做**。所有会话的长期记忆由桌面宿主
`ada_chat` 进程内的统一记忆服务管理（单写者、单库、按作用域分区）；
「所有会话只跑一个 agent 进程」仍是设计，成本不在协议，在会话级配置下沉。
两者拆开是对的：统一记忆收益大、风险低，单进程是另一项工程。

工具面见 [tool-memory-helper.md](../../ada_go/docs/tool-memory-helper.md)，
编排共享记忆见 [orchestration.md](orchestration.md) §8，家目录见
[bot-home.md](bot-home.md)。

## 统一记忆（已实现）

- 存储：`ada_chat/internal/memory` 的 `Store` 接口 + 内置文件实现
  （默认 `<家目录根>/memory.json`，原子快照、倒排索引、CJK 二元组检索）。
  换向量实现只需实现 `Store`，检索目前是词面（ASCII 整词 + CJK 二元组
  + 重要度），不含向量。
- 入口：`ada_chat/internal/bot/memory_host.go` 的 `host.memory.*`
  （search/write/update/forget/list/read/stats），身份从「agent 会话 →
  机器人」绑定解析，agent 不能自己声明身份。`memory-helper` 是纯客户端：
  不持有存储，只做工具转发、自动召回与请求尾部注入（召回放请求末尾
  是为了前缀缓存）。
- 界面：用户菜单「记忆」整页（搜索/作用域筛选/统计/删除单条）直接读
  同一个 Store；选 leader 作用域可看编排共享记忆。
- 无宿主时（`ada agent` 直跑）没有记忆，工具明确报错——记忆是宿主能力，
  headless 不提供是已确认的取舍，不静默回落到各写各的文件。

### 作用域与可见性

| 作用域 | 可见性 | 谁能写 |
|---|---|---|
| `global` | 所有机器人 | 宿主/用户（agent 写 global 被拒绝） |
| `bot:<id>` | 只有这个机器人 | 该机器人的 agent（默认） |
| `leader:<leaderId>` | 该编排名单成员 | 名单成员经 `memory_write(scope="leader")`（多名单时写 `leader:<leaderId>`） |
| `session:<id>` | 单次会话 | 宿主（预留） |

读取时宿主按当前机器人算出可见集合再检索；同作用域正文相同则合并
（幂等），跨作用域不合并。编排共享记忆与个人记忆同在一个 Store，
`pinned` 映射 `importance=5`，`key`/作者/task 等放 `Record.Meta`。

### 迁移与不兼容

- 旧每机器人 `data/memory.json` 只在统一记忆文件不存在时一次性导入
  （`internal/app/memory_migrate.go`），原文件保留；这不是兼容读，
  服务只认自己的 `memory.json`。
- `memory-helper.path`、`ADA_RPC_MEMORY_FILE`、每机器人记忆读写路径
  已移除，不留开关。
- 旧项目组 `team:` 作用域与 `teams/<id>/memory.json` 不导入：启动时
  清除 `team:` 作用域并报条数，旧家目录不删除、明示路径。

## 单进程（未做，设计保留）

现状是 Supervisor 按工作目录分组起进程：同目录机器人共享一个 `ada rpc`
进程，每个进程经环境变量拿到一整套机器人级配置（权限、模型、技能作用域、
MCP/定时清单、插件目录等都是**进程级**）。一条 RPC 连接承载多会话、
`session.create` 带 `cwd` 按会话绑工作区，协议层是通的；硬缺口是
会话级配置：

| 配置 | 现在来源 | 单进程要求 |
|---|---|---|
| 权限/沙箱模式 | `ADA_BOT_PERMISSION` → 进程内 policy 构造 | 每会话 profile，fs/shell guard 按调用 ctx 取模式 |
| 模型/供应商/thinking/apiKey | `ADA_LLM_*` → provider 配置 | 每会话 profile，`llm` 请求按会话选 provider/model |
| instruction | 进程级 system-prompt | 每会话 profile |
| 技能作用域 | `ADA_SKILL_*` 目录 → 装配期配置 | 每会话目录集合，`skill-helper` 按会话取 |
| MCP/定时任务路径 | `ADA_RPC_*_FILE` → 插件 config | 每会话路径，插件按会话取 store |
| 插件目录/停用列表 | 装配期全局 | 运行期按会话过滤 |
| 审批/提问/任务路由 | 按请求 id / 会话归属 | 单进程内按 session 归属重新验证 |

风险：JS 运行时单线程，多会话同时跑轮次会串行；单点故障（进程崩溃/
升级重启 = 所有机器人一起断，保活与重启语义要重写）；memory/mcp/
schedule 等进程内缓存按会话分片等于进程内多租户；copy 任务当前是
独立进程（独立 workspace + 独立权限），单进程需要 in-process 子会话
+ 每任务 workspace 绑定，失败隔离要重新验证。

判定与下一步：先 spike 再决定，不要和别的改造捆绑。spike 判据：
单进程同时跑 2 个 bot 各 1 轮，P95 时延退化 ≤30%；一个插件 panic/
阻塞时其他会话仍可继续。两项都过才谈进程池/全量单进程；任一不过，
停在现状（统一记忆与进程数无关，仍然成立）。独立 memory 守护进程与
共享文件+文件锁已否决：前者违背「只通过 ada_chat 启动」，后者仍是
多写者、缓存不一致。

开放问题（未拍板）：向量检索是否引入（引入需走 ADR）；单进程下 bot
重启语义（会话级软重启还是整池重启）；旧记忆文件保留多久、是否提供
导出 JSON。
