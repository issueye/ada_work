---
name: 写一个插件
description: 创建插件/做个插件/新建插件/加个面板/加个工具/给机器人加功能时必读:第一步必须调 plugin_scaffold 生成骨架(选形态与等级落点),禁止手写目录新建;TS 工具、UI 组件、全栈插件的清单字段、API 与验证命令。
version: 2.0.0
---

# 写一个插件

> **插件创作规范 v3。** 若本技能与 `plugin_scaffold` / `plugin_guide` 工具摘要的
> 说法不一致,以工具为准(工具随宿主更新,旧会话里加载的技能可能是旧版);
> 发现不一致时建议用户新开会话再创作,不要按旧口径继续。

**新建插件的第一步必须是 `plugin_scaffold`**(§四):选形态 `shape` 与等级
落点 `level` 生成骨架,然后只改生成物。禁止手写目录、`plugin.json` 或源码
来新建插件——手写最容易漏声明,且常落到没人扫描的目录,重启也看不到。

一个插件 = **一个目录 + 一份 `plugin.json`**。目录名就是插件 id(kebab-case)。
决定它长什么样的只有三件事:**归属**(哪一类插件)、**kind**(串在哪儿)、**注入**(依赖哪些服务)。

## 零、先直接交付(避免调查空转)

- **规范和一份参考足够开始。** 常规插件不需要逆查 `ada_chat`/`ada_t` 宿主源码、包内编译后的 `.module.js`/`.plan.json` 或历史会话日志；用户的位置/交互描述不精确时，从下表的现成槽位或接口里选最接近的一个，写完在交付里说明边界，不要为“更完美的位置”反复推演。
- **先生成，再改生成物，再验证。** 常见 UI 插件读本技能 → `references/ui-plugin.md` → 有语法缺口才读 `references/tsx.md` → `plugin_scaffold shape=ui`(或 `fullstack`)生成 → 改生成物里的 `ui/<Entry>.tsx` 与清单 → `adat plugin build -write` + `verify` → 交付。目标是前几个工具步骤内写出文件，不把整仓扫描、编译产物阅读或重复 `plan_show`/`git status` 当作进度。
- **查文件先分工,再动手。** 在会话工作区内找定义、相关实现、调用点,先用 `search_code`(代码索引,语义/符号检索);找确切字符串、或查工作区外的路径,用 `search_files`;读已知文件用 `read_file`,看目录用 `list_dir`。`search_code` **只覆盖会话工作区**:宿主源码等工作区外目录查不到,查不到不等于不存在,不要据此下结论,也不要为摸宿主源码反复扫仓——常规插件读本技能与一份参考就够。索引不可用时它会明确报错,届时回退 `search_files`,不要反复重试索引。`run_shell` 只用于构建、校验、测试或真正需要程序执行的步骤，不用 `Get-ChildItem`/`Get-Content`/`Select-String` 代替文件工具；PowerShell 输出中文乱码通常是控制台编码，不代表文件损坏。
- **只修真实失败。** `adat render` 在 headless 环境没有宿主服务，`host.*` 调用出现“服务未注册”或错误树是预期，不是插件 setup 的 bug；以 `plugin build -write`、`plugin verify` 和宿主重装为准，不因此追读宿主主题/服务实现。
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

3. **哪一侧跑?** agent 侧(`ada_go` 装配,`kind=ts|go`)还是桌面侧(`ada_chat` 装载,`kind=ui` 或带 `ui` 段)。
   两侧都要就是全栈插件:一份清单,两段代码。

## 二、动笔前读哪一份

按你要写的东西挑,**一次只读一份**:

| 你要写的 | 先读 | 需要时再读 |
|---|---|---|
| TS 工具插件(给模型加工具) | `references/ts-api.md` | `references/manifest.md` → `references/examples.md` |
| UI 组件(往桌面界面里放一块) | `references/ui-plugin.md` | `references/tsx.md` → `references/examples.md` |
| 全栈(后端 + 界面,一份清单) | `references/fullstack.md` | `references/ui-plugin.md`、`references/manifest.md` |
| 清单字段、种类、校验与生成 | `references/manifest.md` | —— |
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
  `tool`(工具名,缺省由 id 派生:fullstack 为 `<id>_check`,其余 `<id>_run`);
  assets 形态另给 `assetName`/`assetUrl`/`assetSha256`/`assetSize`/`assetPath`,
  不给 url/sha256/size 会生成占位声明并明示下不了,启用前必须换真实值。
- 已存在目录不覆盖(没有 overwrite);某层落点在本会话不可用时工具明示
  报错并列出可选落点——照它给的落点选,不要猜路径、更不要手写到没人装配的目录。
- 生成后自动体检清单并回报确切的 `ada check "<目录>"` 命令与下一步
  (调 plugin_activate、面板在哪看)。落点四层由宿主注入、生成即可装配,
  **不用改 preset**;`plugin_preset` 只用于把目录写进某份 preset 的场景。
- `plugin_show` 体检已有清单(目录名、入口、依赖),`plugin_list` 列已有插件。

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
    "apiVersion": 1,
    "entry": "HelloCard",
    "slots": [{ "slot": "panel.right", "component": "HelloCard", "order": 10 }],
    "capabilities": ["host.sessions.current"]
  }
}
```

`ui/HelloCard.tsx`（受限 TSX 路线 A：静态 JSX 外观 + setup，不是 React；旧 `.aui` 已移除）:

```tsx
import { reactive } from "ada:surface"

export default {
  name: "HelloCard",
  setup(props, ctx) {
    const theme = ctx.theme()
    const state = reactive({ title: ctx.api.call("host", "sessions.current").title || "" })
    return { theme, state }
  },
}

export const template = (
  <Column fill padding="10" gap="6" radius="8" background={theme.panel}>
    <Text font-size="12" font-weight="600" color={theme.fg}>当前会话</Text>
    <Text font-size="12" color={theme.muted}>{state.title}</Text>
  </Column>
)
```

组件文件是标准 `.tsx`，`export const template = (JSX)` 静态降级到 RenderPlan，其余 TS 是 setup；
可选导出 `style`（模板字符串，class 令牌）与 `i18n`（JSON 对象字面量）。只写真实控件词表/属性，
表达式用 `{…}` 绑定；完整规则见 `references/tsx.md`。

纯 UI 插件**不参与** agent 装配(计划期报 `ui-plugin`),只装桌面侧;
`ui.capabilities` 是桌面服务白名单,纯 `kind:"ui"` 另写 `caps:["ui"]`。
带后端的全栈插件(kind `ts` + `ui` 段)**不要**写 `caps:["ui"]`(磁盘装载
是 third-party,会让 agent 装配失败),通道配方见 `references/fullstack.md`。

## 六、接入与验证(顺序别乱)

1. 生成:`plugin_scaffold`(选 shape 与 level)生成骨架,只改生成物;禁止手写新建;
2. agent 侧验证(单目录自动拼最小 preset,不需要先写 preset):

```powershell
go run ./cmd/ada check <插件目录>                                  # 清单 + 声明诊断 + 编译 + 最小 preset 计划/能力
go run ./cmd/ada check <插件目录> --smoke <工具名> --args '<JSON>' # 再真实装配并驱动一次工具调用
```

   - 单目录模式按清单 `inject`/`host` 自动纳入必需 seam/provider 与
     `host-modules`,并静态核对声明与源码:`host` 漏声明、`hostMethods`
     漏覆盖、`ui.capabilities` 漏声明、caps 与信任不符,都在这里点名
     给出补法——先修这些,不要等真机撞 `EDENIED`。
   - `--smoke` 用回放模型驱动一次工具调用(隔离临时工作区,写文件不
     污染当前目录);`--args` 必须是 JSON 对象。冒烟没有桌面宿主,全栈
     工具的 bus 发布会失败并在结果里注明,那是预期、不是冒烟失败。
     纯 UI 插件没有 agent 工具,不能冒烟。
   - 集合目录 `ada check <集合目录>` 是逐个编译 + 整集计划(打包自检);
     `--preset <文件>` 校验整份产品组合能不能装配,不拼最小集、不能冒烟。
   - 报错对照(计划不可执行、字段非法、`EDENIED`、缺服务)见
     `references/pitfalls.md`。
3. UI 侧编译与校验(产物与摘要必须一起写回)。下面的命令在 `ada_t` 模块目录执行，`<插件目录>` 是相对 `ada_t` 的路径（例如仓库内 `../ada_go/plugins/ui/hello-panel`，已部署副本 `../dist/<包>/data/plugins/hello-panel`）:

```powershell
go run ./cmd/adat lint <插件目录>/ui -entry <入口组件>   # 只有编译诊断,不落盘
go run ./cmd/adat plugin build <插件目录> -write        # 预编译产物与 ui.digest 一起写回清单
go run ./cmd/adat plugin verify <插件目录>/ui
```

4. **调 `plugin_activate` 生效**：agent 侧在运行中的机器人进程内动态装配（新插件挂载、已装配热重载），工具下一轮对话可见；UI/全栈面板由桌面收到激活通知后自动重扫挂载（通知未达时用户在插件列表手动刷新/启用或重启桌面也可）。权限面扩大返回 pending_consent 时等用户在桌面插件列表同意后再调一次，下一轮验证工具/面板。落点四层生成即可装配,不用改 preset,只有把插件写进某份 preset 时才用 `plugin_preset`。

## 七、硬约束(评审直接拒)

- 插件之间不 `import` 彼此的包,协作走服务或事件;
- 强制逻辑不许走事件:拒绝只能是装饰器 / guard(事件顺序不可靠、可 panic、不可审计);
- secret 不进 config、日志、事件、工具结果,按名从 `ada:secrets` 取;
- 不在 kernel / host 加业务特判,产品差异写进 preset;
- 禁止 `eval`、运行时 `node_modules` 解析、`.node`、`require`;第三方纯 JS 依赖在 `package.json` 声明后构建期打包进 artifact;
- 注释与文案用中文,标识符用英文;注释写「为什么」,不写「做了什么」。

## 八、写完自检(缺一不算完成)

- [ ] 骨架由 `plugin_scaffold` 生成、落在五级扫描层内(不在工作区根 `plugins/` 等非扫描层);
- [ ] 清单 id 与目录同名、version 是 semver、ts 有 `entry`(或 `artifact`);
- [ ] `inject.required` 里的服务在正式 preset 里确实启用(否则插件停在 pending);`host`/`hostMethods` 与源码 import/invoke 对齐(`ada check` 会核对);
- [ ] 有失败/拒绝路径的用例(不只是 happy path);
- [ ] `go run ./cmd/ada check <目录>` 通过,有工具的再跑 `--smoke <工具> --args '<JSON>'`;UI 插件另跑 `adat plugin build -write` + `verify`;
- [ ] 文档:`docs/<插件>.md` 写清范围、配置、事件、错误码、已知边界;
- [ ] 单插件代码 ≤ 800 行(超了要写 ADR,见 `ada_go/AGENTS.md` §5.3)。
