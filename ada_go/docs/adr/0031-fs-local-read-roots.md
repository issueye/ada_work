# ADR 0031:fs-local 预算 880 → 950(只读绝对路径白名单)

- 状态:已接受(2026-12-09)
- 复议日期:2027-06-30
- 相关:AGENTS §5.3、[ADR 0022](0022-budget-recalibration.md)、[ADR 0030](0030-mygo-upgrade-tray.md)

## 1. 背景

技能现在有四个作用域:**global**(全局)、**bot**(这个机器人私有)、
**workspace**(这个工作区)、**plugin**(插件自带)。

前三者的目录由宿主按绝对路径注入(例如 `<配置目录>/skills`、
`<工作区>/.ada/bot-skills`、`<工作区>/skills`),插件技能则在各插件包的
`skills/` 下。这些目录**大多不在** `ada:fs` 的虚拟根(`/workspace`、`/tmp`、
`/host`)内,而 `fs-local` 原先只认虚拟根,于是「读一个绝对路径的技能文件」
根本表达不了。

需求方明确要求:**只考虑绝对路径**,并提供 global/bot/workspace/plugin 四个作用域。

## 2. 决策

给 `fs-local` 增加一份**只读**白名单 `ReadRoots`:

- 只在 `OpRead` / `OpList` 时生效;
- 命中白名单的绝对路径直接解析(仍走 `secureTarget` 的符号链接与越界检查);
- 写与编辑**不经过**这条路径,继续走虚拟根 + 沙箱策略。

因代码预算(§5.3)从 880 提高到 **950**。

## 3. 为什么不去挤代码

已尝试压缩到 893 行(仍超 13 行):合并 `isVirtualRooted`、精简注释。
继续压只剩两种办法——删掉虚拟根判别,或把 `normalizeRoots` 塞进调用点。
前者在 POSIX 上会让 `/workspace/x` 被当成宿主绝对路径(两者都以 `/` 开头),
是错误的放行;后者把「去重 + 转绝对」的责任摊进解析函数,更难读。
**为预算而牺牲正确性或可读性不划算**,所以走 ADR。

## 4. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| **A. 只读白名单(本决策)** | `ReadRoots` + 只读门禁 | 采用 |
| **B. 让宿主读好正文传进来,插件完全不碰 fs** | 已用于 skill-helper 的技能正文 | 已采用(**技能正文**走这条);但技能里的**附带文件**(`references/`、`scripts/`)仍要按需读,不能全量预读塞进上下文,所以仍需要一条只读通道 |
| **C. 用 `/host/<绝对路径>` 前缀** | 复用已有 host 挂载 | `/host` 由权限档位控制(完全权限才开),而读技能不该要求完全权限;放开它等于顺带放开读任意文件 |
| **D. 把技能目录都放进工作区** | 三个作用域都落在 `<ws>/` 下 | 与需求冲突:global 就不再是全局的 |

注意 B 与 A 是**并用**关系:清单类信息(名称/描述/正文/附带文件列表)由宿主读好
传进去,减少跨层调用;只有当模型要按需读某个附带文件时,才走 `ada:fs` 的只读白名单。

## 5. 影响面

- `plugins/provider/fs-local`:`Options.ReadRoots`、`resolveReadRoot`、`normalizeRoots`;
  `readRoots` 是 `fs-local` 的配置项,由宿主适配器注入。
- `platform/host/cli`:`applySkillScopes` 把三个作用域目录 + 各插件的 `skills/`
  一起写进 `readRoots`。
- 安全边界:白名单只放开读与列目录,写/编辑仍由沙箱策略与虚拟根约束。
  这一点由 `plugins/provider/fs-local/read_roots_test.go` 与
  `platform/securitytest` 的既有拒绝矩阵共同守护。
- 预算:`plugins/provider/fs-local` 880 → 950。

## 6. 回滚方式

删除 `Options.ReadRoots` 与 `resolveReadRoot`、去掉 `readRoots` 配置项,
技能只剩宿主预读的那部分能力(附带文件按需读失效)。

## 7. 复议条件

1. `fs` 增加「按作用域命名的挂载点」(如 `/skills/global/...`),届时无需绝对路径
   白名单,本 ADR 可撤销;
2. 出现要求「允许写这些目录」的需求——那不该复用这份白名单,应另立策略。
