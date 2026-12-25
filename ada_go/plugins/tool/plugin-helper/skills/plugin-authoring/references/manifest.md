# 清单(plugin.json)与种类

## 1. 三种 kind

| kind | 代码在哪 | 谁来装载 | 能否运行期新增 |
|---|---|---|---|
| `ts` | `plugin.ts`(ESM 源码) | `ada_go` 装配时用内置 esbuild 现场编译(**不需要 Node**) | **能**:写进工作区目录 + 改 preset + 重启机器人进程 |
| `go` | 编译进宿主的 Go 实现,注册在 `platform/host/builtins` | `ada_go` | **不能**:改代码 + 注册 builtins + 重新编译 |
| `ui` | `ui/*.tsx` 组件 | 桌面宿主 `ada_chat` | **能**:装进桌面安装根 + 重启桌面进程 |

- `kind` 缺省视为**旧清单**(组件与 `plugin.json` 同目录、`entry` 是组件名),
  `plugin.Load` 会把它归一成 `ui` 段;新清单必须写 `kind`。
- `ts` / `go` 插件可以再带一段 `ui`(全栈插件):agent 只装后端,桌面只装界面,
  **同一份 `plugin.json` 同时声明两侧**。

## 2. 目录

```
plugins/<id>/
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
| `caps` | 否 | 代码需要的调用点能力(`fs.read` / `fs.write` / `exec`…),是**声明**,不是授权 |
| `trust` | 否 | 由安装来源决定;磁盘上的 TS 插件一律 third-party |
| `config` | **不要写** | 参数属于 preset 的 `patch`;清单只陈述 id / 依赖 / 提供 |

清单解析是**严格**的(`DisallowUnknownFields`):拼错字段直接报错,不会忽略。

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

- 带 `ui` 的插件,`caps` 里必须再写 `"ui"`:安装同意页据此展示「会往界面里放东西」。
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

## 6. 信任与安装位置

- 桌面(`ada_chat`)的搜索根,按顺序:`ADA_CHAT_PLUGINS`(可多个,按系统分隔符)→
  `ADA_CHAT_INSTALL_ROOT` 或包内 `data/plugins` → `<用户配置目录>/ada_chat/plugins` →
  `<当前目录>/plugins` → `<exe 旁>/plugins`。没有 `ui` 段的目录直接跳过。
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
