# 清单(plugin.json)与种类

## 1. 三种 kind

| kind | 代码在哪 | 谁来装载 | 能否运行期新增 |
|---|---|---|---|
| `ts` | `plugin.ts`(ESM 源码) | `ada_go` 装配时用内置 esbuild 现场编译(**不需要 Node**) | **能**:`plugin_scaffold` 落到等级目录(§6)+ `plugin_activate` 动态装配,不用改 preset、不用重启 |
| `go` | 编译进宿主的 Go 实现,注册在 `platform/host/builtins` | `ada_go` | **不能**:改代码 + 注册 builtins + 重新编译 |
| `ui` | `ui/*.tsx` 组件 | 桌面宿主 `ada_chat` | **能**:落等级目录的桌面扫描三层(§6)或装进安装根,`plugin_activate` 登记后桌面收到通知自动重扫装载 |

- `kind` 缺省视为**旧清单**(组件与 `plugin.json` 同目录、`entry` 是组件名),
  `plugin.Load` 会把它归一成 `ui` 段;新清单必须写 `kind`。
- `ts` / `go` 插件可以再带一段 `ui`(全栈插件):agent 只装后端,桌面只装界面,
  **同一份 `plugin.json` 同时声明两侧**。

## 2. 目录

新建插件的目录只能由 `plugin_scaffold` 按等级落点生成(§6),禁止手写新建,
尤其禁止工作区根 `plugins/<id>/`(非扫描层,重启也看不到)。生成物形状:

```
<等级落点>/<id>/
  plugin.json   清单(id 与目录同名)
  plugin.ts     后端入口(kind=ts)
  ui/           界面组件(kind=ui 或全栈;ui.dir 缺省 ui)
    HelloCard.tsx
  README.md     可选:给下一个维护者
```

## 3. 字段全表(agent 侧)

清单解析是**严格**的(`DisallowUnknownFields`):拼错字段直接报错,不会忽略;
`ada check <目录>` 报错时会把合法字段表一起列出来对着改。下表与
`ada_plugin/manifest.go` 的并集 struct 对齐;标「内部」的字段作者不要写。

| 字段 | 类型 | 必填 | 合法值 / 示例 | 说明 |
|---|---|---|---|---|
| `$generated` | string | 内部 | — | 内置 Go 清单生成标记,手写清单不带 |
| `id` | string | ✅ | `^[a-z][a-z0-9]*(-[a-z0-9]+)*$`,如 `my-helper` | 小写字母开头 kebab-case,**与目录同名**;id 重复装配失败 |
| `name` | string | 建议 | `"任务板"` | 展示名,TS/UI 可写中文;Go 插件 name=id 由生成器写 |
| `version` | string | ✅ | semver,如 `0.1.0` | 插件发布版本,与服务版本、engines 无关 |
| `kind` | string | 新清单 ✅ | `ts` / `go` / `ui` | 缺省=旧清单(仅桌面兼容),新清单必须写 |
| `description` | string | 否 | 一句话 | 进插件列表/详情展示 |
| `publisher` | string | 否 | `"issueye"` | 发布者标识,展示用 |
| `entry` | string | ts 二选一 | `"plugin.ts"` | TS 源码入口(相对插件目录);kind=ui 禁止写 |
| `artifact` | string | ts 二选一 | `"artifact.json"` | 预编译产物(第三方依赖构建期打包,见 §3.3);与 entry 可并存,loader 优先 artifact |
| `inject` | object | 否 | 见 §3.1 | 依赖服务声明 `{required, optional, versions}`;kind=ui 必须为空 |
| `provide` | string[] | 否 | `["my-service"]` | 对外提供的服务名(TS 用 `ctx.provide`,Go 由代码声明) |
| `provideVersions` | object | 否 | `{"my-service":"2.1.0"}` | 所提供服务的 semver;键必须在 provide 里;未声明按 `1.0.0` |
| `mechanismFor` | string[] | 内部 | `["ts"]` | 机制依赖提供者声明(值只能 go/ts/ui 且必须有 provide);普通插件不写 |
| `caps` | string[] | 否 | 见 §3.2 | 调用点能力声明,不是授权;信任不够装配被拒 |
| `host` | string[] | TS 用 `ada:*` 时必填 | 16 个命名空间见下 | 宿主命名空间白名单。**未声明 = 零命名空间**(与 `[]` 等价),未授权模块被裁掉、import 失败;`"*"`=全部且不能再列其它;重复/拼错校验期报错。核心机制(`ctx.tool`/`ctx.store`/`ada:store`/`ada:tool`)永远保留 |
| `hostMethods` | string[] | 用 invoke 时必填 | `["bus.publish"]` | 反向方法白名单:精确名或尾部通配(`index.*`),裸 `*` 非法;只有 kind=ts 能声明;**未声明 = 零反向方法**;声明了却没在 `host` 开 `host` 校验期报错;只声明实际调用的,冗余 `ada check` 警告。全集见 `references/host-methods.md` |
| `trust` | string | 不要自述 | `builtin/official/verified/third-party` | 由安装来源决定,**不能在清单里自述提升**;磁盘 TS 插件一律 third-party |
| `engines` | object | 否 | `{"ada":">=0.4.0"}` | 引擎约束,键目前只许 `ada`,写别的校验报错 |
| `config` | object | **不要写** | — | 参数属于 preset 的 `patch`(见 `references/preset.md`);清单只陈述 id/依赖/提供 |
| `disabled` | bool | 否 | `true` | 清单级默认禁用(preset disable 也能关);生成骨架不写 |
| `activation` | string | 否 | `startup` / `on-demand` | 懒激活声明;缺省按宿主默认。普通工具插件不写 |
| `digest` | string | 内部 | `sha256:<64 位小写 hex>` | 顶层组合摘要,发布/安装工具写;手改清单后摘要不符会被拒,不要手写 |
| `runtime` | object | 否 | `{"pool":4}` | TS 运行时选项;`pool` 0/1=单 Runtime,>1 需 `stateless:true`,上限 8 |
| `stateless` | bool | 否 | `true` | 作者承诺无模块级可变状态、不写 ctx.store/jobs;只有它为 true 才能 pool>1 |
| `ui` | object | kind=ui ✅ | 见 §4 | 界面段;ts/go 可带(全栈) |
| `skills` | object[] | 否 | 见 §7 | 自带技能声明 |
| `events` | object | 用 waterfall/emit 时必填 | `{"waterfall":["llm/request"],"emit":["control/update"]}` | 事件改写/广播声明:注册/派发未声明事件装配期被拒;属 consent 权限面,新增事件重新同意;不许通配;仅 kind=ts;`ctx.on` 只观察不声明 |
| `degradation` | object | 否 | `{"group":"robot-mode","name":"额外策略","loss":"额外纪律注入","order":40}` | 降级自声明:本插件缺失/停用时宿主明示失去什么(列表补行/横幅/preamble);只影响明示不授予权限,未声明=缺失不进降级明示;`loss` 必填一句话 ≤200 字 |
| `assets` | object[] | 否 | 见下 | 大文件资产声明 |
| `deps`/`capabilities`/`slots`/`sha256`/`signature` | — | **禁止** | — | legacy 旧清单字段,agent 侧出现即拒绝;新清单用 ui 段 |

`host` 16 个命名空间:`fs`/`shell`/`secrets`/`plan`/`session`/`llm`/
`prompt`/`tools`/`workspace`/`sched`/`subagent`/`jobs`/`host`/`ask`/
`net`/`env`。注意 **`net` 没有 `ada:net` 模块**:它只裁剪
`fetch`/`node:http` 等网络出口的授权面,不要 `import "ada:net"`。

`assets` 每项 `{name,url,sha256,size,path}`:本体不进插件包,安装后按
声明下载到插件目录内 `path` 并校验。`url` 只许 https,`sha256` 64 位
小写 hex,`size` 1..2GiB,`path` 规范相对路径且不与包内文件/保留名
重名;声明进组合摘要与安装同意(名称/大小/来源域名逐项展示)。
**运行时取用**:宿主下载落盘后不自动把路径塞给插件——骨架约定经
preset patch 的 `config.assetPath` 传宿主绝对路径(见
`references/preset.md` §2),插件用 `ada:fs` 读;没配就明确报错,
不要猜插件目录的宿主路径(虚拟根里没有它)。

### 3.1 inject 服务名全集(20 个)与 required/optional 取舍

`inject.required` 缺失 → 插件 **pending**(不装配,不是静默跳过);
`inject.optional` 缺失 → 照常装配,插件自己降级。`inject.versions`
是服务名→版本约束(如 `">=2.0.0"`),键必须是已声明的 required/optional;
必需不兼容阻断计划,可选不兼容按缺失处理。

| 服务名 | 提供者(内置) | 什么时候需要 |
|---|---|---|
| `tools` | seam-tools | 注册工具(`ctx.tool`)——工具插件必写 required |
| `fs` | seam-fs | 用 `ada:fs` 读写文件 |
| `shell` | seam-shell | 用 `ada:shell`/`ada:jobs` 跑命令 |
| `host` | seam-host | 用 `ada:host.invoke` 调反向方法(全栈 bus);取舍见 `references/fullstack.md` §2 |
| `host.modules` | host-modules | TS 插件机制依赖,由宿主/preset 保证在场,作者不用声明 |
| `session` | seam-session | 用 `ada:session` 读/写会话事件 |
| `llm` | seam-llm | 用 `ada:llm.complete` 独立调模型 |
| `prompts` | seam-prompts | 用 `ada:prompt` 注册系统提示段 |
| `ask` | seam-ask | 用 `ada:ask` 向用户提问/通知 |
| `secrets` | seam-secrets | 用 `ada:secrets` 按名取密钥 |
| `workspace` | seam-workspace | 用 `ada:workspace` 查工作区信息 |
| `subagent` | seam-subagent | 用 `ada:subagent.run` 委派子代理 |
| `sandbox` | seam-sandbox | 沙箱判定(策略插件用,普通工具不写) |
| `approval` | seam-approval | 审批门禁(策略插件用) |
| `caps` | caps-static | 能力授权判定(策略插件用) |
| `agent` / `agent.runner` | agent-loop | 驱动一轮对话(core/宿主用) |
| `control` | agent-control | 控制面(宿主 RPC 用) |
| `compaction` | compaction-basic | 上下文压缩(core 用) |
| `retrospect` | retrospect | 会话回顾(core 用) |

取舍原则:功能没它就不能成立 → required(缺了 pending,问题暴露在
装配期);没它能降级出有用结果 → optional + 代码里探活降级。
`ada check` 单目录模式会按 inject 自动拼最小 preset 并点名提供者;
正式 preset 没启用提供者时插件停在 pending,`plan` 里看得见。

### 3.2 caps 合法值全集与最低信任

caps 是**声明**不是授权:声明了、信任不够,装配被拒。磁盘 TS 插件是
third-party,所以下表里最低信任高于 third-party 的 caps 写了就装配
失败——普通插件通常**不写 caps**(host 白名单已表达模块面),
只有纯 `kind:"ui"` 写 `caps:["ui"]`(发布靠签名提升信任)。

| caps 形态 | 对应 host | 最低信任 |
|---|---|---|
| `fs.read` | fs | third-party |
| `fs.write` | fs | verified |
| `exec` / `process` / `process.isolated` | jobs、shell | official |
| `secrets.<name>` | secrets | verified |
| `config.<name>` | — | verified |
| `rpc.listen.pipe/tcp/tls/unix` | net | verified |
| `ui` / `ui.<name>` | — | verified |

词表权威源是 SDK 生成参考 `ada_go/sdk/ts/reference.generated.md`
(仓库内路径;发行包里没有时以本表为准)。

### 3.3 entry 与 artifact(第三方依赖)

- `entry`:源码入口,装配时内置 esbuild 现场编译,相对 import 一起打包
  (见 `references/ts-api.md` §1 多文件边界)。
- `artifact`:预编译产物。插件要用第三方纯 JS 依赖时,在 `package.json`
  的 `dependencies` 声明并在构建期打包进 artifact(运行时没有
  `node_modules` 解析、没有 `.node`、未声明裸说明符拒绝);原理与命令
  见仓库 `ada_go/docs/plugin-authoring.md` §4.0.4。普通插件只用 entry。

## 4. ui 段

```json
"ui": {
  "apiVersion": 2,
  "dir": "ui",
  "entry": "HelloCard",
  "components": ["HelloCard", "HelloSide"],
  "slots": [{ "slot": "panel.right", "component": "HelloCard", "order": 10 }],
  "capabilities": ["host.sessions.current"],
  "digest": "sha256:…"
}
```

| 字段 | 必填 | 说明 |
|---|---|---|
| `apiVersion` | ✅ | 只接受 `2`(ada_tsx 运行时;`1` 已失效,须按新作者面重写并重新打包签名) |
| `dir` | 否 | 组件目录,缺省 `ui` |
| `entry` | ✅ | 入口组件名(编译后的名字),**不是**后端入口 |
| `components` | 否 | 声明的组件清单;写了就必须包含 `entry` |
| `slots` | 否 | `{slot, component, order, width, height, title, description}`;`slot` 必须是宿主已注册的;`title`≤60 字/`description`≤120 字,是菜单类贡献(bot.menu/command)的文案,见 `references/ui-plugin.md` §1/§2.4 |
| `capabilities` | 否 | 桌面宿主服务白名单 `service.method`,支持 `host.*` 通配;**不进入** `caps` |
| `digest` | 否 | `ui.manifest.json` 的规范化摘要;发布工具写,存在即校验 |

- `caps` 与 `ui` 段**正交**:界面存在性由 `ui` 段本身表达(安装同意页读 `ui` 段),
  不要求 `caps` 含 `"ui"`。只有纯 `kind:"ui"` 插件写 `caps:["ui"]`;
  带 `ui` 段的 TS 全栈插件从磁盘装载是 third-party,而 `caps` 里的 `ui`
  要求 verified 信任——写了整个 agent 装配失败,不要写。
- `kind:"ui"` 是纯界面插件,不能出现在 agent preset(计划期报 `ui-plugin`)。
- **组件改名五处同步**(漏一处装载失败或槽位找不到组件):组件名
  缺省由 scaffold 按 id 派生(分段首字母大写拼接+`Panel`,见 SKILL
  §四),改名时逐处对齐——

  | # | 位置 | 改成 |
  |---|---|---|
  | 1 | 清单 `ui.entry` | 新组件名 |
  | 2 | 清单 `ui.components[]` | 含新组件名(写了就必须含 entry) |
  | 3 | 清单 `ui.slots[].component` | 新组件名(每个引用该组件的槽位) |
  | 4 | `ui/<组件>.tsx` 的 default export `name` | 新组件名(合法标识符,不能带点;全局唯一) |
  | 5 | 文件名 `ui/<组件>.tsx` | 与组件名同名 |

  插件 id 改名是另一回事(目录名/id/主题 `topic/<id>/`/面板
  `pluginId`/工具名都要动,且 consent 记录按 id+dir 键):不要原地
  改 id,按新 id 重新 scaffold 生成再搬业务代码。

## 5. 生成与一致性

**Go 插件的清单不是手写的**:它由 `platform/catalog` 从 `builtins.Plugins()` 导出,
测试逐字节比对(mismatching 会直接失败)。

```powershell
go run ./scripts/tools/builtins-dump -source plugins   # 生成/刷新 plugins/**/plugin.json
```

注意:Go 插件的 `name` 来自 `kernel.Func` 的插件名,**等于 id**——所以 Go 插件改不了展示名,
改名会让清单与注册表不一致。TS / UI 插件的 `name` 可以自由写中文。

**UI 产物**:

```powershell
# 在 ada_t 模块目录执行(<插件目录> 相对 ada_t);口径单源见 SKILL §六.3
go run ./cmd/ada pack <插件目录> -types            # format 3 产物(ui.moebc+ui.manifest.json),回写 ui.digest,生成 d.ts
go run ./cmd/ada pack <插件目录> -key <私钥文件> -key-id <密钥名>  # 打包并签名(plugin.sig.json format 3)
go run ./cmd/ada verify <插件目录>                 # 只校验产物/摘要/签名,不安装
```

发布包默认**不带** `.tsx` 源码,只带预编译产物(`ui.manifest.json` + plan/module/style/i18n)。

## 6. 五级等级与落点选择

插件从哪一层目录来,决定它给谁用、能不能覆盖同 id 的另一份。
`plugin_scaffold` 的 `level` 就是选落点(缺省 `private`):

| 级 | level | 目录 | 给谁用 | 桌面扫面板 |
|---|---|---|---|---|
| 系统内置 | (不能生成) | 随程序发布 / preset 指定 | 所有人 | 内置装载 |
| 全局 | `global` | `<配置目录>/.ada/plugins` | 所有机器人共享 | ✅ |
| 编排共享 | `shared` | leader 家目录 `orchestration/plugins` | 编排名单共享(需共享开关开) | ✅ |
| 项目 | `workspace` | `<工作区>/.ada/plugins`,跟随仓库 | 这个项目 | ❌ 不扫 |
| 机器人 | `private` | 机器人家目录 `plugins/` | 只给当前机器人 | ✅ |

怎么选:试作/个人用 `private`(默认);确认通用、要所有机器人都有才升
`global`;团队编排共用选 `shared`(本会话没有编排上下文或共享开关没开时
scaffold 明示报错并列可选落点);要随仓库分发给项目选 `workspace`——但
桌面不扫项目层,`ui`/`fullstack` 落这里面板不出现,且项目层信任最低。

冲突规则(显式报告,不静默吞):内置永不被覆盖;低信任不能影子高信任
(项目层只能新增,不能覆盖全局/编排/机器人/内置的同 id);同信任层内
机器人 > 编排 > 全局。启停是全局默认 + 每机器人三态覆盖(跟随/仅此开/
仅此关),调 plugin_activate 或重启进程后生效(启停覆盖本身仍是进程级输入,见 plugin-levels)。完整口径见仓库 `ada_chat/docs/plugin-levels.md`。

落点四层由宿主注入(`ADA_RPC_PLUGIN_DIRS`),生成即可装配、不用改
preset;某层在本会话不可用时 scaffold 报错列可选落点,不猜路径。
新建只能经 `plugin_scaffold` 落到这批目录;禁止手写到没人装配的位置
(如工作区根 `plugins/<id>/`)再改 preset 绕。

桌面(`ada_chat`)搜索根,按顺序:`ADA_CHAT_PLUGINS`(可多个,按系统分隔符)→
`ADA_CHAT_INSTALL_ROOT` 或包内 `data/plugins` → `<用户配置目录>/ada_chat/plugins` →
`<当前目录>/plugins` → `<exe 旁>/plugins` → 等级目录用户自建三层
(机器人家目录 → 编排共享 → 全局)。没有 `ui` 段的目录直接跳过。
**这张表是桌面宿主的搜索根,不是 agent 的落点表**:其中
`<当前目录>/plugins` 是桌面进程启动时的工作目录(本地开发用)、
`<exe 旁>/plugins` 是发行包目录,都不是会话工作区根——agent 把
插件建到工作区根 `plugins/<id>/` 仍是非扫描层误放(机器人不装配、
桌面也不按会话工作区找),禁止口径不变(见 SKILL §四)。agent 落点
只认五级扫描层经 `plugin_scaffold` 生成;搜索根只决定桌面去哪
装载 `ui` 段,不决定 agent 侧装配。
- 信任来源:`ada install` 写出的安装索引 `index.json`(trust / signed / digest)优先;
  没有索引时按 keyring(`ADA_CHAT_PLUGIN_KEYS`)决定是否要求预编译产物与签名。
- 环境变量分级:作者面只有落点相关的 `ADA_RPC_PLUGIN_DIRS`(宿主注入
  五级落点,作者不自己设)与桌面搜索根 `ADA_CHAT_PLUGINS`/
  `ADA_CHAT_INSTALL_ROOT`;`ADA_CHAT_PLUGIN_KEYS`、consent 文件变量等是
  运维面,插件代码不要读、不要依赖。
- 生产策略可开 `RequirePrebuilt`(只收 `ui.manifest.json`)与 `RequireSignature`(验 `plugin.sig.json`);
  开了之后**没有回退源码**这条路,摘要不符即 `EUIARTIFACT`。
- 签名信封覆盖清单原文与组合摘要,所以**能力白名单也随摘要一起受保护**:改清单必须重算摘要并重签。

## 7. 自带技能(skills)

插件可以随包带技能(SKILL.md),模型在 `skill_list` 里看得到,细节按需 `skill_show`:

```json
"skills": [{
  "name": "机器人使用说明",
  "description": "机器人是什么、怎么新建与委派;新建机器人前先读这一份",
  "path": "${PLUGIN_PATH}/skills/bot-guide/SKILL.md"
}]
```

| 字段 | 说明 |
|---|---|
| `name` | 必填,同一插件内不重复 |
| `description` | 一句话说明**什么时候**用;它进技能清单,决定模型会不会去读 |
| `path` | `SKILL.md` 的位置:**绝对路径**,或以占位符开头 |

路径占位符由宿主在装配期展开成**绝对路径**(技能这一层没有虚拟根):

| 占位符 | 展开成 |
|---|---|
| `${PLUGIN_PATH}` | 插件目录(自己带技能时用这个) |
| `${GLOBAL_PATH}` | `<配置目录>/.ada/skills` |
| `${WORKSPACE_PATH}` | `<工作区>/.ada/skills` |
| `${BOT_PATH}` | `<家目录>/bots/<机器人 id>/skills` |
| `${LEADER_PATH}` | `<家目录>/bots/<leader id>/orchestration/skills` |

- 裸相对路径会被拒绝:它容易让人以为是相对工作区,实际却相对插件目录;
- 拼错的占位符(`${WORKSPACE_PATHS}`)会报「未知占位符」,不会被当成相对路径糊过去;
- 技能目录里的其它文件(`references/*.md`、`scripts/*`)由宿主列进「附带文件」,
  模型用 `skill_show file=references/x.md` 一份一份读——**别把所有内容塞进 SKILL.md**;
- 正文不要写宿主绝对路径:换机器就失效,技能里用相对技能目录的路径。

## 8. 依赖与顺序

装配顺序由 `inject` 推导(依赖图拓扑序),**不是**声明顺序。所以:

- 需要某个服务就写进 `inject.required`,不要「先假设它在」;
- required 缺失是 `pending`,不是 nil 判断——别用 `if (ctx.fs)` 之类的手工兜底掩盖装配问题;
- 同一个 id 不能出现两次。
