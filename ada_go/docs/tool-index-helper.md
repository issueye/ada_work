# index-helper：项目代码索引的模型入口（宿主 ada_index）

> 目录：`plugins/tool/index-helper`（TS 插件）+ `plugins/policy/fs-index-touch`
> （Go 装饰器）。索引**不在 agent 进程里**：ada_index 由桌面宿主持有（全局级
> 侧车），宿主按会话工作区注入索引 root；agent 侧只留工具转发与写后通知。
> 契约见 [seam-host.md](seam-host.md)（宿主反向方法与 `hostMethods` 授权）。

## 1. 为什么是宿主能力

索引要跨会话复用、增量更新、带模型（向量）状态，生命周期比单个 agent
进程长；每个机器人进程各建一份索引既重复烧 CPU/内存，又会出现多份
新鲜度不一致的副本。与 memory-helper 同理：**单写者与单一事实来源在
宿主，agent 侧只做客户端**。工具不传 root——检索范围由宿主按会话
解析，模型不能自己声明，插件也不能借参数扩大范围。

## 2. 工具

| 工具 | 参数 | 行为 |
|---|---|---|
| `search_code` | `query`、`limit?`（默认 10，上限 50）、`mode?` | 调宿主 `index.search`，命中逐条格式化为 `文件:行号[-endLine] 符号` + 缩进 snippet（截 400 字，细节用 `read_file` 按行号读） |

- `readOnly: true`；清单 `host: ["host"]`、`hostMethods: ["index.*"]`
  （方法级授权，见批 A1 机制与 catalog 门禁）。
- `mode` 是宿主定义的检索模式（如 hybrid/lexical/semantic），插件只
  透传、不枚举：宿主增减模式不需要改插件；省略时不传，用宿主默认。
- 结果 `details`（只给 UI）带 `{generation, coverage, pending, model,
  hits}` 原始值；`content` 只给模型命中与新鲜度尾行。

### 新鲜度尾行

全新鲜（覆盖满、无文件待更新）且模型 `ready` 时尾行省略，常态不添
噪音；任一项不达标就整行标注，让模型知道结果可能漏检/过期：

```text
（索引 generation 12，覆盖 87%，3 个文件待更新，模型 loading）
```

覆盖率接受 0–1 分数与 0–100 百分数两种口径；模型状态接受字符串、
布尔与 `{state/status/name}` 对象，拿不到按「未知」标注（未知不算
ready，尾行照常出现）。

## 3. 降级与回退

索引不可用时工具**明确失败**，不静默降级、不伪造结果：

- 无宿主连接（headless 直跑）、宿主无 `index` 扩展、索引未建或宿主
  报错、返回形状无效 → 工具返回 error：
  `代码索引不可用: <原因>。请回退 search_files 做字面搜索。`
- 字面精确匹配本来就该走 `search_files`（text-helper）：`search_code`
  找定义/相关实现/调用点，`search_files` 找确切字符串，两者不互替。
- 结果带新鲜度尾行（覆盖不满/待更新/模型未就绪）时结论可能漏检，
  关键判断用 `search_files` 复核。

## 4. 写后通知：fs-index-touch

`plugins/policy/fs-index-touch` 是 fs 装饰器（priority=50，紧贴
provider，其余 fs 策略都在 100 以上）：

- `Write`/`Edit` **成功后**同步调宿主 `index.touch {paths: [虚拟路径]}`，
  真实路径映射与 root 由宿主按会话解析；被 caps/sandbox/workspace-guard
  拒绝的写到不了内层，不会误报。
- 短超时（默认 200 ms，配置 `timeoutMs` 可调）：通知慢就放弃等轮询，
  不拖住写路径；touch 失败只记日志（同类只记第一次），**绝不拖垮
  写操作**——索引过期有轮询兜底，写失败却直接打断模型工作。
- 静默跳过（不记日志）：没有 host 服务、没有宿主连接、宿主不支持
  扩展调用、宿主已声明扩展清单但没有 `index`、调用没有会话身份。
  这些是「索引没启用」的常态，每次写都报错只会刷屏。
- **删除/改名靠 ada_index 轮询**：fs seam 没有删除操作，shell 里的
  `rm`/`mv` 也绕过本链；这两类变化由宿主索引的轮询发现，touch 只
  负责把 agent 自己的写/编辑即时送达。
- 为什么不扩 `fs-observe`：它的口径是「每次操作后广播 `fs/observe`
  事件（含失败与拒绝）」，事件是广播不是确定性通知（AGENTS 红线 3），
  且把索引通知塞进观察插件会让两个职责绑死启停。touch 是独立装饰器，
  与 observe 互不影响。

## 5. preset 登记

索引是宿主能力，登记方式与 memory-helper 一致：

| preset | index-helper | fs-index-touch | 说明 |
|---|---|---|---|
| 发布 `rpc-release`（package.ps1 `$rpcAllow`） | 启用 | 启用 | 有桌面宿主，成对启用 |
| 发布 `agent-release` / `workspace-release` | 不启用 | 不启用 | headless 无宿主索引，工具只会明确失败 |
| 开发 `examples/agent/agent.preset.json` | 启用（+ `seam-host`） | 启用 | 无宿主连接时 `search_code` 明确失败并提示回退，touch 静默跳过 |

对照 `fs-observe`：它在任何发布 preset 都不启用（只是 catalog 里的
可选观察插件，需要审计事件的部署自己打开）。`fs-index-touch` 不同——
不进生产 preset，索引就永远等不到写后通知，所以它随 rpc-release
默认启用；`host` 是可选依赖，单独启用它（没有 index-helper）也无害，
宿主无 index 扩展时静默跳过。

工具暴露：`search_code` 在暴露清单单一事实源 `scripts/tool-expose.json`
里（发布 preset 打包时读取、示例 preset 由 tool-expose-gen 生成；
非 rpc preset 里该名字被安静忽略，与 pty/computer 工具同理）；
只读探索子代理
（explore）的工具名单也包含 `search_code`。rpc 系统提示词有「代码
检索」一段说明与 search_files 的分工及回退。

## 6. 验证

- `platform/catalog`：清单/host/hostMethods 门禁覆盖新 TS 插件
  （声明必须覆盖实际 invoke，冗余声明报错）。
- `platform/bridge` `TestSearchCode*`：命中格式化与 details、全新鲜
  省略尾行、不新鲜标注尾行、宿主报错/无连接明确失败并提示回退。
- `plugins/policy/fs-index-touch`：写/编辑成功才通知、失败写不通知、
  通知失败不拖垮写、未启用/无扩展/无会话静默跳过、失败只记一次
  日志、短超时截断。
- `examples/agent` preset 经 `ada plan` 可装配。

## 7. 已知边界

- **索引范围只认会话工作区**：root 由宿主按会话绑定的工作区解析，
  宿主自身源码等工作区外目录不在索引内，`search_code` 查不到不是
  「不存在」。这一边界在工具摘要、rpc 系统提示「代码检索」段与空
  结果文案里都明示（批 E5：真机机器人在非 ada_work 工作区创建插件、
  摸宿主源码时 255 次调用没用 `search_code`——范围外本就查不到，
  且当时没有任何模型可见文案说清边界）。要查工作区外代码仍走
  `search_files`（完全权限可搜绝对路径）/`run_shell`；把宿主仓纳入
  索引是产品取舍，未做。
- 子代理/续聊子会话继承父机器人绑定（根会话坐标
  `Meta.RootSessionID`，桌面另按父卡片归属兜底），`search_code`
  在子代理里与主会话同口径可用；真无绑定时错误明示回退
  `search_files`。
- 只支持桌面宿主；headless 无索引（有意为之，见 §1 与 §3 回退）。
- `index.status` 本批未暴露成工具：新鲜度已随每次 `index.search`
  结果返回，单独的状态工具等 UI/诊断有真实需求再加，不预先堆工具面。
- 删除/改名与 shell 改文件靠宿主轮询，延迟取决于 ada_index 的轮询
  周期；touch 只保证 agent 经 fs seam 的写/编辑即时送达。
