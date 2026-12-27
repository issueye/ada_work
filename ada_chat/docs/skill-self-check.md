# 机器人技能定期自检（skill self-check）

> 状态：**五刀已落地**（来源边车 + 使用记录 + 确定性执行器 + 近重复保守合并 + 界面 +
> 合并后模型润色）。语义判定（哪两个技能该合并）仍由确定性规则完成，模型只润色结构。
> **实现口径（2026-12-16）**：模型不产出 merge/archive 计划、也不读取整库正文；候选与动作
> 全部由确定性规则得出。可选模型步骤只是对近重复合并后的正文润色，失败保留合并原文。
> 相关：[retrospect.md](../../ada_go/docs/retrospect.md)（技能生成）、
> [tool-skill-helper.md](../../ada_go/docs/tool-skill-helper.md)（技能读取/扫描）。
>
> **未实现项标注（记忆批 D 文档对账）**：下文 §3.1 方案 A 的「维护会话 +
> 模型产出 merge/archive 计划」、§5 的「新增 ≥8 触发 / 24 小时冷却 /
> 空闲才跑」、§6 步骤 3「模型判定」、§10 第 4 项维护会话**均未实现**——
> 现行实现是确定性规则判定 + 可选合并润色（见文首实现口径与 §13）。
> §10 第 2 项宿主 skill 服务已部分落地：`skill.write/touch/list`
> （list 为记忆批 C 回顾注入已有清单），read/meta/archive/restore/
> purge/writeMerged 是宿主内部函数、没有对 agent 暴露的方法。
> 阅读下文设计段落时以本标注与 §13 已实现范围为准。

## 1. 要解决什么

回顾现在会在形成可复用做法时自动生成机器人私有技能。技能只增不减会带来四种问题：

1. **重复**：同一主题被多次回顾，生成 `login-error-check`、`login-error-troubleshoot` 两个几乎一样的技能；
2. **碎片**：一个完整流程被拆成多个小技能，模型不知道先看哪个；
3. **过期**：技能引用的文件/命令/接口已经变了，照做会出错；
4. **冲突**：新旧技能给出不同做法，模型随机命中一个。

目标：机器人**定期自检自己的技能库**，在证据充分时合并重复/碎片、归档过期与冲突项、
删除无用技能；同时**绝不破坏用户手写或角色模板带来的技能**。

## 2. 现状与约束

| 事实 | 对设计的影响 |
|---|---|
| 技能是 `<bot home>/skills/<id>/SKILL.md`，由 skill-helper 扫描 | 自检的读写必须走同一份目录规则，不能另建存储 |
| 回顾通过 `host.skill.write` 写入，**目前没有来源标记** | 必须先补 provenance（来源/时间/内容指纹），否则无法区分「回顾生成」与「用户手写」 |
| 技能被模型读取是 `skill_show`（skill-helper 在 agent 进程里读文件） | 使用情况需要宿主侧记录；文件读取本身不会通知宿主 |
| 角色模板技能随机器人创建落进同一目录 | 必须排除 `origin=role`，且不因同名/相似被合并 |
| 桌面宿主常驻，agent 进程按需启动 | 定时触发必须放在 `ada_chat`，不能靠 agent 内的定时器 |
| 现有 `StartScheduleLoop`/team watch 已是「宿主内常驻循环」先例 | 自检循环沿用同一形态：宿主定时、UI 线程改状态、失败可观测 |

## 3. 关键决策

### 3.1 编排放宿主，判定借一次 agent 回合

| 方案 | 做法 | 结论 |
|---|---|---|
| A. **宿主编排 + 维护回合**（采纳） | `ada_chat` 常驻循环决定何时自检；起一个隐藏的「维护会话」，把候选技能压缩成目录+正文发给模型，模型只回 JSON 计划；宿主校验后执行文件操作 | 定时可靠、文件操作集中、可审计；模型只做判断，不直接拿删除权限 |
| B. agent 插件 + 工具 | `core/skill-curator` 提供 `skill_audit/skill_merge/skill_delete` 工具，由宿主定时器/计划任务触发一轮对话 | 模型可迭代阅读，但删除/合并权限进了 agent 工具面，风险与审计成本更高；触发仍要宿主 |
| C. 纯确定性 | 只按标题/正文指纹去重、按时间归档，不调模型 | 便宜但处理不了「语义重复/碎片/冲突」，也不满足「该合并的就合并」 |
| D. 物理删除 | 直接 `os.Remove` | 不可恢复；用户误点或模型误判无退路，否决 |

采纳 A：**模型只产出计划，宿主执行**。这样「谁有破坏权」只有宿主一处，
与现有 `skill.write` 只写自己目录的边界一致。

### 3.2 默认归档，延迟物理删除

- 「删除」= 移到 `.archive/<id>-<时间>/`，保留 30 天，可一键恢复；
- 30 天后或用户显式「彻底删除」才 `purge`；
- 合并的源技能也先归档，不直接删。

### 3.3 只自动处理「回顾生成且未被用户改过」的技能

- 用户手写 / 角色模板 / 导入 / 来源不明的技能：**只报告，不自动改**；
- 回顾生成的技能一旦被用户编辑（内容指纹变化）或标记 `locked`，自动降级为「仅报告」。

## 4. 数据模型

### 4.1 技能来源边车

每个技能目录下新增 `<id>/.ada-skill.json`（不放 SKILL.md，避免污染模型正文）：

```json
{
  "version": 1,
  "origin": "retrospect",          // retrospect | role | user | import | unknown
  "createdAt": "2026-12-16T00:00:00Z",
  "createdBy": "retrospect",
  "sourceTurns": ["turn-123"],
  "contentHash": "sha256:…",       // 写入时的 SKILL.md 指纹
  "lastUsedAt": "…", "usageCount": 3,
  "locked": false,                 // 用户标记「不要自动动它」
  "curator": { "lastCheckAt": "…", "lastAction": "merge-into:login-error-check" }
}
```

- `contentHash` 用来判断「用户是否改过」：当前文件指纹 ≠ 记录值 → 视为用户编辑，跳过自动操作。
- 没有边车的技能按 `unknown` 处理，永不自动合并/删除（只进报告）。
- 回顾写技能时同时写边车；角色模板安装时写 `origin=role`；skill-helper 新建时写 `origin=user`。

### 4.2 使用记录

- `skill_show` 成功返回正文时，skill-helper 调 `host.skill.touch(id)`：`usageCount++`、
  `lastUsedAt=now`；
- 只记「真的被读」，不把「出现在索引里」算成使用。

### 4.3 自检报告

- `<bot home>/data/skill-audit.json`：最近一次计划与结果；
- `<bot home>/data/skill-audit.jsonl`：追加审计日志（时间、动作、id、理由、模型/规则来源）；
- 报告只读给界面与用户，不写进模型会话，避免自检本身污染对话。

## 5. 触发与生命周期

宿主新增 `SkillAuditLoop`（与 `StartScheduleLoop` 同寿命）：

| 触发 | 默认 | 说明 |
|---|---|---|
| 周期 | 每 7 天/机器人 | 到点且机器人在空闲（无在途回合）时执行；忙则顺延 |
| 新增技能数 | ≥ 8 个回顾技能 | 防止两次周期之间堆积过多 |
| 手动 | 「立即自检」 | UI/leader 可随时触发；同一机器人同时只跑一个 |
| 冷却 | 24 小时 | 手动触发也受冷却，避免反复调用模型 |

执行前置条件：机器人进程可启动、宿主有可用模型配置、本机器人技能数 ≥ 2。
不满足则记录「跳过原因」，不报错。

## 6. 自检流程

```text
宿主 SkillAuditLoop
  ├─ 1. 盘点（纯确定性）
  │     ├─ 扫描技能目录 + 边车 + 内容指纹
  │     ├─ 分类 origin（retrospect / role / user / unknown）
  │     └─ 记录使用情况（usageCount/lastUsedAt）
  ├─ 2. 候选（纯确定性）
  │     ├─ 完全相同：正文化指纹相同
  │     ├─ 近重复：名称/描述/正文 shingle Jaccard ≥ 0.80
  │     ├─ 同主题碎片：相同标签/领域词 + 共享步骤 ≥ 0.5
  │     └─ 过期：usageCount=0 且 lastUsedAt/创建时间 ≥ 180 天；
  │              或引用的路径/命令已不存在（可选检查）
  ├─ 3. 判定（一次模型调用，维护会话）
  │     ├─ 输入：候选技能的名字/描述/正文（截断）+ 使用数据 + 规则
  │     └─ 输出 JSON actions（见 §7）
  ├─ 4. 校验（宿主，逐条）
  │     ├─ 目标必须 origin=retrospect、未 locked、hash 未变
  │     ├─ merge 结果必须包含所有源技能的独有段落（否则拒绝）
  │     ├─ 单次动作 ≤ 20、正文 ≤ 5000 字、id 合法且不撞用户技能
  │     └─ 不满足的动作丢弃并进报告
  ├─ 5. 执行（宿主，UI 线程 + 每机器人锁）
  │     ├─ merge：写新技能 + 源技能 archive
  │     ├─ archive/delete：移到 .archive，30 天后可 purge
  │     └─ 每步写审计日志与报告
  └─ 6. 上报：界面卡片/toast；不写会话消息
```

模型调用的输入不发送全部技能正文：只发候选（默认 ≤ 10 个技能、每个正文 ≤ 1500 字），
避免一次自检把上下文撑爆。

## 7. 合并与删除规则

### 7.1 可自动合并

- 候选 ≥ 2，且**同主题**（标题/描述/标签/正文步骤有实质重合）；
- 全部 `origin=retrospect`、未 locked、内容指纹未变；
- 合并结果：
  - 保留一个稳定 id（优先使用最早/使用次数最多的）；
  - 正文必须覆盖各源的独有步骤（宿主校验：每源至少有一个关键段落出现在合并结果里，
    否则拒绝并只报告）；
  - 新技能边车记录 `mergedFrom: [ids]`，`usageCount` 取各源最大值；
- 源技能全部 archive，报告里给出「合并到哪个 id、归档了哪些」。

当前实现顺序：完全相同的直接去重归档；近重复（Jaccard ≥0.80）先做保守合并
（保留者吸收源独有步骤、源归档），再用当前供应商模型润色合并后的正文。

### 7.1.1 合并润色（已实现）

- 只在 `Polish=true` 且有可用 OpenAI 兼容供应商时执行；没有供应商、配置为 replay、
  正文超过 24 KiB、超时或网络失败时，直接保留确定性合并原文。
- 模型只拿到「保留者正文 + 被合并技能正文 + 确定性合并结果」，只允许调整标题、
  段落顺序与过渡语；frontmatter 由宿主保留。
- 输出必须通过宿主校验：原合并结果里的每条步骤行（数字/短横线/星号开头）必须
  逐字仍在输出里，且长度不能明显缩短；任何一条不满足就整次润色作废。
- 润色失败不阻止合并：保留者写入确定性合并原文，报告的动作原因记录失败原因；
  成功时动作标记 `polished=true`，界面显示「已润色」。

### 7.2 可自动归档/删除

| 情况 | 动作 |
|---|---|
| 完全相同（指纹一致） | 保留最早/使用最多的一个，其余 archive |
| 被新技能完全覆盖（模型判定 superseded） | 旧技能 archive |
| 过期（180 天未使用且回顾生成） | archive |
| 内容损坏/缺 SKILL.md/正文为空 | 报告；不自动删（可能是用户手工整理中） |
| 用户手写/角色/导入/来源不明 | 只报告，不动 |
| 用户编辑过（指纹变化）或 `locked=true` | 只报告，不动 |

物理删除只发生在：归档已超过保留期，或用户显式点「彻底删除」。
「删除」按钮在 UI 上对用户技能不出现。

## 8. 安全与失败

1. **最小破坏权**：只有宿主能执行文件操作；agent 侧没有 `skill.delete` 工具。
2. **白名单对象**：origin/ hash/ locked 三重校验，任一不满足即跳过。
3. **并发**：每机器人一把文件锁；自检期间不与其他技能写入并发；
   与用户「新建技能」冲突时以后到者失败并报告。
4. **模型失败不改变任何文件**：解析失败、超时、输出截断 → 保留现状，报告原因。
5. **失败可回滚**：merge 写新文件前先写临时文件；archive 是移动不是覆盖；
   报告中记录每一步，可人工按报告恢复。
6. **审计**：所有动作写 JSONL，包含动作前后 id、原因、模型输出摘要，不含密钥。

## 9. 界面（已实现）

- 设置页「技能自检」：开关、周期（小时，默认 168）、「只报告」、「合并后润色」开关、
  「立即自检」、上次结果；
  保存后宿主按新配置重启扫描循环，不必重启应用。
- 能力抽屉技能列表：显示来源标记（回顾/角色/用户/导入）、使用次数与版本（明细）；有来源边车的技能可一键
  `locked`，锁定后自检只报告、不再自动合并/归档。
- 自检对话框（能力抽屉标题的盾牌图标）：最近一次报告、发现、本次处理、跳过原因，
  以及「归档区」；归档可恢复，彻底删除采用两段式确认。
- 所有自动动作默认**不弹确认**（都是可恢复的归档）；物理删除必须确认。

## 10. 实施拆分

1. **边车与来源**：`ada_chat` 技能写路径统一写 `.ada-skill.json`；
   回顾/角色模板/skill-helper 三处写 `origin`；skill_show 上报 `touch`。
2. **宿主 skill 服务扩展**：`skill.list/read/meta/touch/archive/restore/purge/writeMerged`。
3. **SkillAuditLoop**：盘点 + 候选 + 冷却 + 空闲检查，先只出报告（dry-run），
   用测试固定规则。
4. **维护会话与模型判定**：隐藏会话（`Maintenance` 标记，界面不列出），
   单次模型调用、JSON 计划解析与校验。
5. **执行器**：merge/archive/purge + 审计日志。
6. **界面**：设置页、技能页来源/使用/归档区、结果卡片。
7. **回归**：用户技能不被改、模型失败零改动、指纹变化跳过、归档可恢复。

## 11. 测试矩阵

| 用例 | 覆盖 |
|---|---|
| 完全相同技能 | 保留最早，另一个 archive |
| 近重复但内容不同 | 合并结果包含双方独有步骤；缺步骤则拒绝 |
| 用户技能同名/相似 | 不合并、不删除，只报告 |
| 用户编辑过（hash 变化） | 跳过自动动作 |
| 180 天未使用 | archive；保留期内可 restore |
| 模型输出非法/超时 | 零改动，报告原因 |
| 并发写技能 | 锁冲突时报告，不产生半成品 |
| 手动触发 + 冷却 | 冷却内不重复调用模型 |
| 归档超期 purge | 只删归档区，不碰现役技能 |

## 12. 边界与非目标

- 不在本轮做「跨机器人共享技能」的合并；编排共享技能只报告，不自动改。
- 不做向量数据库/语义索引；近重复用可解释的 shingle/Jaccard 规则，
  语义判断交给一次模型调用。
- 不自动改写角色模板技能，也不把回顾技能提升为角色模板。
- 不把自检结果写进模型会话；下一轮是否读到技能，仍由技能索引/`skill_show` 决定。
- 首次上线前已有的回顾技能没有边车：一律按 `unknown`，只报告不自动处理；
  可从这一版起给新生成的技能补来源。

## 13. 已实现范围（第一刀）

| 能力 | 状态 | 位置 |
|---|---|---|
| 技能来源边车 `.ada-skill.json`（origin/createdAt/contentHash/locked/mergedFrom） | ✅ | `internal/app/skill_meta.go` |
| 回顾写入标记 `origin=retrospect` | ✅ | `internal/bot/skill_host.go` |
| 角色模板安装标记 `origin=role`；用户新建 `origin=user` | ✅ | `internal/app/role_templates.go`、`skill_create.go` |
| 确定性盘点：完全相同 / 近重复（3-rune shingle Jaccard）/ 过期 / 用户改过 | ✅ | `internal/app/skill_audit.go` |
| dry-run 报告 `<home>/data/skill-audit.json` + `.jsonl` | ✅ | 同上 |
| 宿主常驻循环（默认 7 天；`ADA_SKILL_AUDIT=off` 关闭） | ✅ | `App.StartSkillAuditLoop`、`cmd/ada_chat/main.go` |
| 用户改过/锁定/非回顾来源 → 只报告，`Auto=false` | ✅ | `skillAuditEligible` |
| 技能清单不暴露边车文件（`skill_show` 拒绝隐藏文件） | ✅ | `ada_go/plugins/tool/skill-helper/plugin.ts` |
| 使用记录 `skill.touch`（`skill_show` 成功后回填 usageCount/lastUsedAt） | ✅ | `internal/bot/skill_host.go`、`skill-helper` |
| 确定性执行器：完全相同保留一个、其余归档 | ✅ | `skill_audit.go` `applySkillAuditActions` |
| 过期归档、`.archive` 恢复、30 天保留期清理 | ✅ | `archiveSkill`、`RestoreSkillArchive`、`purgeSkillArchives` |
| 近重复保守合并：保留者吸收源独有步骤，源归档，`mergedFrom` 记录 | ✅ | `mergeSkillInto` |
| 合并后模型润色：当前供应商 `/chat/completions`，步骤行逐字校验，失败保留原文 | ✅ | `internal/app/skill_polish.go`、`mergeSkillInto` |
| 设置页：开关/周期/只报告/立即自检/上次结果；保存后重启扫描循环 | ✅ | `internal/ui/settings_pane.go`、`skill_audit.go` `ReloadSkillAuditLoop` |
| 能力抽屉：来源/使用次数/`locked` 开关（只对带边车的技能）、版本与正文明细 | ✅ | `internal/ui/caps.go`、`App.SetSkillLocked`、`App.SkillDetail` |
| 自检对话框：发现/动作/跳过原因/归档区；恢复与两段式彻底删除 | ✅ | `internal/ui/skill_audit_dialog.go` |
| 「立即自检」只盘点当前机器人，不误动别的机器人 | ✅ | `App.RunSkillAuditForBot` |
| 模型润色合并结果 | ✅ | `skill_polish.go`、`mergeSkillInto` |

配置：`ADA_SKILL_AUDIT=off`、`ADA_SKILL_AUDIT_INTERVAL`（默认 `168h`）、
`ADA_SKILL_AUDIT_STALE`（默认 `4320h`）、`ADA_SKILL_AUDIT_APPLY=off`（只写报告）、
`ADA_SKILL_AUDIT_RETENTION`（归档保留期，默认 `720h`）、`ADA_SKILL_AUDIT_POLISH=off`
（关闭合并润色）。设置页的开关/周期/只报告/润色
在没有对应环境变量时生效；显式环境变量始终优先。

测试：`app.TestCreateSkillWritesOriginMeta`、`TestSkillAuditExactDuplicate`、
`TestSkillAuditNearDuplicate`、`TestSkillAuditStale`、`TestRunSkillAuditWritesReport`、
`TestSkillAuditAppliesExactDuplicate`、`TestSkillAuditAppliesStaleAndPurge`、
`TestSkillAuditProtectedNotApplied`、`TestSkillAuditMergesNearDuplicate`、
`TestSkillAuditConfigFromPrefs`、`TestSkillAuditArchivesListsAndDeletes`、
`TestSkillInfoCarriesMeta`、`TestSetSkillLocked`、`TestRunSkillAuditForBotOnlyTouchesOne`；
`TestMergeSkillPolishesKeptBody`、`TestMergeSkillPolishFailureFallsBack`、
`TestMergeSkillPolishDisabled`、`TestSkillPolisherUsesActiveProvider`、
`TestCleanPolishedBodyRejectsLossyOutput`；
`ui.TestSettingsSkillAudit*`、`TestCapsSkillShowsOriginUsageAndLock`、
`TestSkillAuditDialog*`；
`bridge.TestSkillHelper*`（元数据不泄漏）。
