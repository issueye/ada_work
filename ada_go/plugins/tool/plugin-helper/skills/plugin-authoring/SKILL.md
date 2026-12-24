---
name: 写一个插件
description: 从零写一个 ada 插件:先定归属再写代码;TS 工具插件、UI 组件插件、全栈插件的清单字段、API 与验证命令。开始写插件前先读这一份。
version: 1.0.0
---

# 写一个插件

一个插件 = **一个目录 + 一份 `plugin.json`**。目录名就是插件 id(kebab-case)。
决定它长什么样的只有三件事:**归属**(哪一类插件)、**kind**(串在哪儿)、**注入**(依赖哪些服务)。

## 零、先直接交付(避免调查空转)

- **规范和一份参考足够开始。** 常规插件不需要逆查 `ada_chat`/`ada_t` 宿主源码、包内编译后的 `.module.js`/`.plan.json` 或历史会话日志；用户的位置/交互描述不精确时，从下表的现成槽位或接口里选最接近的一个，写完在交付里说明边界，不要为“更完美的位置”反复推演。
- **先落盘，再验证，再收尾。** 常见 UI 插件读本技能 → `references/ui-plugin.md` → 有语法缺口才读 `references/tsx.md` → 写 `plugin.json` 与 `ui/<Entry>.tsx` → `adat plugin build -write` + `verify` → 交付。目标是前几个工具步骤内写出文件，不把整仓扫描、编译产物阅读或重复 `plan_show`/`git status` 当作进度。
- **查文件优先用 `read_file`/`list_dir`/`search_files`。** `run_shell` 只用于构建、校验、测试或真正需要程序执行的步骤，不用 `Get-ChildItem`/`Get-Content`/`Select-String` 代替文件工具；PowerShell 输出中文乱码通常是控制台编码，不代表文件损坏。
- **只修真实失败。** `adat render` 在 headless 环境没有宿主服务，`host.*` 调用出现“服务未注册”或错误树是预期，不是插件 setup 的 bug；以 `plugin build -write`、`plugin verify` 和宿主重装为准，不因此追读宿主主题/服务实现。
- **部署边界如实说明。** UI 插件在桌面宿主启动时装载（或在插件列表点【启用】触发重装）；不要杀掉承载当前会话的 `ada_chat.exe`，也不要翻进程树/日志来确认部署。把可装载的目录与校验结果交付，并明确告知用户重启桌面或点启用即可；只有任务明确要求时才修改/重编宿主。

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
| 全栈(后端 + 界面,一份清单) | `references/ui-plugin.md` | `references/ts-api.md`、`references/manifest.md` |
| 清单字段、种类、校验与生成 | `references/manifest.md` | —— |
| 报错、对不上号 | `references/pitfalls.md` | —— |

读法(`file` 是相对技能目录的路径):

```
skill_show name=写一个插件                       # 就是本文
skill_show name=写一个插件 file=references/ts-api.md
```

## 三、最小可跑:TS 工具插件

`plugin.json`:

```json
{
  "id": "my-helper",
  "name": "my helper",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts",
  "inject": { "required": ["tools"] }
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

帮手的三个工具可以直接用:`plugin_scaffold`(生成骨架)、`plugin_preset`(写进 preset)、
`plugin_show`(体检清单:目录名、入口、依赖)。

## 四、最小可跑:UI 卡片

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

UI 插件**不参与** agent 装配(计划期报 `ui-plugin`),只装进桌面安装根;
`ui.capabilities` 是桌面服务白名单,`caps` 里必须另写 `"ui"`。

## 五、接入与验证(顺序别乱)

1. 生成/写盘:`plugin_scaffold` 或手写 `plugin.json` + 源码;
2. 写进 preset(`plugin_preset`):**装配只发生在进程启动时**,运行中的进程不会热加载;
3. agent 侧验证:

```powershell
go run ./cmd/ada plan --preset <preset>     # 清单与装配顺序
go run ./cmd/ada check <插件目录>            # 清单 + 编译 + 能力
go run ./cmd/ada inspect --preset <preset>  # fiber / 服务 / effect / 装饰器链
```

4. UI 侧编译与校验(产物与摘要必须一起写回)。下面的命令在 `ada_t` 模块目录执行，`<插件目录>` 是相对 `ada_t` 的路径（例如仓库内 `../ada_go/plugins/ui/hello-panel`，已部署副本 `../dist/<包>/data/plugins/hello-panel`）:

```powershell
go run ./cmd/adat lint <插件目录>/ui -entry <入口组件>   # 只有编译诊断,不落盘
go run ./cmd/adat plugin build <插件目录> -write        # 预编译产物与 ui.digest 一起写回清单
go run ./cmd/adat plugin verify <插件目录>/ui
```

5. **重启对应进程才生效**：agent 侧重启机器人进程，UI 侧重启桌面宿主（或由用户在插件列表启用）。校验全部通过即完成交付，不要求也不尝试由机器人重启当前宿主。

## 六、硬约束(评审直接拒)

- 插件之间不 `import` 彼此的包,协作走服务或事件;
- 强制逻辑不许走事件:拒绝只能是装饰器 / guard(事件顺序不可靠、可 panic、不可审计);
- secret 不进 config、日志、事件、工具结果,按名从 `ada:secrets` 取;
- 不在 kernel / host 加业务特判,产品差异写进 preset;
- 禁止 `eval`、运行时 `node_modules` 解析、`.node`、`require`;第三方纯 JS 依赖在 `package.json` 声明后构建期打包进 artifact;
- 注释与文案用中文,标识符用英文;注释写「为什么」,不写「做了什么」。

## 七、写完自检(缺一不算完成)

- [ ] 清单 id 与目录同名、version 是 semver、ts 有 `entry`(或 `artifact`);
- [ ] `inject.required` 里的服务在 preset 里确实启用(否则插件停在 pending);
- [ ] 有失败/拒绝路径的用例(不只是 happy path);
- [ ] `go run ./cmd/ada check <目录>` 通过;UI 插件另跑 `adat plugin build -write` + `verify`;
- [ ] 文档:`docs/<插件>.md` 写清范围、配置、事件、错误码、已知边界;
- [ ] 单插件代码 ≤ 800 行(超了要写 ADR,见 `ada_go/AGENTS.md` §5.3)。
