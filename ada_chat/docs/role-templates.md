# 机器人角色模板与项目组模板

> 状态：已实现（2026-12-15）。新建机器人、创建组员和新建项目组都可以从内置模板快速开始。

## 内置角色机器人模板

模板随应用交付，不写入 `Prefs.BotTemplates`；升级应用即可更新资料，也不占用户的模板列表。
用户在机器人右键「存为机器人模板」保存的仍是自定义模板，两类模板共用 `bot_add(template=key)`。

| Key | 角色 | 默认权限 | 配套技能 |
|---|---|---|---|
| `role-project-manager` | 项目经理 | 工作区修改 | `leader-responsibilities` Leader 职责与边界；`project-planning` 项目计划与里程碑；`project-delivery` 项目交付管理；`leader-watch` 后台监听提醒处理；`risk-and-change` 风险与变更控制；`stakeholder-update` 项目状态沟通 |
| `role-researcher` | 研究员 | 工作区修改 | `research-playbook` 研究与证据核查；`source-verification` 来源可信度核查；`comparison-and-benchmark` 方案对比与竞品分析；`technical-spike` 技术预研与验证 |
| `role-programmer` | 程序员 | 工作区修改 | `software-implementation` 软件实现与验证；`codebase-navigation` 代码库导航；`debugging-root-cause` 调试与根因分析；`code-review` 代码审查 |
| `role-tester` | 测试 | 工作区修改 | `quality-assurance` 质量保障与验收测试；`test-design` 测试用例设计；`bug-reporting` 缺陷报告与分诊；`automation-testing` 自动化测试工程 |
| `role-product-manager` | 产品经理 | 工作区修改 | `product-requirements` 产品需求分析；`user-research-synthesis` 用户研究整理；`prioritization-and-roadmap` 需求优先级与路线图；`acceptance-criteria` 验收标准设计 |

每个模板有名称、一句话介绍、默认图标与颜色、系统提示词、权限和技能 id。资料集中在
`internal/app/role_templates.go`；技能正文在 `internal/app/role_skills/<id>/SKILL.md`，
通过 `go:embed` 随二进制发布。项目经理有 6 个技能（新增职责边界与监听提醒处理），其余角色各有
4 个，共 22 个互相独立的技能，按角色职责拆成可直接使用的方法：例如项目经理把职责边界、计划、执行、风险、沟通分开，测试把用例设计、缺陷报告、
自动化测试与验收流程分开，避免一个提示词式的“大技能”包办一切。

### 技能怎么生效

创建机器人时，`Bot.Template` 记下模板 key；`newBot` 把模板绑定的技能写到
`<BotHome>/skills/<skill-id>/SKILL.md`。这是**机器人私有技能**，只对这个机器人生效：
不写模板文件到项目目录，也不会共享给同组其他成员。已经存在的同名技能不覆盖，避免升级或
复用机器人时冲掉用户修改。写入后调用 `InvalidateSkills()`，能力抽屉立刻能看到。

旧版本创建的角色机器人（`Bot.Template` 仍是内置 key）在启动恢复时也会补齐新增技能：
`ensureTemplateSkills` 只补缺失的 SKILL.md，不覆盖用户改过的同名文件，因此升级后原本
旧机器人会在启动恢复时补齐各自模板的全部技能。任意机器人成为 leader 时还会由
`ensureLeaderRoleSkill` 补装 `leader-responsibilities`（已有同名技能不覆盖），因此换成
非项目经理模板的 leader 也有职责边界说明。

技能沿用现有 `skill-helper` 的发现规则和 `autoInject`：每轮请求的系统区会带技能清单，
模型按需用 `skill_show` 读正文。角色提示词只写“你是谁、怎么判断”，具体流程、检查清单、
交付格式和边界放在配套技能里。

### 新建机器人时

「添加机器人」的基本页顶部是五张紧凑角色卡。点一张：

- 填入介绍、系统提示词、权限、图标和颜色；
- 若名称还没填（或仍是上一张角色卡自动填的名字），生成在当前工作台唯一的默认名；
- 记住 `Bot.Template`，因此用户点「创建」时就会安装配套技能；
- 名称、工作目录、模型和提示词仍可修改；模板是默认值，不是强制配置。

没有自定义模板时不再额外显示「从模板创建」下拉框，五个角色卡已覆盖入口，也避免把权限等
常见字段挤出对话框。用户保存过模板时仍显示该下拉框。

模型侧 `bot_template_list` 同样能看到内置角色；`bot_add(template="role-programmer")`
会套用资料并安装技能，仍受发起方的权限上限约束。

## 内置项目组模板

| Key | 名称 | 角色（前者为 leader） | 适用 |
|---|---|---|---|
| `software-delivery` | 软件交付组 | 产品经理、**项目经理**、研究员、程序员、测试 | 从需求、调研、实现到验收的完整交付 |
| `lean-delivery` | 精简研发组 | **项目经理**、程序员、测试 | 范围明确、无需专门调研和产品细化的小改动 |

`CreateTeamFromTemplate(key, TeamInput)` 负责创建：

1. 校验模板、工作区和唯一的 leader 角色；
2. 每个角色先找「来源模板为该角色、当前没有加入任何项目组」的机器人并复用；
3. 没有可复用的，就按角色模板新建机器人（自动起唯一名字并安装技能）；
4. 用模板选出的 leader 和成员调用 `CreateTeam`；
5. 失败时撤回本次新建的机器人和它们的家目录，不把半成品留在工作台。

调用方填的名称、描述、工作区、组家目录、隔离模式和共享插件保持；没填描述时使用模板的
描述。项目组描述现在会进入团队前置说明，每轮先告诉成员这个组为什么存在、按什么方式协作。

### 新建项目组时

「新建项目组」对话框顶部有「从模板开始」卡片。选中后：

- 填默认组名和描述，并显示将创建/复用的角色（标明 leader）；
- 不再展示手工 leader / 成员选择，成员由模板决定；
- 工作区、组家目录、隔离模式、共享插件和名称仍可修改；
- 点「创建」调用 `CreateTeamFromTemplate`，成功后打开 leader 会话。

不开模板时，原有的选现有机器人、先建空组再逐个创建组员的流程不变。「新建组员」表单同样
有角色卡，创建出的组员自动入组并安装自己的角色技能。

## 边界

- 目前不提供用户自定义项目组模板的存储与编辑；`teamTemplateCards` 只读内置两张。
- 用户把现有机器人「存为机器人模板」时仍只存资料，不复制它的技能；如需同款技能，用内置
  角色模板或另行导出机器人包。
- 角色模板不是能力隔离策略：它们是提示词与工作流技能，不替代 `permission`、审批或工具权限。
- 模板 key 以 `role-` 开头；`BotTemplateByKey` 先查内置模板。用户模板重名时内置优先。

## 验证

```powershell
cd ada_chat
go test ./internal/app -run 'Test(BuiltinRole|AddBotFromRole|BuiltinRoleTemplateThrough|BuiltinTeamTemplates|CreateTeamFromTemplate)'
go test ./internal/ui -run 'Test(BotDialogRoleTemplateQuickCreate|TeamDialogTemplateQuickCreate)'
go test ./internal/bot -run 'TestRPCBotTemplates'
```

`role_templates_test.go` 覆盖内置资料/技能、模板建机器人、模型侧 `bot_add`、模板建组、
复用、去重命名和失败回滚；`role_template_ui_test.go` 覆盖新建机器人和新建项目组的点击
创建路径。需要截图时设置 `ADA_CHAT_SHOT_DIR`，测试会写出四张模板对话框截图。
