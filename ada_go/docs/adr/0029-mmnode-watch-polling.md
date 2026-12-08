# ADR 0029:`mmnode --watch` 的变更检测方式(轮询 mtime,不引入 fsnotify)

- 状态:**已接受**(2026-12-09 落地;实施记录见 §7)
- 日期:2026-12-09
- 复议日期:2027-03-31
- 相关:AGENTS §5.6(禁止 sleep 轮询)、§12、[mmnode 设计](../../../ada_jsrt/docs/mmnode-design.md) §9「仍待定」第 5 条

## 1. 背景

mmnode 的 P2 还剩 `--watch`(设计 CLI 草案:`--watch 文件变化重跑`)。它需要一个**变更检测**:
监听脚本依赖图的源码文件,变了就重跑。这个「怎么检测」是唯一没定的点,因为另外两种做法都撞红线:

| 做法 | 问题 |
|---|---|
| mtime 轮询(定时器 + 比较修改时间) | 字面上属于 AGENTS §5.6「禁止 sleep 轮询」 |
| 原生 watcher(inotify / ReadDirectoryChangesW / kqueue) | 要走 `golang.org/x/sys` 的 `unix`/`windows` 三套平台代码,并把这些包从 indirect 提成 direct 依赖(§12 第 5 条) |
| 引入 `fsnotify` | 新第三方依赖,同样需要 ADR;而且它内部就是上面那三套平台代码 |

`--watch` 只是**本地开发体验**项:它不参与运行时安全、不改变产物、不影响交付物;
而「检测不到」的后果是「得手动重跑一次」,不是数据损坏。

## 2. 决策

**用轮询,但明确它不是 sleep 循环**:

1. 检测由 `time.Ticker` 驱动(不是 `for { sleep; check }`):间隔默认 200 ms,可用
   `--watch-interval` 覆盖(下限 50 ms,上限 5 s,越界按 EINVAL 拒绝);
2. 只在 `--watch` 打开时才创建 ticker;其余调用路径一行都不碰时间;
3. 比较的是**依赖图文件的 (路径, size, mtime)** 三元组快照:不做内容哈希(大仓库里哈希比
   watcher 本身更贵),也不监听目录(新增文件要靠下次重跑时重新解析依赖图);
4. 变更后**整进程重跑**(设计已定的粒度:取消即损坏,重建 Runtime 会串状态);
5. 退出语义:`Ctrl-C`/`SIGTERM` 走 ctx 取消,不打印「重跑」;一次重跑失败(编译错误)也继续等
   下一次变更,不退出 —— 开发者的典型诉求是「改到能编译为止」。

**为什么这条不算违反 §5.6**:该条禁止的是「用 sleep 等待某个状态」(测试里的轮询、忙等),
而这里等待的对象是**文件系统的外部事件**,在没有事件源(不引依赖)的前提下,定时采样是唯一实现。
ADR 记录这个取舍 + 复议日期,满足 §12「例外必须有 ADR」;将来若要引 `fsnotify`,直接替换
`WaitForSourceChange` 的实现,契约(「等到一次变更或 ctx 结束」)不变。

## 3. 替代方案

| 方案 | 否决理由 |
|---|---|
| A. `fsnotify` | 新依赖;跨平台行为差异(编辑器「先删后建」rename、UNC/网络盘)仍要自己兜;收益只是省掉 200 ms 的采样间隔 |
| B. 直接写三套平台 watcher(通过 `x/sys`) | 约 300 行平台代码 + 三个平台的测试矩阵;`x/sys` 从 indirect 变 direct 仍需 ADR;收益与 A 相同 |
| C. 不做 `--watch` | 开发体验缺一块,且设计 §6 的 P2 明确列了它;本条 ADR 之后成本只有 ~100 行,没有理由不做 |
| D. 只监听入口文件 | 多文件脚本改依赖文件不重跑 —— 最需要重跑的场景恰好被漏掉 |

## 4. 影响面

- `ada_jsrt/mmnode`:新增 `Options.Watch`/`WatchInterval` 与 `WaitForSourceChange(ctx, root, files, interval)`
  的导出(`mmnode.WatchFiles`?),约 100 行 + 单测(用 20 ms 间隔驱动,时间相关用例只断言「等到了变更」);
- `cmd/mmnode`:prelude 增加 `--watch` / `--watch-interval`,`cmdRun` 外层循环;
- 文档:设计 §4.3/§10 的 `--watch` 从 ⬜ 变 ✅,§9 待定项关闭;
- 无依赖变化、无协议变化、无产物体积变化。

## 5. 回滚方式

- 删除 `--watch` 分支与 `WaitForSourceChange`;`mmnode run` 回到「跑一次退出」。无数据迁移。

## 6. 复议条件

- 采样间隔成为实际痛点(例如 monorepo 里 200 ms 仍嫌慢、或 CPU 占用可观测);
- `ada_chat` 的进程管理器也需要「监视脚本变更」时 —— 那时把检测实现抽成共享函数,
  再评估是否引入 `fsnotify` 统一两处。

## 7. 实施记录(2026-12-09)

| 项 | 实际 |
|---|---|
| 采样 | `mmnode.WaitForSourceChange(ctx, opts, rels, interval)`:`time.Ticker` + (路径, size, mtime) 快照;间隔被收进 [50ms, 5s],默认 200ms |
| 重跑 | `mmnode.WatchRun(ctx, opts)`:每轮 `Run` 之后等一次变更再跑;`Options.OnRerun` 给 CLI 打印「文件变化,重跑」 |
| 监听清单 | 上一轮产物的**用户源码**文件(`__mmnode_globals.ts`/`__mmnode_entry.ts` 这类生成文件不盯);首轮就编译失败时只盯入口文件(沿用上一次清单的规则见代码注释) |
| 失败不退出 | 编译/运行失败之后继续等下一次变更(ADR §2 第 5 条) |
| 退出 | ctx 取消(Ctrl-C/SIGTERM)时 `WatchRun` 返回 ctx 错误,CLI 按 130/143 退出;不打印「重跑」 |
| CLI | `--watch` / `--watch-interval`(prelude 级 flag,`run` 生效;`serve` 不继承) |
| 测试 | `TestWaitForSourceChangeDetectsEdit` / `TestWaitForSourceChangeExitsOnCancel` / `TestWatchRunRerunsOnChange`(真改文件 → 真重跑,50ms 间隔) |

**已知边界**(与 ADR §2.3 一致):只盯「上一轮产物里的文件」——新增一个被 import 的文件时,
要先改一次入口(或任一被监听文件)才会被发现;目录本身不做监听。