---
name: 写一个插件
description: 从零写一个 ada 插件:先定归属再写代码;TS 工具插件、UI 组件插件、全栈插件的清单字段、API 与验证命令。开始写插件前先读这一份。
version: 1.0.0
---

# 写一个插件

一个插件 = **一个目录 + 一份 `plugin.json`**。目录名就是插件 id(kebab-case)。
决定它长什么样的只有三件事:**归属**(哪一类插件)、**kind**(串在哪儿)、**注入**(依赖哪些服务)。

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

4. UI 侧编译与校验(产物与摘要必须一起写回):

```powershell
go run ../ada_t/cmd/adat plugin build <插件目录> -write
go run ../ada_t/cmd/adat plugin verify <插件目录>/ui
go run ../ada_t/cmd/adat lint <插件目录>     # 只有编译诊断,不落盘
```

5. **重启机器人进程**(或桌面进程),新插件才生效。

## 六、硬约束(评审直接拒)

- 插件之间不 `import` 彼此的包,协作走服务或事件;
- 强制逻辑不许走事件:拒绝只能是装饰器 / guard(事件顺序不可靠、可 panic、不可审计);
- secret 不进 config、日志、事件、工具结果,按名从 `ada:secrets` 取;
- 不在 kernel / host 加业务特判,产品差异写进 preset;
- 禁止 `eval`、npm 包、`node_modules`、`.node`、`require`;
- 注释与文案用中文,标识符用英文;注释写「为什么」,不写「做了什么」。

## 七、写完自检(缺一不算完成)

- [ ] 清单 id 与目录同名、version 是 semver、ts 有 `entry`(或 `artifact`);
- [ ] `inject.required` 里的服务在 preset 里确实启用(否则插件停在 pending);
- [ ] 有失败/拒绝路径的用例(不只是 happy path);
- [ ] `go run ./cmd/ada check <目录>` 通过;UI 插件另跑 `adat plugin build -write` + `verify`;
- [ ] 文档:`docs/<插件>.md` 写清范围、配置、事件、错误码、已知边界;
- [ ] 单插件代码 ≤ 800 行(超了要写 ADR,见 `ada_go/AGENTS.md` §5.3)。
