# 文档地图

全仓 200+ 篇 Markdown 按「权威程度」分四层。查现状先看上层，历史评审只作证据。

## 1. 权威现状（先看这里）

| 文档 | 内容 |
| --- | --- |
| [../README.md](../README.md) | 模块地图、架构与数据流、完成度、风险 |
| [../CHANGELOG.md](../CHANGELOG.md) | 每个版本的变更、根因与验证（最新状态以此为准） |
| [../ada_go/AGENTS.md](../ada_go/AGENTS.md) | ada_go 六条红线与工作手册，冲突时以它为准 |
| [../VERSIONING.md](../VERSIONING.md) | 版本规则 |

## 2. 模块文档（契约与设计）

- `ada_go/docs/`：插件内核、seam 契约、工具说明与 ADR（`adr/` 33 篇，决策记录不删）。
  入口：[plugin-kernel-design.md](../ada_go/docs/plugin-kernel-design.md)、
  [seam-api.md](../ada_go/docs/seam-api.md)、
  [milestone-status.md](../ada_go/docs/milestone-status.md)（验收矩阵，状态以 CHANGELOG 为准）。
- `ada_chat/docs/`：桌面宿主功能说明（团队、消息总线、单服务、宠物等）。
- `ada_mobile/`：[README](../ada_mobile/README.md) 为现状，
  [feature-research.md](../ada_mobile/docs/feature-research.md) 为需求基线，
  最新评审 [ui-review-2026-12-24.md](../ada_mobile/docs/ui-review-2026-12-24.md)。
- `ada_jsrt/docs/`：mmnode 与 Node 运行时设计；`ada_t/docs/`：TSX 与插件。
- 本目录现行文档：[ui-onevra](ui-onevra/README.md)（桌面外观基线）、
  [ui-settings-window.md](ui-settings-window.md)、[ui-skins.md](ui-skins.md)、
  [token-weather.md](token-weather.md)。

## 3. 技能与插件自带文档

各插件 `skills/*/SKILL.md`、角色模板、插件 README 是运行时数据，不是项目文档，
随插件一起维护，不在此索引。

## 4. 历史归档（只作证据，不代表现状）

`archive/` 与 `ada_mobile/docs/archive/` 收被后续评审/改造取代的报告：
2026-12-16 UI 全面评估与实施记录、12-19/12-22 桌面评审、12-23 移动端评审。
结论可能已过期，引用时注明日期；新评审落地后旧评审移入归档并更新链接，
不直接删除（CHANGELOG 与整改证据仍引用它们）。
