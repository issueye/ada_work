# 插件创作文档审计附录（批 H 收尾）

> 这是批 H 的收尾附录：记录插件创作文档缺口审计（A40/B60）的覆盖
> 结论、内部不对外判定与文档覆盖率门禁覆盖面。审计临时清单已转入
> 本附录并删除，本文是唯一留存口径；后续改文档先看分工单源，
> 不要把同一事实抄到第二处。
>
> 分工单源：**怎么做**（配方、合法值表、报错对照）在 plugin-helper
> 技能「写一个插件」（`plugins/tool/plugin-helper/skills/plugin-authoring/`）；
> **为什么/边界**在 [plugin-authoring.md](plugin-authoring.md)；
> **查全集与判读**（CLI、登记机制）在
> [plugin-api-reference.md](plugin-api-reference.md)。

## 审计口径与批次处置

- 基线：批 E/F/G 后（`121b37e`）。证据来自一次真机插件创作会话的
  工具调用去重计数（同一调用在会话文件里有 3 份副本，去重后
  394 次，其中 `run_shell` 227 次）；会话当时读到的是旧版技能，
  故覆盖状态一律按审计时现行文档判定：已覆盖=照文档做不会再去
  逆向宿主，部分=有提及但缺关键参数/合法值/判读，未覆盖=文档
  仍无，矛盾=文档之间或与代码不一致。
- A 部分（会话缺口 40 条）：审计时已覆盖 12、部分 22、未覆盖 5
  （A14/A16/A17/A23/A31）、矛盾 1（A13）。
- B 部分（对外 API 面 60 项）：审计时已覆盖 3（B55/B57/B58）、
  部分 46、未文档化 7（B25/B26/B28/B29/B30/B32/B38）、
  内部不对外 4（B46/B48/B51/B60）。
- 处置批次：H2 技能操作手册补全（A/B 技能侧）；H3 docs 参考补全
  （新建 plugin-api-reference、plugin-authoring 原理侧补齐）；
  H4 可发现性（技能触发描述、系统提示指向技能、工具摘要指向
  章节）；H5 对外 API 文档覆盖率门禁；H6 纸面演练（弱模型只读
  文档做全栈插件）发现的残留缺口与矛盾修复 + 本附录。
- 结论口径：下表「收尾」指文档已给出可照做的配方/合法值/判读或
  明示边界，不等于真机验证过。真实 Windows 窗口面板动态出现、
  弱模型新会话全流程仍待真机复测（见文末未验证边界）。

## A40 覆盖结论

| 编号 | 问题 | 收尾落点 |
|---|---|---|
| A01–A04 | 落点五级/scaffold 参数/activate 生效/清单最小字段 | 审计时已覆盖（批 E/F/G），保持；H6 补 activate 六态操作表与首次 pending 预期（SKILL §六.4） |
| A05 | inject 服务名全集与提供者 | 技能 manifest §3.1 服务表（20 个） |
| A06 | host 白名单与 `net` 无模块 | manifest §3、ts-api §4 明示 |
| A07 | hostMethods 语法 | manifest §3、fullstack §2；方法全集见 B25–B32 |
| A08 | 全栈不写 `caps:["ui"]` | manifest §4、fullstack §2、SKILL §五、pitfalls |
| A09 | ui 段字段 | manifest §4；H6 补组件改名五处同步表 |
| A10 | preset schema 与相对路径基准 | 新建技能 preset.md；H6 统一双基准口径（`plugins[]` 相对 preset 目录、patch 资源路径相对装配基目录） |
| A11 | `ada check` 三种目标与输出判读 | SKILL §六.2 判读表、plugin-api-reference §1.3 |
| A12 | `--smoke` 替代自建 replay | SKILL §六红线明示；replay 标内部不对外（B60） |
| A13 | adat 参数口径矛盾 | SKILL §六.3 为单源，tsx/manifest 对齐 |
| A14 | adat 来源（发行包无 adat） | SKILL §六.3：无源码靠 activate+桌面重扫，不自建 |
| A15 | 工具定义与返回形状 | ts-api §3 补全并指向 SDK 类型 |
| A16 | 工具 error 语义与熔断 | ts-api §3：业务结论用 ok，error 只给调用失败；H6 补失败用例 smoke 判读 |
| A17 | TS 多文件与数据文件边界 | ts-api §1：相对 import 打包、数据文件读不到 |
| A18 | 状态放哪（store 三者） | ts-api §2 对照表+限额+不落盘明示 |
| A19 | ada:fs 路径口径 | ts-api §4 路径表 |
| A20 | bus 主题命名 | fullstack §1/§3（审计时已覆盖） |
| A21 | bus 限额与 UI poll 4000 rune 截断 | fullstack §1 限额表；H6 补逐项裁剪+省略标注配方 |
| A22 | 面板订阅口径 | fullstack §3（审计时已覆盖） |
| A23 | agent 侧 bus 订阅四法 | fullstack §5 |
| A24 | inject host required/optional | fullstack §2；H6 补判断规则与默认推荐（保留 required） |
| A25 | 静态 import 裁剪与 dispatch 直调 | ts-api §4；`__adaHost.dispatch` 明示内部不对外 |
| A26 | panel.right 槽位形态 | ui-plugin §1/§2.3（fill 不写死宽度）；H6 补空状态分工 |
| A27 | ui.capabilities 全集与返回形状 | ui-plugin §3 全集表+通用/专用分级 |
| A28 | UI setup 契约 | tsx.md setup 契约、ui-plugin §3–§5（审计时已覆盖） |
| A29 | UI 多文件 | tsx.md 多文件示例 |
| A30 | UI 产物与 digest 判读 | SKILL §六.3、manifest §5 |
| A31 | 宿主可用性探活 | fullstack §2 `caps()` 探活+降级 |
| A32 | 形态默认决策 | SKILL §一默认决策表 |
| A33 | PowerShell 惯用法 | SKILL §零、pitfalls §2 |
| A34 | 查代码分工 | SKILL §零（审计时已覆盖） |
| A35 | 技能版本与三名对照 | SKILL 头部名称对照；H6 补 frontmatter version 与规范代际说明 |
| A36 | patch→config | preset.md §2、manifest §3 |
| A37 | 事件名与 payload | ts-api §6 事件表（手写表；无注册表，门禁未覆盖，见下） |
| A38 | ctx.provide 适配 | ts-api §2 指针到 plugin-authoring §4 |
| A39 | 自带技能与 assets 声明 | manifest §3/§7（审计时已覆盖） |
| A40 | 发布/安装面 | plugin-api-reference §1.4，技能只给指针 |

## B60 覆盖结论

| 编号 | API 面 | 收尾落点 |
|---|---|---|
| B01–B20 | agent 侧 `ada:*` 模块（hostmod 15 命名空间+核心 store/tool+net 出口）与 node:*/全局 | ts-api §4 签名表、§5 全局与 node:* 全集；签名权威源指向 `ada_go/sdk/ts/`（B54）；`net` 无模块明示（B18） |
| B21 | ctx 能力 | ts-api §2 修正不存在的 `ctx.inject`、`effect(label, cleanup)` 真签名、补 sessionStore |
| B22 | 工具 spec/result | ts-api §3（含 error 语义，A16） |
| B23 | 事件名全集 | ts-api §6 手写表；无事件注册表，门禁未覆盖 |
| B24 | inject/provide 服务全集 | manifest §3.1 服务表、ts-api §2 适配指针 |
| B25–B32 | hostMethods 反向方法全集 | 新建技能 host-methods.md（bus/bot/bot.task/ask/notify/memory/skill/index/plugin.activate）；优先用现成工具面；B32 动态族标内部（见下） |
| B33–B34 | bus 主题/ACL/限额 | fullstack §1 限额表、§3/§5 ACL 与机器人主题指针 |
| B35 | UI ctx 与事件 | ui-plugin §4 事件表、tsx.md setup 契约 |
| B36 | 槽位全集 | ui-plugin §1 为单源（19 个，H5 门禁钉死） |
| B37–B38 | host.* 桌面服务 | ui-plugin §3 全集+参数/返回+通用/专用分级；无中心登记表，门禁未覆盖（见下） |
| B39 | ada_t 控件词表 | tsx.md 速查+指向 `ada_t/docs/{tsx,cheatsheet}.md` |
| B40 | 主题令牌全集 | ui-plugin §5 |
| B41 | manifest 全字段 | manifest §3 全字段表（内部字段标注） |
| B42 | caps 词表与最低信任 | manifest §3.2 表+SDK 生成参考指针 |
| B43 | preset schema | 技能 preset.md（A10） |
| B44 | plugin-helper 六工具 | SKILL §四工具表（参数与返回） |
| B45 | ada CLI 作者面 | plugin-api-reference §1.2/§1.3/§1.4 |
| B46 | ada CLI 运维面 | 内部不对外（见下） |
| B47 | adat CLI | plugin-api-reference §2+SKILL §六.3 来源口径 |
| B48 | procplugin 协议 v3 | 内部不对外（见下） |
| B49 | artifact/第三方依赖 | manifest §3.3 指针到 plugin-authoring §4.0.4 |
| B50 | Go 内核契约 | plugin-api-reference 指针到 kernel-contract.md，技能只给边界 |
| B51 | seam Go 契约 | 内部不对外（provider 作者面，见下） |
| B52 | 错误码 | pitfalls 症状对照表（常见症状→修法）；内核错误码全集在 SDK 生成参考 |
| B53 | 环境变量面 | manifest §6 分级（作者面只留落点相关，其余标运维）；H6 补桌面搜索根与 agent 落点区分 |
| B54 | SDK 类型源 | SKILL 头部与 ts-api 头部指向 `ada_go/sdk/ts/` |
| B55 | 自带技能声明 | manifest §7（审计时已覆盖） |
| B56 | assets 运行时取用 | manifest §3：经 preset patch `config.assetPath` 传绝对路径，没配明说不猜 |
| B57 | consent/activate 状态机 | plugin-authoring §5.2/§5.3 原理+SKILL §六.4 操作表 |
| B58 | 五级等级/冲突/启停 | manifest §6（审计时已覆盖） |
| B59 | config schema 与 patch | preset.md §2（A36） |
| B60 | 会话事件/replay 格式 | 内部不对外（见下） |

## 内部不对外判定

判定原则：插件作者不应依赖的面，文档只明示边界与替代路，不给
配方；给了配方反而会让弱模型走逆向/绕门禁的路。

| 面 | 判定与原因 | 文档处置与替代路 |
|---|---|---|
| B46 ada 运维面（up/agent/rpc/relay/serve/serve-repo/repo/update 的宿主用法） | 宿主进程运维，不是插件作者验证面 | plugin-api-reference §1.5 标运维面；验证工具用 `ada check --smoke` |
| B48 procplugin 协议 v3（sidecar hello.methods/退避/心跳） | 宿主与同批构建自有进程的内部契约，协议升版即不兼容，无 `kind:"proc"` | plugin-authoring §2/§5.4 明示不对第三方开放；用宿主已有工具面 |
| B51 seam Go 接口契约 | provider 作者面，非 TS 插件作者面；已有 seam-api.md 体系 | 技能不复述，只给服务名表（manifest §3.1） |
| B60 llm-replay 格式/会话事件内部形状 | 验证已被 `--smoke` 替代，自建 replay 是审计里的大头浪费 | SKILL §六红线「不要自建 preset/replay 验证」 |
| B32 `host.pty.*`/`host.computer.*` 动态方法族 | 方法表随 sidecar hello.methods 变，专用插件面 | host-methods §6 标内部/专用；用宿主已有终端/电脑工具面 |
| `__adaHost.dispatch` 直调 | 内部通道，同样走 hostMethods 门禁，绕不过去 | ts-api §4 明示不是作者面，用 `ada:*` import |
| host.* 专用通道（indexPanel/pet/window/rpclink/pty/computer） | 内置插件通道，形状随内置插件演进 | ui-plugin §3 登记存在性并标专用，新插件不依赖 |
| 运维环境变量（consent 文件、keyring 等） | 宿主注入面，插件代码不应读/依赖 | manifest §6 分级标注，作者面只留落点相关 |

## 文档覆盖率门禁覆盖面（批 H5）

静态抽取+文档包含断言，落各模块现有门禁旁；失败信息指出缺哪个
API、应补哪个文件；抽取为空/过少也判红，防正则腐烂。新增对外
API 无文档则红。

| API 面 | 抽取源 | 文档落点 |
|---|---|---|
| ada:* shim export | hostmod 15 命名空间 42 个 export+bridge 核心 ada:store/ada:tool 10 个 | 技能 ts-api 或 SDK `modules.d.ts` |
| manifest/preset/provide/工具面 | 清单并集 struct 48 个 json 字段、preset 5 字段、provide 聚合 20 服务、plugin-helper 6 工具 | manifest.md / preset.md / manifest 服务表 / SKILL.md |
| UI 槽位 | ada_chat 已注册槽位清单 19 个 | ui-plugin.md（全名） |
| CLI 子命令 | ada 19 个、adat 8 个一级+3 个 plugin 二级 | plugin-api-reference.md |
| hostMethods | hello 登记表 37 个静态方法+2 个动态前缀；`plugin.activate` 不在登记表（同进程拦截），在 host/rpc 按方法常量单独断言 | host-methods.md |
| bus 限额 | DefaultLimits 现算 14 项数值；UI poll 4000 rune 截断抽常量单独断言 | fullstack.md 限额表 |

未纳入门禁（中期项，需先收敛注册方式再生成/断言）：

- **host.* 桌面服务**：ExposeHost 调用点散布约 50 处，无中心
  登记表；ui-plugin §3 是手写全集+分级，新增服务靠评审同步。
- **事件名**：无注册表（名+payload+方向散在各插件/内核）；
  ts-api §6 是手写表。
- **ada_t 控件属性级**：属性白名单太细，未做断言；控件词表靠
  tsx.md 速查+ada_t 文档指针。

## 未验证边界

- 弱模型新会话只读文档走完全栈插件全流程（含首次
  pending_consent 后同意续跑、下一轮 tool_find/tool_exec 验证、
  面板空状态与结果渲染）未真机复测；H6 是纸面演练修复。
- 真实 Windows 窗口的面板动态出现/换版、consent 行内确认、
  窄窗布局未在本批验证（沿用批 G 的待验项）。
- host.* 与事件名两张手写表无门禁，漂移靠评审；登记表收敛是
  中期项，未排期。
