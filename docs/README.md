# 文档地图

全仓 Markdown 按「权威程度」分三层。查现状先看上层。

## 1. 权威现状（先看这里）

| 文档 | 内容 |
| --- | --- |
| [../README.md](../README.md) | 模块地图、架构与数据流、完成度、风险 |
| [feature-inventory.md](feature-inventory.md) | 功能清单：109 项功能按状态盘点（可用/部分/未完成/已放弃）与证据位置 |
| [../CHANGELOG.md](../CHANGELOG.md) | 每个版本的变更、根因与验证（最新状态以此为准） |
| [../ada_go/AGENTS.md](../ada_go/AGENTS.md) | ada_go 六条红线与工作手册，冲突时以它为准 |
| [../VERSIONING.md](../VERSIONING.md) | 版本规则 |

## 2. 模块文档（契约与设计）

- `ada_go/docs/`：插件内核、seam 契约、工具说明与 ADR（`adr/` 33 篇，决策记录不删）。
  入口：[plugin-kernel-design.md](../ada_go/docs/plugin-kernel-design.md)（设计 rationale）、
  [seam-api.md](../ada_go/docs/seam-api.md)、[kernel-contract.md](../ada_go/docs/kernel-contract.md)（冻结面）。
  状态单一出处：功能状态看 feature-inventory，变更看 CHANGELOG，其余文档不复述状态。
- `ada_chat/docs/`：桌面宿主功能说明（[机器人编排](../ada_chat/docs/orchestration.md)、消息总线、统一记忆、宠物等）。
- `ada_mobile/`：[README](../ada_mobile/README.md) 为现状与当前边界（含真机待验清单）；
  需求调研与 UI 评审已删除，历史靠 git。
- `ada_jsrt/docs/`：mmnode 与 Node 运行时设计；`ada_tsx/docs/`：前端插件真 TSX 运行时；`ada_t/README.md`：包层与主题令牌（旧渲染层批4 已删）。
- 本目录现行文档：[ui-onevra](ui-onevra/README.md)（桌面外观基线）、
  [ui-settings-window.md](ui-settings-window.md)、[ui-skins.md](ui-skins.md)、

## 3. 技能与插件自带文档

各插件 `skills/*/SKILL.md`、角色模板、插件 README 是运行时数据，不是项目文档，
随插件一起维护，不在此索引。

## 过期文档规则

过期评审/调研/已实现优化稿直接删除，历史靠 git 追溯，不设归档目录；删除时同步清理
README 与本文档地图中的链接/引用（CHANGELOG 为变更记录，历史条目保留原文）。
ADR 与契约文档保留；设计稿只保留 rationale 与未决项，已实现细节以代码/契约/功能清单为准。

## 零引用公开词表登记（保留，非死代码）

以下导出常量当前仓内零引用，但属公开契约/诊断词表，删除会破坏外部消费者
与错误码/退出码语义，保留并在此登记；下次冗余清理不要再报：

- `ada_go/plugins/seam/fs.CodeProbe`（EPROBE 诊断码）
- `ada_go/plugins/seam/llm.BlockToolResult`（消息块种类词表）
- `ada_jsrt/compile.KindInternal`（模块种类词表）
- `ada_jsrt/mmnode.ExitTerminated`（SIGTERM 退出码 143）
