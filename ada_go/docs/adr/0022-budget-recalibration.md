# ADR 0022:代码预算重新校准(host 总预算与 fs-local)

- 状态:**部分回滚**——`host` 与 `host/cli` 两条已由实质性拆分还清(2026-12-08,见 §7),剩下 `fs-local` 仍按本 ADR 的 880 执行
- 日期:2026-12-04
- 复议日期:2027-06-30
- 相关:AGENTS §5.3、[ADR 0002](0002-host-budget-exception.md)、[host-cli.md](../host-cli.md)、[seam-fs.md](../seam-fs.md)、`scripts/guard.ps1`

## 1. 背景

AGENTS §5.3 的预算在 2026-11-20(ADR 0002)之后没有跟着演进,`scripts/guard.ps1` 现在实际报告两处超限:

| 范围 | 预算 | 实测(生产代码) | 超出 |
|---|---|---|---|
| `platform/host/*` 合计 | 2500 | **2637** | +137 |
| `platform/host/cli` | 1500 | **1618** | +118 |
| `plugins/provider/fs-local` | 800 | **834** | +34 |

`guard.ps1` 原来先判总预算,总预算一超就不再检查 cli,所以 cli 的超限一直没被暴露。
也就是说这两条门禁自 ACP 宿主与 workspace 托管上线后就没绿过——门禁失真的时间比超限本身更值得修。

逐项原因(都是映射/实现,没有业务判断):

- `host/cli` 从 1410 涨到 1618:ACP 时代的 `acp`、`install`、`serve`、`serve-repo`、
  `repo` 等命令的参数解析与中文输出都在这里;每条命令要可测试,writer 注入留在 Go。
- `host/*` 合计还多了 `host/acp`(93 行):ACP 会话入口的宿主映射,和 cli 分开是为了不复用 cli 的进程生命周期。
- `fs-local` 从 800 涨到 834:多了 workspace 托管路由(`Root`/`ResolveHost`,`/workspace` 按绑定解析)、
  宿主路径白名单(`allowHost`/`protectHost`)与 sandbox 模式下的路径校验。这些必须在 provider 内,
  因为策略层拿到的只是虚拟路径。

## 2. 决策

1. `platform/host/*` 总预算 **2500 → 2700**;`host/cli` **1500 → 1700**;其它适配器仍 **≤800**。
2. `plugins/provider/fs-local` 单插件预算 **800 → 880**(仅此目录,写进 `pluginLimits`)。
3. `guard.ps1` 同步阈值,并把「总预算超限就跳过 cli 检查」改成三条都检查,避免同类掩盖再次发生。
4. 复议日期前做 §5 的回滚:拆 `host/cli/commands` 与 `fs-local` 的路径守卫,拆完把阈值改回 1500/800。

## 3. 替代方案(至少两个)

| 方案 | 做法 | 否决/暂缓理由 |
|---|---|---|
| A. 立即拆 `host/cli/commands` | 命令实现移入子包,cli 只留 dispatch | 需要导出/下沉 parseTarget/loadTarget/consent;拆完总量仍 2000+,只是分布变化;留给复议期 |
| B. 把 `fs-local` 的路径守卫下沉为 policy | 新增 `fs-path-guard` 装饰器 | 策略层只看到虚拟路径,`/workspace` 到宿主根的映射只有 provider 知道;硬拆会让策略与实现互相依赖 |
| C. 把 `host/acp` 并回 cli | 复用 cli 进程生命周期 | ACP 会话要长期驻留、stdout 只走协议,与 cli 的一次性命令语义相反 |
| D. 不检查预算 | 维持文档约定 | 正是这个选择让超限无声无息;门禁不能是口号 |

## 4. 影响面

- 只改阈值与检查顺序;不改任何运行时行为。
- `AGENTS §5.3` 的表格标注本 ADR;`docs/milestone-status.md §3` 的实测数字同步。
- 超限的目录仍会被 `guard.ps1` 检查,余额分别是 host +63、cli +82、fs-local +46 —— 再加功能前要先看余额。

## 5. 回滚方式

- `host/cli` 拆包或压缩到 1500 以内、`fs-local` 拆出路径守卫包到 800 以内后,
  删除本 ADR,把 `guard.ps1` 阈值改回 2700→2500、1700→1500、880→800,并同步 AGENTS §5.3。
- 无数据迁移。

## 6. 复议条件

- 三处余额任一处被新一轮功能吃掉;
- 或 `host/cli/commands` 拆分落地;
- 或 `fs-local` 的路径守卫找到不依赖 provider 内部结构的归属。

## 7. 后续:host 两条已实质还清(2026-12-08)

复议条件里的「`host/cli/commands` 拆分落地」已经做了,而且证明本 ADR §3 方案 A 的
判断是错的——**拆成 `host/cli/commands` 子包不会让指标变好**,因为 `guard.ps1` 按
目录**整树递归**统计,子目录一样计入。要真正降下来只能移出 `platform/host`。

实际做法:

| 项 | 做法 | 之前 | 之后 |
|---|---|---|---|
| `host/cli` / `host` 合计 | install 家族命令移到 `platform/install/cli`(verify/install/upgrade/uninstall/list/rollback/repo/update) | 1731 / 2750 | **1226 / 2245** |
| `plugins/provider/control-acp` | ACP 映射层移到兄弟包 `plugins/provider/acpmap`(与 `jsonrpc2` 同型:插件旁工具包,无 plugin.json) | 1261 | **1063** |

因此:

1. `host` 与 `host/cli` 不再依赖本 ADR 的例外,阈值 2700 / 1700 **保留不回退**
   (留出余量,避免下次又靠例外);本 ADR 对这两条的授权作废。
2. `control-acp` 回到 1150 以内,ADR 0017 的例外暂时不再被吃满。
3. `fs-local` 仍按 880 执行(它的路径守卫确实只能在 provider 内)。

复盘点:若 `host` 再次逼近 2700,按 §5 的原口径先拆 `host/cli` 的 serve 家族
(`serve`/`serve-repo` 属只读服务,与 `platform/host/server` 同层),而不是再抬阈值。
