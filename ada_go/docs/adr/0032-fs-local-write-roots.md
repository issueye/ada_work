# ADR 0032:fs-local 可写绝对路径白名单(WriteRoots)+ 预算 950 → 1000

- 状态:已接受(2026-12-10)
- 复议日期:2027-06-30
- 相关:AGENTS §5.3、[ADR 0031](0031-fs-local-read-roots.md)（只读白名单）、[ADR 0022](0022-budget-recalibration.md)

## 1. 背景

技能这一层原先有两套路径表达:**读**用宿主绝对路径(靠 ADR 0031 的 `ReadRoots`),
**写**用 fs 的虚拟路径(`/workspace/skills`、`/workspace/.ada/bot-skills`),
由 `platform/host/cli` 用 `virtualRootPath` 算出虚拟形式交给 `skill-helper`。

需求方要求去掉这套虚拟环境:

1. 技能目录**全部收进 `.ada`**,并用四个占位符表达,宿主在装配期展开成绝对路径:

   | 占位符 | 默认目录 |
   |---|---|
   | `${GLOBAL_PATH}` | `<配置目录>/.ada/skills` |
   | `${WORKSPACE_PATH}` | `<工作区>/.ada/skills` |
   | `${BOT_PATH}` | `<工作区>/.ada/bot-skills/<机器人 id>` |
   | `${WORKSPACE_BOT_PATH}` | `<工作区>/.ada/bot-skills` |

2. **不再有虚拟环境**:凡写到清单或配置里的位置都是绝对路径,写入也不例外。

问题在于 `fs-local` 原本只允许在虚拟根(`/workspace`、`/tmp`、`/host`)内写。
一旦 `skill_scaffold` 的目标变成 `<工作区>/.ada/skills`,**新建技能就写不进去**。

ADR 0031 §7 当时就预判了这一步:「出现要求『允许写这些目录』的需求——那不该复用
那份只读白名单,应另立策略。」这份 ADR 就是那条另立的策略。

## 2. 决策

给 `fs-local` 增加一份**独立于只读白名单**的可写白名单 `WriteRoots`:

- 只在 `OpWrite` / `OpEdit` 时生效(读仍走 `ReadRoots`);
- 命中白名单的绝对路径直接解析,仍走 `secureTarget`(符号链接与越界检查);
- 根还不存在时(第一次建技能)按 `createDirs` 交给调用方创建,与只读白名单同一套判断;
- 白名单**只由宿主注入**:`platform/host/cli` 的 `applySkillScopes` 写入两处——
  `<工作区>/.ada/skills` 与 `<工作区>/.ada/bot-skills`,且后者只在它**确实落在本工作区内**时
  才给(任务副本把私有目录指向基准工作区时不给写入口)。

因代码预算从 950 提高到 **1000**。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| **A. 独立可写白名单(本决策)** | `WriteRoots` + 写/编辑门禁 | 采用:与 ADR 0031 对称,改动只落在 fs-local 与宿主注入点 |
| **B. 宿主代写** | `skill_scaffold` 不再用 `ada:fs`,改调宿主服务 | `ada_go` 侧目前只有 `ada:rpc` 的 `host fs.write`,而桌面宿主明确**没有声明** `fs.read`/`fs.write`(见 `ada_chat/README.md`);要做得先补一条新的桥接服务,链路更长、面更大 |
| **C. 复用 `/host/<绝对路径>`** | 用现有 host 挂载写 | `/host` 由权限档位控制,完全权限才打开;为了写技能目录而放开它,等于顺带允许写任意宿主文件 |
| **D. 只把读与展示改绝对,写仍走虚拟路径** | 保留 `virtualRootPath` | 直接违背需求「不再有虚拟环境」;而且同一处目录两种表达,迟早分叉 |

## 4. 影响面

- `plugins/provider/fs-local`:`Options.WriteRoots`、`resolveWriteRoot`、`writeRoots`、
  `Plugin()` 里 `cfg.Strings("writeRoots")`;预算 950 → 1000。
- `platform/host/cli`:`resolveSkillScopes` 的默认目录改到 `.ada`;
  新增 `expandSkillPlaceholders`(四个占位符 → 绝对路径)与 `withinPath`;
  `applySkillScopes` 注入绝对 `scaffold` / `scaffoldBotRoot` 与 `writeRoots`;
  `applyPluginSkills` 接收作用域,先展开占位符再交给 `Skill.ResolvePath`。
- `ada_plugin` / `platform/plugin`:新增四个占位符常量与 `SkillPathPlaceholders()`),
  技能路径校验接受它们,并拒绝拼错的占位符(报出未知的那个名字)。
- `skill-helper`:`scaffold` / `scaffoldBotRoot` 变成绝对路径,写入直接落绝对路径。
- 桌面宿主(`ada_chat`):`ADA_SKILL_GLOBAL` 与项目组技能落点改到 `.ada/skills`;
  旧位置 `<工作区>/skills` 仍作兼容装载。

安全边界:白名单只放行写与编辑,且只包含宿主自己算出来的两处技能目录;
工作区其它位置仍走 `/workspace` 的沙箱策略。由
`plugins/provider/fs-local/read_roots_test.go`(越界、白名单外、`..` 逃逸)
与 `platform/host/cli` 的作用域测试共同守护。

## 5. 回滚方式

删除 `Options.WriteRoots` 与 `resolveWriteRoot`,去掉 `writeRoots` 配置项,
`scaffold` 回到虚拟路径(`virtualRootPath`)。只读白名单与插件技能不受影响。

## 6. 复议条件

1. `fs` 增加「按作用域命名的挂载点」(如 `/skills/workspace/...`)并支持在其中写入,
   届时不需要任何绝对路径白名单;
2. 出现「别的插件也要写自己目录」的需求——**不该**扩大这份白名单,
   应当让那个插件把自己的目录声明到清单里,由宿主按同样方式注入;
3. `WriteRoots` 与 `ProtectHost` 的交互需要重新审视(目前写白名单命中即放行,
   不查 `ProtectHost`)。
