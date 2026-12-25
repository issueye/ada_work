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

## 3. 字段(agent 侧)

| 字段 | 必填 | 说明 |
|---|---|---|
| `id` | ✅ | kebab-case,**与目录同名**;id 重复会让装配失败 |
| `name` / `version` | ✅ | 展示名;version 必须是 semver |
| `kind` | 新清单 ✅ | `ts` / `go` / `ui` |
| `entry` / `artifact` | ts 必须有其一 | 源码入口,或预编译产物 |
| `inject.required` | 否 | 依赖的服务名。**缺失 → 插件 pending**(不是静默跳过) |
| `inject.optional` | 否 | 缺了照常装配,插件自己降级 |
| `provide` | 否 | 对外提供的服务名(Go 由代码声明;TS 用 `ctx.provide`) |
| `caps` | 否 | 代码需要的调用点能力(`fs.read` / `fs.write` / `exec`…),是**声明**,不是授权;信任不够时装配被拒 |
| `host` | TS 用 `ada:*` 时必填 | 宿主命名空间白名单(`fs`/`shell`/`secrets`/`plan`/`session`/`llm`/`prompt`/`tools`/`workspace`/`sched`/`subagent`/`jobs`/`host`/`ask`/`net`/`env`)。**未声明 = 零命名空间**(与 `[]` 等价),未授权的 `ada:*` 模块被裁掉、import 失败;`"*"` = 全部。核心机制(`ctx.tool`/`ctx.store`/`ada:store`/`ada:tool`)永远保留。拼错命名空间校验期报错 |
| `hostMethods` | 用 `ada:host.invoke` 时必填 | 反向方法白名单:精确名(`bus.publish`)或尾部通配(`index.*`),裸 `*` 非法。**未声明 = 零反向方法**,未覆盖的方法运行期 `EDENIED`;声明了却没在 `host` 开 `host`,校验期报错。只声明实际调用的,冗余会被 `ada check` 警告 |
| `assets` | 否 | 大文件资产声明数组,每项 `{name,url,sha256,size,path}`:本体不进插件包,安装后按声明下载到插件目录内 `path` 并校验。`url` 只许 https,`sha256` 64 位小写 hex,`size` 1..2GiB,`path` 规范相对路径且不与包内文件/保留名重名;声明进组合摘要与安装同意(名称/大小/来源域名逐项展示)。运行时读资产要宿主给的绝对路径,骨架不猜路径 |
| `description` | 否 | 一句话说明,进插件列表/详情展示 |
| `trust` | 否 | 由安装来源决定,**不能在清单里自述提升**;磁盘上的 TS 插件一律 third-party |
| `config` | **不要写** | 参数属于 preset 的 `patch`;清单只陈述 id / 依赖 / 提供 |

清单解析是**严格**的(`DisallowUnknownFields`):拼错字段直接报错,不会忽略;`ada check <目录>` 会把合法字段表一起列出来对着改。

## 4. ui 段

```json
"ui": {
  "apiVersion": 1,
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
| `apiVersion` | ✅ | 只接受 `1`(与产物格式 `planVersion` 是两件事) |
| `dir` | 否 | 组件目录,缺省 `ui` |
| `entry` | ✅ | 入口组件名(编译后的名字),**不是**后端入口 |
| `components` | 否 | 声明的组件清单;写了就必须包含 `entry` |
| `slots` | 否 | `{slot, component, order, width, height, title}`;`slot` 必须是宿主已注册的 |
| `capabilities` | 否 | 桌面宿主服务白名单 `service.method`,支持 `host.*` 通配;**不进入** `caps` |
| `digest` | 否 | `ui.manifest.json` 的规范化摘要;发布工具写,存在即校验 |

- `caps` 与 `ui` 段**正交**:界面存在性由 `ui` 段本身表达(安装同意页读 `ui` 段),
  不要求 `caps` 含 `"ui"`。只有纯 `kind:"ui"` 插件写 `caps:["ui"]`;
  带 `ui` 段的 TS 全栈插件从磁盘装载是 third-party,而 `caps` 里的 `ui`
  要求 verified 信任——写了整个 agent 装配失败,不要写。
- `kind:"ui"` 是纯界面插件,不能出现在 agent preset(计划期报 `ui-plugin`)。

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
go run ../ada_t/cmd/adat plugin build <dir> -write   # 编译 ui/ 与 ui.manifest.json,写回 ui.digest
go run ../ada_t/cmd/adat plugin verify <dir>/ui      # 只校验产物摘要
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
- 信任来源:`ada install` 写出的安装索引 `index.json`(trust / signed / digest)优先;
  没有索引时按 keyring(`ADA_CHAT_PLUGIN_KEYS`)决定是否要求预编译产物与签名。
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
