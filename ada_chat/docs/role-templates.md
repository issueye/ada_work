# 机器人角色模板

新建机器人、创建编排成员时可以从内置角色模板快速开始：点角色卡填入
职责提示词与权限，并在创建时把配套技能装进机器人私有技能目录。编排
本身见 [orchestration.md](orchestration.md)；没有建组模板，编排由
leader 在协作页开启、逐个加成员。

模板随应用交付，不写入 `Prefs.BotTemplates`；升级应用即可更新资料，
也不占用户的模板列表。用户在机器人右键「存为机器人模板」保存的仍是
自定义模板，两类模板共用 `bot_add(template=key)`。

## 内置角色

| Key | 角色 | 默认权限 | 配套技能 |
|---|---|---|---|
| `role-project-manager` | 项目经理 | 工作区修改 | `leader-orchestration` 编排 Leader（职责/交付/监听三合一）；`project-planning` 项目计划与里程碑；`risk-and-change` 风险与变更控制；`stakeholder-update` 项目状态沟通 |
| `role-researcher` | 研究员 | 工作区修改 | `research-playbook` 研究与证据核查；`source-verification` 来源可信度核查；`comparison-and-benchmark` 方案对比与竞品分析；`technical-spike` 技术预研与验证 |
| `role-programmer` | 程序员 | 工作区修改 | `software-implementation` 软件实现与验证；`codebase-navigation` 代码库导航；`debugging-root-cause` 调试与根因分析；`code-review` 代码审查 |
| `role-tester` | 测试 | 工作区修改 | `quality-assurance` 质量保障与验收测试；`test-design` 测试用例设计；`bug-reporting` 缺陷报告与分诊；`automation-testing` 自动化测试工程 |
| `role-product-manager` | 产品经理 | 工作区修改 | `product-requirements` 产品需求分析；`user-research-synthesis` 用户研究整理；`prioritization-and-roadmap` 需求优先级与路线图；`acceptance-criteria` 验收标准设计 |

每个模板有名称、一句话介绍、默认图标与颜色、系统提示词（职责）、灵魂（人格/语气/价值观，创建时写进家目录 `SOUL.md`，注入在职责之前）、权限和技能 id。
资料集中在 `internal/app/role_templates.go`；技能正文在
`internal/app/role_skills/<id>/SKILL.md`，通过 `go:embed` 随二进制发布。
五个角色各 4 个技能，共 20 个互不重复，按角色职责拆成可直接使用的方法，
避免一个提示词式的「大技能」包办一切。项目经理的编排职责、交付派单与
后台监听提醒处理合并为一份 `leader-orchestration`。

## 技能怎么生效

创建机器人时，`Bot.Template` 记下模板 key；`newBot` 把模板绑定的技能写到
`<BotHome>/skills/<skill-id>/SKILL.md`（机器人私有技能，只对这个机器人
生效，不写进项目目录，也不共享给名单其他成员）。已经存在的同名技能
不覆盖，避免升级或复用机器人时冲掉用户修改。写入后调用
`InvalidateSkills()`，能力抽屉立刻能看到。

旧版本创建的角色机器人（`Bot.Template` 仍是内置 key）在启动恢复时也会
补齐新增技能：`ensureTemplateSkills` 只补缺失的 SKILL.md，不覆盖用户
改过的同名文件。任意机器人成为 leader 时还会由 `ensureLeaderRoleSkill`
补装 `leader-orchestration`（已有同名技能不覆盖），因此非项目经理模板
的 leader 也有编排职责说明。旧三份技能目录（`leader-responsibilities` /
`project-delivery` / `leader-watch`）不自动删除，留给用户自行清理。

技能沿用 `skill-helper` 的发现规则和 `autoInject`：每轮请求的系统区会带
技能清单，模型按需用 `skill_show` 读正文。角色提示词只写「你是谁、
怎么判断」，具体流程、检查清单、交付格式和边界放在配套技能里。

## 新建机器人时

「添加机器人」的基本页顶部是五张紧凑角色卡。点一张：

- 填入介绍、系统提示词、权限、图标和颜色；
- 若名称还没填（或仍是上一张角色卡自动填的名字），生成在当前工作台
  唯一的默认名；
- 记住 `Bot.Template`，因此用户点「创建」时就会安装配套技能；
- 名称、工作目录、模型和提示词仍可修改；模板是默认值，不是强制配置。

没有自定义模板时不再额外显示「从模板创建」下拉框，五个角色卡已覆盖
入口；用户保存过模板时仍显示该下拉框。协作页「创建成员」与添加机器人
表单选加入名单时同样可用角色卡，创建出的成员自动入名单并安装技能。

模型侧 `bot_template_list` 同样能看到内置角色；
`bot_add(template="role-programmer")` 会套用资料并安装技能，仍受发起方
的权限上限约束；`bot_add(template=..., orchestration=true)` 直接建为
调用方编排的成员。

## 边界

- 用户把现有机器人「存为机器人模板」时仍只存资料，不复制它的技能；
  如需同款技能，用内置角色模板或另行导出机器人包。
- 角色模板不是能力隔离策略：它们是提示词与工作流技能，不替代
  `permission`、审批或工具权限。
- 模板 key 以 `role-` 开头；`BotTemplateByKey` 先查内置模板，
  用户模板重名时内置优先。

## 验证

```powershell
cd ada_chat
go test ./internal/app -run 'Test(BuiltinRole|LeaderOrchestration|AddBotFromRole|BuiltinRoleTemplateThrough|CreateOrchMemberFromRole)'
go test ./internal/ui -run 'TestBotDialogRoleTemplateQuickCreate'
go test ./internal/bot -run 'TestRPCBotTemplates'
```

`role_templates_test.go` 覆盖内置资料/技能、模板建机器人、模型侧
`bot_add` 与编排成员创建；`role_template_ui_test.go` 覆盖新建机器人的
角色卡点击创建路径。
