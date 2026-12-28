---
name: 写一个插件
description: 创建插件/做个插件/新建插件/写个插件/加个面板/加个卡片/加个界面/加个工具/写个工具/给机器人加功能/做个检查面板/改插件/修改已有插件/插件不生效/面板不出现/工具看不到时必读:先读本技能再动手,第一步必须调 plugin_scaffold 生成骨架(选形态与等级落点),禁止手写目录新建、不要读宿主源码;TS 工具、UI 组件、全栈插件的清单字段、API 与验证命令。
version: 2.0.0
---

# 写一个插件

> **插件创作规范 v3。** frontmatter `version: 2.0.0` 是技能文件自身
> 版本,「规范 v3」是创作口径代际(与工具摘要 v3 标识对齐),两者
> 独立、不要互相推导;口径新旧看规范代际与工具摘要。
> 若本技能与 `plugin_scaffold` / `plugin_guide` 工具摘要的
> 说法不一致,以工具为准(工具随宿主更新,旧会话里加载的技能可能是旧版);
> 发现不一致时建议用户新开会话再创作,不要按旧口径继续。
> 名称对照:本技能现行名「写一个插件」;旧会话里可能叫
> `plugin/plugin-authoring`;随包薄指针叫 `ada-plugin-authoring`——
> 三者是同一份规范,读到任何一份都按 v3 口径(scaffold 先行)执行。
> 签名权威源:仓库 `ada_go/sdk/ts/`(index/modules/shims/generated 四份
> 类型 + reference.generated.md);本技能自带常用签名,无 SDK 时照本技能写。

**新建插件的第一步必须是 `plugin_scaffold`**(§四):选形态 `shape` 与等级
落点 `level` 生成骨架,然后只改生成物。禁止手写目录、`plugin.json` 或源码
来新建插件——手写最容易漏声明,且常落到没人扫描的目录,重启也看不到。

一个插件 = **一个目录 + 一份 `plugin.json`**。目录名就是插件 id(kebab-case)。
决定它长什么样的只有三件事:**归属**(哪一类插件)、**kind**(串在哪儿)、**注入**(依赖哪些服务)。

## 零、先直接交付(避免调查空转)

- **规范和一份参考足够开始。** 常规插件不需要逆查 `ada_chat` 宿主源码、包内编译后的 `.module.js`/`.plan.json` 或历史会话日志；用户的位置/交互描述不精确时，从下表的现成槽位或接口里选最接近的一个，写完在交付里说明边界，不要为“更完美的位置”反复推演。
- **先生成，再改生成物，再验证。** 常见 UI 插件读本技能 → `references/ui-plugin.md` → 有语法缺口才读 `references/tsx.md` → `plugin_scaffold shape=ui`(或 `fullstack`)生成 → 改生成物里的 `ui/<Entry>.tsx` 与清单 → `ada check` 校验(发布打包再 `ada pack`)→ 交付。目标是前几个工具步骤内写出文件，不把整仓扫描、编译产物阅读或重复 `plan_show`/`git status` 当作进度。
- **查文件先分工,再动手。** 在会话工作区内找定义、相关实现、调用点,先用 `search_code`(代码索引,语义/符号检索);找确切字符串、或查工作区外的路径,用 `search_files`;读已知文件用 `read_file`,看目录用 `list_dir`。`search_code` **只覆盖会话工作区**:宿主源码等工作区外目录查不到,查不到不等于不存在,不要据此下结论,也不要为摸宿主源码反复扫仓——常规插件读本技能与一份参考就够。索引不可用时它会明确报错,届时回退 `search_files`,不要反复重试索引。`run_shell` 只用于构建、校验、测试或真正需要程序执行的步骤，不用 `Get-ChildItem`/`Get-Content`/`Select-String` 代替文件工具；PowerShell 输出中文乱码通常是控制台编码，不代表文件损坏；无 `head` 用
`Select-Object -First`，原生命令 stderr 触发的 RemoteException 不是
命令失败，判读以输出的「结果:」行与退出码为准（见 pitfalls §2）。
- **只修真实失败。** `ada check` 是静态校验、不挂桌面宿主，`host.*` 调用只核对 `ui.capabilities` 声明对齐；以 `ada check`、`ada pack` 和宿主重装为准，不因此追读宿主主题/服务实现。
- **部署边界如实说明。** 生成/改完调 `plugin_activate(dir=<目录>)` 动态装配，工具下一轮对话可见；权限面扩大返回 pending_consent 时把权限面告诉用户、等桌面插件列表同意后再调一次，agent 不能自己批准。UI 面板由桌面收到激活通知后自动重扫装载（通知未达时插件列表手动刷新/点【启用】或重启桌面也可）；不要杀掉承载当前会话的 `ada_chat.exe`，也不要翻进程树/日志来确认部署。只有任务明确要求时才修改/重编宿主。

## 一、先别写代码:三问定归属

1. **它该是插件吗?** 只有四类东西不是插件:内核、基础设施(`platform/*`)、组合数据(preset/bundle)、
   宿主适配器(`platform/host/*`)。其余都必须是插件。
2. **哪一类?**

| 你要做的 | 类别 | 目录 |
|---|---|---|
| 给模型加一个工具 | tool | `plugins/tool/<xx>-helper` |
| 实现某个宿主资源(文件、shell、网络…) | provider | `plugins/provider/<name>` |
| 定义某个资源的接口(只有类型/错误/事件名) | seam | `plugins/seam/<name>` |
| 约束一次调用、必须确定性阻断 | policy(装饰器 / guard) | `plugins/policy/<name>` |
| 定义「agent 怎么跑一轮」 | core | `plugins/core/<name>` |
| 只观察、改写、通知、埋点 | 事件监听(写在某个插件里) | 同上 |

**一个插件只做一件事。** 混装 seam 与 policy 直接不合格。
上表「目录」是**内置仓布局**(`ada_go/plugins/`,多为 Go 内置插件),
**不是 agent 新建落点**:新建 TS/UI/全栈/assets 一律经
`plugin_scaffold` 落五级扫描层(§四)。

3. **哪一侧跑?** agent 侧(`ada_go` 装配,`kind=ts|go`)还是桌面侧(`ada_chat` 装载,`kind=ui` 或带 `ui` 段)。
   两侧都要就是全栈插件:一份清单,两段代码。

用户只说「做个 X 插件」时不要先提问/先调查,按默认决策表选形态直接生成,
交付时说明选择;只有落点等级涉及共享范围(global/shared)时才需要确认:

| 需求长相 | shape | level 缺省 | 说明 |
|---|---|---|---|
| 给模型加能力:查询/计算/读写/调用 | `tool` | `private` | 纯工具,最常见 |
| 检查/校验/巡检,结果要给人看 | `fullstack` | `private` | 检查工具+右侧面板,bus 预接;结论用 ok 返回(见 ts-api §3) |
| 只展示状态/做个界面卡片/弹窗/整页 | `ui` | `private` | 纯界面,无 agent 后端 |
| 带模型/词表等大文件 | `assets` | `private` | 工具+资产声明 |
| 要所有机器人都有 | 同上 | `global` | 确认通用后再升,试作先 private |
| 团队编排共用 | 同上 | `shared` | 需编排上下文+共享开关 |
| 跟随仓库分发 | 同上 | `workspace` | **桌面不扫这一层**:ui/fullstack 落这里面板不出现;纯 tool 可以 |

禁止落点:工作区根 `plugins/<id>/` 与任何自选路径都不在扫描层,
重启也看不到——只能经 `plugin_scaffold` 按 level 生成(§四)。

## 二、动笔前读哪一份

按你要写的东西挑,**一次只读一份**:

| 你要写的 | 先读 | 需要时再读 |
|---|---|---|
| TS 工具插件(给模型加工具) | `references/ts-api.md` | `references/manifest.md` → `references/examples.md` |
| UI 组件(往桌面界面里放一块) | `references/ui-plugin.md` | `references/tsx.md` → `references/examples.md` |
| 全栈(后端 + 界面,一份清单) | `references/fullstack.md` | `references/ui-plugin.md`、`references/manifest.md` |
| 清单字段、种类、校验与生成 | `references/manifest.md` | —— |
| 反向方法 hostMethods 全集 | `references/host-methods.md` | —— |
| preset 格式 / patch 配置 | `references/preset.md` | —— |
| 报错、对不上号 | `references/pitfalls.md` | —— |

读法(`file` 是相对技能目录的路径):

```
skill_show name=写一个插件                       # 就是本文
skill_show name=写一个插件 file=references/ts-api.md
```

## 三、生成物形状参考:TS 工具插件

下面是 `plugin_scaffold shape=tool` 生成物的形状,用来认清改哪里;
**不是手写新建的入口**——新建先调 `plugin_scaffold`(§四),再改生成物。

`plugin.json`:

```json
{
  "id": "my-helper",
  "name": "my helper",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools", "fs"] },
  "host": ["fs"]
}
```

`plugin.ts`:

```ts
import { read } from "ada:fs"

export function apply(ctx, config) {
  ctx.log("my-helper 装配完成")
  ctx.tool(
    { name: "my_read", summary: "读一个文件的前几行", readOnly: true,
      input: { type: "object", required: ["path"], properties: { path: { type: "string" } } } },
    (args) => {
      const text = read(String(args.path))
      return { status: "ok", content: text.slice(0, 2000) }
    },
  )
}
```

## 四、第一步必须:`plugin_scaffold` 生成骨架(禁止手写新建)

新建插件**第一步必须调 `plugin_scaffold`** 生成再改生成物,没有手写退路:
声明口径(尤其全栈的四处声明)已按真实插件核对,手抄最容易漏;更关键的是
落点——只有五级扫描层里的目录会被装配,手写常落错层,重启也看不到。

**禁止**在非扫描层建插件目录,包括工作区根 `plugins/<id>/`、`<工作区>/plugins/`
与任何自选路径;也禁止先手写再靠改 preset 绕进装配。五级落点:系统内置
(不能生成)/ `global` 全局 / `shared` 编排共享 / `workspace` 项目 /
`private` 机器人家目录(缺省)。项目级正确路径是 `<工作区>/.ada/plugins/<id>`,
但也要经 `plugin_scaffold level=workspace` 生成,不要自己建目录。
五级全表与冲突规则见 `references/manifest.md` §6。

四种形态 `shape`(缺省 `tool`):

| shape | 生成什么 |
|---|---|
| `tool` | 纯工具插件(`plugin.ts` 一个示例工具) |
| `fullstack` | 检查工具 + `panel.right` 面板,bus 通道预接(见 `references/fullstack.md`) |
| `ui` | 纯界面卡片(`kind:"ui"` + `caps:["ui"]`) |
| `assets` | 带大文件资产声明的工具(见 `references/manifest.md` §3) |

落点 `level`(缺省 `private`):`private` 只给当前机器人(试作/个人,默认选它)、
`global` 所有机器人共享、`shared` 编排名单共享(需编排上下文且共享开关开)、
`workspace` 跟随仓库(桌面不扫这一层,`ui`/`fullstack` 落这里面板不出现)。

- 参数:`id`(必填,小写 kebab-case,与目录同名)、`name`/`summary`、
  `tool`(缺省派生:id 的 `-` 换 `_`,fullstack 加 `_check`、其余加
  `_run`,基名已以该后缀结尾不重复加,如 `my-check`→`my_check`;
  显式给须小写 snake_case,纯 ui 忽略)。组件名派生:id 分段首字母
  大写拼接+`Panel`(`my-check`→`MyCheckPanel`,文件同名 .tsx);
  改组件名同步五处见 `references/manifest.md` §4;
  assets 形态另给 `assetName`/`assetUrl`/`assetSha256`/`assetSize`/`assetPath`,
  不给 url/sha256/size 会生成占位声明并明示下不了,启用前必须换真实值。
- 已存在目录不覆盖(没有 overwrite);某层落点在本会话不可用时工具明示
  报错并列出可选落点——照它给的落点选,不要猜路径、更不要手写到没人装配的目录。
- **不要自创参数**:参数只有 id/shape/level/name/summary/tool 与 assets
  四件套;传了不存在的参数(如 overwrite)不会生效,工具按已有参数执行
  或报错——以返回结果为准,不要假设自创参数被接受。
- 生成后自动体检清单并回报确切的 `ada check "<目录>"` 命令与下一步
  (调 plugin_activate、面板在哪看)。落点四层由宿主注入、生成即可装配,
  **不用改 preset**;`plugin_preset` 只用于把目录写进某份 preset 的场景。
- 六个工具面(参数以工具 schema 为准):

  | 工具 | 参数 | 返回/用途 |
  |---|---|---|
  | `plugin_guide` | 无 | 规范摘要(v3);与技能不一致时以它为准 |
  | `plugin_scaffold` | `id` 必填;`shape/level/name/summary/tool`;assets 另加 `assetName/assetUrl/assetSha256/assetSize/assetPath` | 生成目录+文件清单+自动体检+确切的 ada check 命令与下一步 |
  | `plugin_activate` | `dir` 或 `id`(二选一) | 动态装配/热重载;status 六态见 §六.4 操作表 |
  | `plugin_list` | `root?`(缺省 /workspace/plugins,只是查看缺省不是落点) | 已有插件清单 + 落点诊断(不在扫描层的插件会点名) |
  | `plugin_show` | `dir` 必填 | 清单内容+静态体检(目录名/入口/依赖)+落点判定 |
  | `plugin_preset` | `preset`+`action`(add/remove/enable/disable)+`id`/`dir` | 改已有 preset;拒绝把非扫描层目录写进 preset;格式见 `references/preset.md` |

## 五、生成物形状参考:UI 卡片

同 §三:这是 `plugin_scaffold shape=ui`/`fullstack` 生成物的形状参考,
新建先生成再改,不要照抄手写新建。

`plugin.json` 里加一段 `ui`,组件放 `ui/*.tsx`:

```json
{
  "id": "hello-panel",
  "name": "Hello 面板",
  "version": "0.1.0",
  "kind": "ui",
  "caps": ["ui"],
  "ui": {
    "apiVersion": 2,
    "entry": "HelloCard",
    "slots": [{ "slot": "panel.right", "component": "HelloCard", "order": 10 }],
    "capabilities": ["host.sessions.current"]
  }
}
```

`ui/HelloCard.tsx`（ada_tsx 真 TSX：default export 函数组件直接 return JSX，不是 React、没有虚拟 DOM）:

```tsx
import { Column, Text, reactive } from "mygo/ui"
import { host, useSignal } from "mygo/go"

export default function HelloCard() {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({ title: "" })
  // dispatch 异步:初始为空,数据到了再填;方法名即 ui.capabilities 声明。
  host.dispatch("host.sessions.current").then((s: any) => { state.title = s?.title || "" })
  return (
    <Column style={{ padding: 10, gap: 6, borderRadius: 8, background: theme().panel }}>
      <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>当前会话</Text>
      <Text style={{ fontSize: 12, color: theme().muted }}>{state.title}</Text>
    </Column>
  )
}
```

组件文件是标准 `.tsx`：元素/原语从 `mygo/ui` 导入，宿主面从 `mygo/go`
导入（`host.dispatch`/`onEvent`/`useSignal`/`hostEvents`），裸 import 只许
`mygo/ui`、`mygo/go`、`mygo/app` 与相对路径。`ui/ada-plugin.d.ts` 是作者面
类型声明（dispatch 方法联合类型来自 `ui.capabilities`，能力变化后
`ada pack -types` 重新生成）。旧 ada_t 模板语法（`ada:surface`、
`export const template`、`a-if`/`a-bind`、`ctx.api`）已失效，`ada check`
会报错并给迁移口径；完整规则见 `references/tsx.md`。

纯 UI 插件**不参与** agent 装配(计划期报 `ui-plugin`),只装桌面侧;
`ui.capabilities` 是桌面服务白名单,纯 `kind:"ui"` 另写 `caps:["ui"]`。
带后端的全栈插件(kind `ts` + `ui` 段)**不要**写 `caps:["ui"]`(磁盘装载
是 third-party,会让 agent 装配失败),通道配方见 `references/fullstack.md`。

## 六、接入与验证(顺序别乱)

1. 生成:`plugin_scaffold`(选 shape 与 level)生成骨架,只改生成物;禁止手写新建;
2. agent 侧验证(单目录自动拼最小 preset,不需要先写 preset)。
   **红线:不要自建 preset/replay 文件验证工具**——`--smoke` 已替代;
   `ada agent/rpc/up/serve/relay` 是宿主运维面,不是插件作者验证面。

```powershell
# 在 ada_go 目录执行(发行包里用 bin/ada.exe,参数相同)
go run ./cmd/ada check <插件目录>                                  # 清单+声明诊断+编译+最小 preset 计划/能力
go run ./cmd/ada check <插件目录> --smoke <工具名> --args '<JSON>' # 再真实装配并驱动一次工具调用
go run ./cmd/ada check <插件集合目录>                              # 逐个编译+整集计划(打包自检)
go run ./cmd/ada check --preset <preset文件>                       # 整份组合装配校验,不能冒烟
```

   输出判读(退出码 0=通过、1=失败;最后一行「结果: 通过/失败」为准):

   | 输出行 | 含义 | 怎么办 |
   |---|---|---|
   | `清单: OK(<id>)` | plugin.json 形状合法 | — |
   | `加载失败: ... unknown field "x"` + 合法字段表 | 清单拼错字段 | 照字段表改(见 manifest §3) |
   | `最小 preset: ...` | 按 inject/host 自动纳入的 seam/provider | 核对提供者是否符合预期 |
   | `计划: OK(顺序 [...])` | 依赖图可装配 | — |
   | `计划: 不可执行` + `问题: ... 需要服务 "x"` | inject.required 无提供者/拼错 | 改服务名(全集见 manifest §3.1)或改 optional 降级 |
   | `能力: OK` / caps 报错 | caps 与信任判定 | 删高于 third-party 的 caps(见 manifest §3.2) |
   | `编译: OK` | TS 编译与声明核对(host/hostMethods/ui.capabilities 对齐)通过 | 报错会逐项点名补法,照改 |
   | `警告: ...` | 不阻断:可选依赖未纳入、落点警告、冗余声明 | 落点警告必须处理(不在扫描层=看不到);其余评估后可接受 |
   | `注: 落点:无法确认...` | check 环境没注入落点信息 | 确认目录在五级扫描层内(scaffold 生成的天然在) |
   | `注: ui 为源码形态...` | 有 .tsx 无产物,已校验 ui 段与入口 | 正常;产物校验在打包/安装时做 |
   | `注: 纯 UI 插件不参与 agent 装配` | kind=ui 只校验清单/ui 段 | 正常,不是失败 |
   | `冒烟: OK(工具 x,状态 ok,...)` + `工具结果: ...` | 真实装配并调用成功 | 核对工具结果内容是否符合预期 |
   | 冒烟结果含「面板发布失败...EUNIMPLEMENTED」 | 无桌面宿主,bus 发不出去 | 预期,不是冒烟失败 |
   | 冒烟判失败、状态 `error`(退出码 1) | smoke 对 error 一律判失败 | 故意失败用例:失败行+可读文案即预期证据,单独记录不算 check 通过;happy path 须 ok。检查结论不通过走 ok+结论(见 ts-api §3) |

   - `--smoke` 用回放模型驱动一次工具调用(隔离临时工作区,写文件不
     污染当前目录);`--args` 必须是 JSON 对象。纯 UI 插件没有 agent
     工具,不能冒烟。集合目录含纯 UI/go+ui 插件时整集计划可能报
     ui-plugin 类问题——那是集合口径,单目录 check 才是作者验证面。
   - `-json` 输出字段:`ok`(总判定)/`mode`(single/collection/preset)/
     `target`/`plugins`(纳入数)/`presetEnable`+`presetReasons`(最小
     preset 与每项理由)/`planOk`/`capsOk`/`compileOk`/`notes`/
     `placement`(落点判定)。脚本判读用 `ok` + 三个 *Ok,不要解析中文行。
   - 报错对照见 `references/pitfalls.md`。
3. UI 侧校验与打包。源码形态（有 .tsx 无产物）桌面按源码装载，
   改完 `plugin_activate` + 桌面重扫即可看；`ada check` 静态核对
   作者面（旧语法/裸 import/组件文件）与 `ui.capabilities` 对齐。
   发布打包用 `ada pack`（发行包 bin/ada.exe 同参数）：

```powershell
# 在 ada_go 目录执行(发行包里用 bin/ada.exe,参数相同)
go run ./cmd/ada pack <插件目录> -types                 # format 3 产物(ui.moebc+ui.manifest.json)+回写 ui.digest+生成 d.ts
go run ./cmd/ada pack <插件目录> -key <ed25519 私钥文件> -key-id <密钥名>  # 打包并签名(plugin.sig.json format 3)
go run ./cmd/ada verify <插件目录> -keys <密钥文件> -require-signature     # 只校验不安装
```

   判读：`ada pack` 成功行 `已打包: <id>@<版本>(format 3)` + 组件表 +
   `uiDigest:`；旧语法/未声明能力/组件缺失直接报错且不产半成品。
   改了 .tsx 重新 `ada pack`，不要手改产物；未签名发布按
   third-party 计。旧 format 2 产物与旧签名已失效，须重新打包签名。
4. **调 `plugin_activate` 生效**:agent 侧在运行中的机器人进程内动态
   装配(新插件挂载、已装配热重载),工具下一轮可见;面板由桌面收到
   激活通知后自动重扫挂载(未达时手动刷新/重启也可)。时序:生成→
   改生成物→check/smoke→activate→下一轮验证。不用改 preset,只有
   写进某份 preset 时才用 `plugin_preset`;安装/发布面是打包环节,
   本地交付不用(见 `ada_go/docs/plugin-api-reference.md` §1)。

   **预期管理:全栈新插件首次激活通常先 `pending_consent`,不是
   失败。** 骨架自带三类权限面(host/hostMethods/ui.capabilities),
   无已同意基线、全是扩大,须用户同意后才装配;纯 ui/assets 骨架
   同理,只有无权限面的纯 tool 直接 `activated`。生成时就告诉
   用户这一步,不要为绕过同意删权限面(删了通道就断)。

   `status` 六态与下一步(原理见仓库 plugin-authoring.md §5.2/§5.3):

   | status | 含义 | 下一步 |
   |---|---|---|
   | `activated`/`reloaded` | 已挂载/热重载换版(状态重置) | **下一轮**验证:工具在暴露名单直接调,不在先 `tool_find` 再 `tool_exec`;本轮别假装能调;面板等桌面重扫后看 |
   | `pending_consent` | 权限面扩大未同意,未装配 | 把 `expansion` 告诉用户,桌面插件列表同意后**再调一次**;不能自批、不反复重试 |
   | `rejected` | 用户已拒绝,未装配 | 如实告知;不再次请求,权限面变化后才可重提 |
   | `pending_dependency` | required 提供者缺失,未装配未请求同意 | 按 `problems` 激活提供者或改 inject/provide,再调一次 |
   | `ui_only` | 纯 UI 已登记,无 agent 后端 | 告知面板位置;无工具可调 |

   校验类失败(落点/清单/门禁)不进状态机,直接报错照改。

## 七、硬约束(评审直接拒)

- 插件之间不 `import` 彼此的包,协作走服务或事件;
- 强制逻辑不许走事件:拒绝只能是装饰器 / guard(事件顺序不可靠、可 panic、不可审计);
- secret 不进 config、日志、事件、工具结果,按名从 `ada:secrets` 取;
- 不在 kernel / host 加业务特判,产品差异写进 preset;
- 禁止 `eval`、运行时 `node_modules` 解析、`.node`、`require`;第三方纯 JS 依赖在 `package.json` 声明后构建期打包进 artifact;
- 注释与文案用中文,标识符用英文;注释写「为什么」,不写「做了什么」。

## 八、完成定义(缺一不算完成)

- [ ] 骨架由 `plugin_scaffold` 生成、落在五级扫描层内(不在工作区根 `plugins/` 等非扫描层);
- [ ] 清单 id 与目录同名、version 是 semver、ts 有 `entry`(或 `artifact`);
- [ ] `inject.required` 里的服务在正式 preset 里确实启用(否则插件停在 pending);`host`/`hostMethods` 与源码 import/invoke 对齐(`ada check` 会核对);
- [ ] 失败/拒绝路径用例验过:单独 `--smoke` 给坏参数,smoke 对 error
      判失败(退出码 1)时「失败行+可读文案」即该用例通过证据,单独
      记录不混算(§六.2);检查结论不通过走 ok+结论,冒烟应通过;
- [ ] `ada check <目录>` 通过,有工具再 `--smoke`;UI/全栈靠
      activate+桌面重扫源码装载验证,发布打包跑 `ada pack`(+签名)
      并 `ada verify`(§六.3);
- [ ] 业务结论用 `status:"ok"` 返回,error 只给调用本身失败(检查类尤其);
- [ ] 全栈:正文 ≤4000 rune、pluginId/主题两侧逐字一致、四处声明齐;
- [ ] 已调 plugin_activate 并按六态收尾(§六.4);未验证边界如实写
      (无 format 3 打包/无真实宿主/未真机看面板,哪项没验写哪项);
- [ ] 文档(范围/配置/事件/错误码/边界):内置仓写
      `ada_go/docs/<id>.md`,扫描层外部插件写目录自带 `README.md`,
      不要自创工作区 `docs/`;
- [ ] 单插件生产代码 ≤ 800 行(.go/.ts/.tsx,不含测试/文档/清单;
      TS 同样计,guard 只自动统计内置非测试 .go,见 pitfalls §3)。
