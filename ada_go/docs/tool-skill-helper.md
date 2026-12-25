# tool-skill-helper.md — 技能工具（SKILL.md）

`plugins/tool/skill-helper` 是一个 **TS 工具插件**：把「技能」目录暴露成模型可调用的
`skill_list` / `skill_show` / `skill_scaffold`。技能是**数据**（Markdown + 附带文件），
不是可执行代码；它解决的问题是「让模型在需要时按需加载一份操作手册，而不是把所有流程塞进系统提示」。

> 与 `memory-helper` 的区别：记忆是**事实**（称呼、偏好、项目背景），技能是**步骤**
> （怎么做一类任务、有哪些坑）。记忆按会话召回，技能按名字按需读取。

## 目录约定

五个作用域（workspace/bot/leader/global/plugin），id 一律带作用域前缀：

```text
<项目目录>/.ada/skills/<id>/SKILL.md            # workspace:项目自带(默认)
<项目目录>/skills/<id>/SKILL.md                 # workspace:旧位置,继续装载
<家目录>/bots/<机器人id>/skills/<id>/SKILL.md      # bot:只给这个机器人
<家目录>/bots/<leader id>/orchestration/skills/<id>/SKILL.md  # leader:编排名单共享
<配置目录>/.ada/skills/<id>/SKILL.md          # global:所有机器人共享
<插件目录>/skills/<id>/SKILL.md               # plugin:插件自带
<id>/references/*.md                          # 附带文件(按相对路径读取)
<id>/scripts/*                                # 附带文件(本插件只读,不执行)
```

**不再有虚拟环境**:这些位置一律用**绝对路径**,清单与配置里用占位符表达,
宿主在装配期展开(`platform/host/cli` 的 `expandSkillPlaceholders`):

| 占位符 | 默认目录 |
|---|---|
| `${GLOBAL_PATH}` | `<配置目录>/.ada/skills` |
| `${WORKSPACE_PATH}` | `<项目目录>/.ada/skills`（跟着仓库走） |
| `${BOT_PATH}` | `<家目录>/bots/<机器人 id>/skills` |
| `${LEADER_PATH}` | `<家目录>/bots/<leader id>/orchestration/skills` |

读走 fs-local 的只读白名单(`ReadRoots`),新建技能走**可写白名单**(`WriteRoots`,
见 [ADR 0032](adr/0032-fs-local-write-roots.md))——两张表都由宿主按自己算出来的目录注入。

作用域目录由**宿主**算好交给插件（`platform/host/cli` 的 `resolveSkillScopes` /
`applySkillScopes`），环境变量：

| 变量 | 作用 |
|---|---|
| `ADA_SKILL_GLOBAL` | 全局技能目录（绝对路径）；没有就没有全局技能 |
| `ADA_SKILL_LEADER` | 编排共享技能目录（leader 家目录下 `orchestration/skills` 绝对路径；任务进程用所属 leader 的、leader 常驻用自己的，普通成员常驻不注入） |
| `ADA_SKILL_BOT` | 当前机器人的私有技能目录（宿主按家目录算好直接给出，不再需要「根目录 + id」两步推导） |

bot 作用域为什么按机器人 id 再分一层：多个机器人可能共用同一个工作区，一个共享目录
表达不了「只给这个机器人」。leader 作用域只在任务进程与 leader 常驻进程里注入：
普通成员可能在多个 leader 名单里，常驻时不替它选。CLI 下没有编排实体，
`${LEADER_PATH}` 用到时会点名报错。

`SKILL.md` 头部是简单 YAML 头（只解析 `key: value`，支持引号；不引入 YAML 库）：

```markdown
---
name: PDF 处理
description: 需要拆分/合并/抽取 PDF 时使用
version: 1.0.0
---

# PDF 处理

1. 先看 references/checklist.md；
2. 用 scripts/pdf_split.py …
```

没有头部时整篇都是正文，技能名取目录名。

## 随包附带的技能

`ada_go/skills/` 下的目录会随发布包复制到 `<包>/workspace/.ada/skills`（没有桌面宿主时 CLI 的 workspace 作用域位置）：

- `ada-plugin-authoring`:新建插件最短路径(第一步必须 `plugin_scaffold`、禁止手写目录新建;细节单源在 plugin-helper 自带技能「写一个插件」);
- `ada-context-injection`:给会话补上下文的三条通道与正确用法——派生提醒走 `llm/request`
  (稳定插头部、易变追加末尾,位置决定前缀缓存命中),会话事实走 `session.inject`,
  展示只走 `control/update` 上报;附模板、红线与自检;
- `problem-solving`:排障/实现/设计任务的收敛流程——先目标与证据、一次只验证一个假设、
  同一假设最多试两次、连续三个无信息动作就停,避免重复搜索/空转思考/无效工具调用。
  当前项目也可以把它复制到工作区的 `skills/` 或 `.ada/skills/` 立即使用。

## 工具

| 工具 | 输入 | 行为 |
|---|---|---|
| `skill_list` | `query?` | **每次调用都重扫**各作用域目录，找 `SKILL.md`/`skill.md`，输出「名称 (id): 描述 [目录]」（global/plugin 只给 id 不给宿主路径，免得模型顺着绝对路径去 `ada:fs` 里撞沙箱）；`query` 匹配名称/描述/目录名；缺 `SKILL.md` 的目录列进「跳过」 |
| `skill_show` | `name`, `file?` | 按 id 或名称找到技能：默认读 `SKILL.md`，输出名称、描述、版本、路径、附带文件列表与**去掉 frontmatter 的正文**；给 `file` 时只读该技能目录内的相对文件 |
| `skill_scaffold` | `name`, `description?`, `version?`, `id?`, `scope?`（`workspace`/`bot`/`leader`） | `workspace`（默认）写 `<项目目录>/.ada/skills`；`bot` 写当前机器人家目录的 `skills/`；`leader` 写编排目录的 `skills/`（名单共享）。`version` 默认 `1.0.0`，只允许单行版本字符串；**目标都是绝对路径**；已存在则拒绝，不覆盖 |

结果边界：正文超过 24 KiB 截断并标注原长度；递归列附带文件上限 60 条；扫描技能上限 200 个。

## 配置

宿主注入的键（由 `applySkillScopes` / `applyPluginSkills` 写入，一般不用手改）：

```json
{
  "skill-helper": {
    "skillEntries": [{ "scope": "plugin", "id": "...", "path": "...", "body": "..." }],
    "scopeDirs": [{ "scope": "workspace", "dir": "E:/proj/skills" }],
    "scaffoldWorkspace": "E:/proj/.ada/skills",
    "scaffoldBot": "C:/Users/me/.ada/home/bots/7/skills",
"scaffoldLeader": "C:/Users/me/.ada/home/bots/2/orchestration/skills",
    "selfBot": "21",
    "autoInject": true,
    "maxIndexSkills": 50,
    "maxDescRune": 80,
    "maxIndexBytes": 4096,
    "maxPreloadBytes": 16384
  }
}
```

- `skillEntries` 是宿主读好的插件技能（正文随配置送进来）；
- `scopeDirs` 是**绝对路径**的作用域目录，插件每次调用都按它重扫——清单不能停在
  装配期快照上，否则新建/删掉的技能要等进程重启才反映出来；
- `scaffoldWorkspace` / `scaffoldBot` / `scaffoldLeader` 是**绝对路径**的写入目录（后两个为空表示
  bot 作用域只读：宿主没给出属于本工作区的私有目录，例如任务副本指向基准工作区时）。
  这两个目录同时进 fs-local 的 `writeRoots`，否则写入会被按「不支持的虚拟根」拒绝。

`autoInject`（默认 `false`）打开后，技能清单会**随每次模型请求自动注入**一条 system 消息；
其余键限制注入体积：最多列 `maxIndexSkills` 个技能、每条描述截到 `maxDescRune` 字符、
整段最多 `maxIndexBytes`（超出部分截断并提示用 `skill_list` 看全部）。
`maxPreloadBytes` 限制「必读技能」正文的总预算，默认 16 KiB。

## 自动注入（autoInject）

为什么是「随请求」而不是「启动时缓存」:注入只改写 `llm/request`，不写进 session，
所以第二轮开始模型就看不到清单了；因此每轮都重新扫描并注入（与 `memory-helper` 的
`autoRecall` 同一语义）。扫描与 `skill_list` 共用一份实现，**没有启动期缓存**，
新建的技能下一轮请求就会出现。

注入形态:

```text
【可用技能】
可用技能(2 个;需要步骤细节时先 skill_show name=<id>):
- GitHub Trending 榜单报告 (github-trending-report): 需要抓取并按语言/周期整理 GitHub Trending 榜单……
- PDF 处理 (pdf-tools): 需要拆分/合并/抽取 PDF 时使用

【必读技能】
以下技能要求在开始任务前遵守;正文已注入本轮上下文,不需要再调用 skill_show。
## problem-solving (problem-solving)
...
```

`SKILL.md` 头部写 `always: true` 的技能会在同一 system 消息里**注入完整正文**，
这样模型在第一次思考前就拿到做法，而不是只看到名字后跳过 `skill_show`。
当前 `problem-solving` 技能就是这种必读技能。

边界:

- **没有技能时不注入**（避免每轮塞一条空消息）；扫描失败只记日志，不影响模型请求。
- 清单只列名称、id 与一行描述；`always` 技能的正文按 `maxPreloadBytes` 截断。
- 请求里已经带 `【可用技能】` 标记时跳过，防止同一请求被重复派发时重复插入。
- 位置在首条 system 之后（与 `context-inject` / `memory-helper` 的注入消息并列）；
  注册优先级 **100**（记忆 120、后台结果 150、工作区上下文 200 之后），
  去重与插入由 `ada:prompt` 的 `hasSystemSection` / `insertSystemSection` 统一。
- 需要宿主提供 `ctx.waterfall`；没有时装配期直接报错，不静默降级。

## 安全边界

- 全部文件操作走 `ada:fs`：`fs-sandbox` / `workspace-guard` / 只读工作区照常生效；
  本插件不直接 `os.ReadFile`，也没有第二条读写路径。
- 作用域目录都在 fs 虚拟根之外（global/bot/workspace/plugin），靠 `fs-local` 的**只读白名单**
  `readRoots` 才读得到（由 `applySkillScopes` 注入，只放开 `OpRead`/`OpList`）；
  新建技能走**可写白名单** `writeRoots`（只放开 `OpWrite`/`OpEdit`，见 ADR 0032）。
- `skill_show` 的 `file` 只接受**技能目录内的相对路径**：拒绝 `..` 与绝对路径，
  因此 `file: ../../etc/passwd` 会被挡在插件参数层。
- 插件只读技能内容，**不执行** `scripts/` 里的任何东西；要执行交给 `shell-helper`（并受其策略约束）。
- `skill_scaffold` 会写文件，因此只读工作区下会失败——这是策略生效，不是插件缺陷。

## 示例

```json
{
  "name": "skill-helper",
  "plugins": ["../agent/plugins", "../../plugins/tool/skill-helper"],
  "disable": ["llm-openai", "session-jsonl"],
  "patch": { "agent-loop": { "model": "replay" } }
}
```

```text
ada plan --preset examples/skill/skill.preset.json
```

模型侧建议流程（发布 preset 的系统提示已包含）：

1. 不确定有没有对应技能时先 `skill_list`（可带 `query`）；
2. 命中后用 `skill_show` 读正文，需要细节再 `skill_show file=references/...`；
3. 用户要求沉淀新流程时用 `skill_scaffold`，再按需补附带文件（`write_file`）。

## 已知边界

- 头部只解析单行 `key: value`；多行 YAML（`|`/`>` 块）会按字面保留在描述里，不展开。
- `version` 是 SKILL.md frontmatter 里的可选单行字段（如 `1.0.0`）；旧技能没有它时按「未标注」
  处理。桌面 `ada_chat` 的技能明细同样展示版本；`skill_scaffold` 只接受字母、数字与 `. + _ -`。
- 技能目录名与 frontmatter `name` 不一致时，两者都能用来查找；`id` 始终是目录名。
- 不做热更新缓存：每次调用都重新扫描，技能少时开销可忽略（上限 200 个目录）。
- 默认不注入；开了 `autoInject` 才把清单带进每轮请求。注入的是**索引**而不是正文——
  正文只有模型主动 `skill_show` 才会进入上下文。
- `autoInject` 每轮都会增加一条 system 消息（受 `maxIndex*` 限制）；技能很多时
  建议保留默认 50 条上限，让模型用 `skill_list` 查全量。
