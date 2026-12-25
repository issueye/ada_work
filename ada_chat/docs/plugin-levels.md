# 插件等级模型

插件从哪一层目录来，决定它能不能覆盖另一份同 id 插件、以及它的启停
由哪一层说了算。五级（低到高）：

| 级 | 目录 | 来源 | agent 侧等级词 |
|---|---|---|---|
| 系统内置 | 随程序发布 / preset 指定 | 程序自带 | `builtin` |
| 全局 | `<配置目录>/.ada/plugins`（与全局技能同根） | 用户自建，所有机器人共享 | `global` |
| 编排共享 | leader 家目录 `orchestration/plugins`（`SharePlugins` 开时注入） | 用户自建，名单共享 | `shared` |
| 项目 | `<工作区>/.ada/plugins`，跟随仓库 | 可能来自他人 | `workspace` |
| 机器人 | 家目录 `plugins/` | 用户自建，只给这个机器人 | `private` |

## 注入格式

supervisor 把四层外部目录按等级序注入 `ADA_RPC_PLUGIN_DIRS`，每项
`等级=路径`，以 `os.PathListSeparator` 分隔。等级词是机制层的中性词
（`ada_go/platform/plugin` 的 `Scope`），业务划分只在 ada_chat 侧。

**不兼容旧格式**：无等级前缀的纯路径列表直接报错，不猜默认等级——
等级决定信任，猜错等于替注入方做信任决定。`ADA_BOT_RUNTIME_ARGS`
接外部 agent 时注意：外部 agent 若读这个变量，拿到的是带等级前缀的
路径，按纯路径解析会找不到目录；这是内部契约，不保证外部兼容。

## 同 id 冲突：先比信任，再比优先级

- **内置永不被覆盖**：任何外部同 id 都被拒。
- **低信任不能影子高信任**：项目层只能新增插件，不能覆盖全局 /
  编排 / 机器人 / 内置的同 id；反之高信任层覆盖项目层同 id。
  理由：项目目录跟着仓库走，克隆一个仓库不该能悄悄换掉用户自己
  装的插件。
- **同信任层内按优先级**：机器人 > 编排共享 > 全局；同等级同 id
  先到者胜，不静默换掉已装载的那份。

优先级表里项目排在编排/全局之前只表达「新增插件就近」，不构成
覆盖权：项目 vs 编排、项目 vs 全局都是高信任层胜。机器人 vs 项目
两条规则一致（机器人既更高信任又更高优先级）。

所有冲突显式报告，不静默吞：agent 进程把每条冲突写 stderr（保留
谁、丢弃谁、为什么），并保留冲突清单供查询
（`platform/host/cli.LastPluginConflicts`）；每份装载成功的清单登记
来源等级（`platform/plugin.SourceScope`，旁表登记，不写进清单
本身），供界面展示与冲突追溯。坏清单目录整目录跳过并报告原因，
不拖垮进程。

## 启停三态

启停意图分两层：

- **全局层默认**：`Prefs.DisabledPlugins`（插件列表页维护）。桌面
  插件只看这一层。
- **机器人层覆盖**：`Bot.PluginOverrides`（pluginId → 开/关，
  缺席 = 跟随全局），随 state.json 持久化、随 `.adabot` 包导出
  导入。读写 API 在 `internal/app/plugin_toggle.go`
  （`BotPluginOverride` / `SetBotPluginOverride` /
  `EffectivePluginEnabled` / `EffectiveDisabledPluginIDs`）。

机器人进程的有效停用集 =（全局停用 − 机器人显式开）∪ 机器人
显式关，supervisor 注入 `ADA_RPC_DISABLE_PLUGINS`，只对新起的
进程生效。**固定停用**（env 预存、数据一致性硬约束）与有效集取
并集，机器人显式开覆盖不了它。

注意：停用一个当前进程没有装载的插件 id，agent 侧会报错拒绝
启动（既有口径，全局层与机器人层一致）。

## 后续（未做）

- 界面等级列与冲突展示（B3）：数据已备好（来源等级旁表 + 冲突
  清单），界面只做呈现与三态开关。
- per-bot plugin config 覆盖：本批只做启停覆盖，配置覆盖留后续。
