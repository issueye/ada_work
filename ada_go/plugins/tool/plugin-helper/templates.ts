// plugin_scaffold 的骨架模板:四种形态(tool/fullstack/ui/assets)的文件内容。
//
// 为什么模板单独成文件:plugin.ts 已接近单文件行数预算,模板又是纯数据;
// 把「生成什么」与「怎么落盘/校验」(scaffold.ts、plugin.ts)分开,改骨架
// 文案时不用碰工具逻辑。fullstack 模板与 examples/fullstack-check 同源:
// 桥接测试用固定参数生成后与示例逐文件比对,改这里必须同步示例。
//
// 模板里的中文注释都标了「改这里」:骨架的价值是能直接装配跑通,
// 不是替作者把业务写完。

// 模板正文里的宿主模块名与反向方法名用拼接常量:catalog 门禁静态扫描
// 本插件源码的 ada:<ns> 导入与 invoke("方法") 调用,模板字符串里的字面量
// 会被误判为 plugin-helper 自己在用这些能力(它没有)。拼接后生成物不变。
const ADA_HOST = "ada" + ":host"
const BUS_PUBLISH = "bus" + ".publish"

export type ScaffoldShape = "tool" | "fullstack" | "ui" | "assets"

export type TemplateVars = {
  id: string
  name: string
  summary: string
  toolName: string
  component: string
  topic: string
  asset: { name: string; url: string; sha256: string; size: number; path: string }
  assetPlaceholder: boolean
}

// q 把任意文本变成安全的 TS 字符串字面量:名称/说明是用户输入,
// 直接拼进模板会让引号与换行把生成的代码打坏。
function q(s: string): string {
  return JSON.stringify(s)
}

// manifestOf 生成 plugin.json 对象。声明口径照真实插件核对:
//   - fullstack 照 bus-helper(agent 侧 host/hostMethods)+ bus-panel
//     (ui.capabilities);带 ui 段的 TS 插件从磁盘装载是 third-party,
//     不能声明要求 verified 的 caps:["ui"],所以全栈不写 caps;
//   - 纯 ui 才写 caps:["ui"](AGENTS §5.4);
//   - tool 不 import 任何 ada:* 模块,host 省略即零命名空间;
//   - assets 用 ada:fs 读资产文件,host 只开放 fs。
export function manifestOf(shape: ScaffoldShape, v: TemplateVars): Record<string, unknown> {
  const base: Record<string, unknown> = {
    id: v.id,
    name: v.name,
    version: "0.1.0",
    description: v.summary,
  }
  if (shape === "ui") {
    return {
      ...base,
      kind: "ui",
      caps: ["ui"],
      ui: uiSection(v, []),
    }
  }
  if (shape === "fullstack") {
    return {
      ...base,
      kind: "ts",
      entry: "plugin.ts",
      inject: { required: ["tools", "host"] },
      ui: uiSection(v, ["host.bus.subscribe", "host.bus.poll"]),
      host: ["host"],
      hostMethods: ["bus.publish"],
    }
  }
  if (shape === "assets") {
    return {
      ...base,
      kind: "ts",
      entry: "plugin.ts",
      inject: { required: ["tools"] },
      host: ["fs"],
      assets: [v.asset],
    }
  }
  return {
    ...base,
    kind: "ts",
    entry: "plugin.ts",
    inject: { required: ["tools"] },
  }
}

// uiSection 是 panel.right 槽位的 ui 段:右侧信息栏一张卡,order 30
// 排在内置卡之后;标题用展示名,宿主据此画卡头。
function uiSection(v: TemplateVars, capabilities: string[]): Record<string, unknown> {
  return {
    apiVersion: 2,
    dir: "ui",
    entry: v.component,
    components: [v.component],
    slots: [{ slot: "panel.right", component: v.component, order: 30, title: v.name }],
    capabilities,
  }
}

// toolPluginTS 是纯工具形态:一个回显工具,改成真正的业务即可。
export function toolPluginTS(v: TemplateVars): string {
  return `// ${v.name}:${v.summary}
//
// 纯工具插件:apply(ctx, config) 可重入、无模块级状态;注册都经 ctx,
// 卸载时由内核回收。改这里:把示例工具换成这个插件真正提供的能力。
type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

export function apply(ctx: Ctx): void {
  ctx.log(${q(v.id + " 装配完成")})
  ctx.tool(
    {
      name: ${q(v.toolName)},
      summary: ${q(v.summary)},
      input: {
        type: "object",
        properties: {
          // 改这里:换成工具真正需要的参数。
          text: { type: "string", description: "示例输入" },
        },
      },
    },
    (args: any) => {
      const text = typeof args?.text === "string" ? args.text : ""
      // 改这里:真正的处理逻辑;返回值是字符串或 {status, content, details}。
      return { status: "ok", content: ${q(v.id + ": ")} + (text === "" ? "(空输入)" : text) }
    },
  )
}
`
}

// fullstackPluginTS 是全栈形态的 agent 侧:检查类工具产出规则/结果列表,
// 经宿主 invoke 发 bus 发布方法到 topic/<id>/result,右侧面板订阅渲染。
// 发布失败(宿主没有 bus 扩展等)只降级为纯文本结果,不让工具本身失败:
// 面板是展示层,检查结论才是工具的本职。
export function fullstackPluginTS(v: TemplateVars): string {
  return `// ${v.name}:${v.summary}
//
// 全栈插件的 agent 侧:工具产出检查结果列表,经消息总线发给右侧面板
// (ui/${v.component}.tsx)渲染。通道约定:
//   - 主题 ${v.topic}(topic/<插件 id>/* 是自定义公共主题);
//   - 正文是 JSON:{title, items:[{label, status, detail}]},
//     status 取 ok/warn/error,面板按它上色与计数;
//   - 清单里 host:["host"] + hostMethods:["bus.publish"] 是这条通道的
//     授权声明,少写任何一个 invoke 都会被拒。
import { invoke } from "${ADA_HOST}"

const TOPIC = ${q(v.topic)}

type Item = { label: string; status: "ok" | "warn" | "error"; detail: string }
type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

// runChecks 是检查本体。改这里:换成真正的检查规则,逐项给出结论;
// 不要在这里碰面板——产出列表就是全部职责,发布由工具处理器统一做。
function runChecks(target: string): Item[] {
  return [
    { label: "示例规则一", status: "ok", detail: target === "" ? "未指定目标,按默认范围检查" : "目标 " + target + " 正常" },
    { label: "示例规则二", status: "warn", detail: "这是一条示例警告,改 runChecks 后消失" },
  ]
}

export function apply(ctx: Ctx): void {
  ctx.log(${q(v.id + " 装配完成")})
  ctx.tool(
    {
      name: ${q(v.toolName)},
      summary: ${q(v.summary + ";结果同时发到右侧面板")},
      input: {
        type: "object",
        properties: {
          // 改这里:换成检查真正需要的参数。
          target: { type: "string", description: "检查目标;留空按默认范围" },
        },
      },
    },
    (args: any) => {
      const target = typeof args?.target === "string" ? args.target.trim() : ""
      const items = runChecks(target)
      const lines = items.map((i) => "- [" + i.status + "] " + i.label + ": " + i.detail)
      let note = "已发到右侧面板(" + TOPIC + ")。"
      try {
        invoke("${BUS_PUBLISH}", {
          topic: TOPIC,
          text: JSON.stringify({ title: ${q(v.name)}, items }),
          attrs: { plugin: ${q(v.id)} },
        })
      } catch (err) {
        // 宿主没有 bus 扩展或面板未装载时走到这里:结论照常返回给模型。
        note = "面板发布失败(不影响检查结论): " + (err instanceof Error ? err.message : String(err))
      }
      return { status: "ok", content: lines.join("\\n") + "\\n" + note, details: { items } }
    },
  )
}
`
}

// fullstackPanelTSX 是全栈形态的桌面侧:订阅 topic/<id>/#,宿主推
// plugin.<id>.bus.event 后用 host.dispatch("host.bus.poll") 拉正文
// 渲染。清单 ui.capabilities 里的 host.bus.subscribe / host.bus.poll
// 就是这两步的授权声明;方法名即能力名,未声明会被宿主拒绝。
export function fullstackPanelTSX(v: TemplateVars): string {
  return `import { Column, For, Row, Show, Text, reactive } from "mygo/ui"
import { host, onEvent, useSignal } from "mygo/go"

// ${v.name}的右侧面板:订阅 agent 侧工具发布的检查结果并渲染成列表。
// 订阅归本插件所有(pluginId 固定写插件 id),不随面板显隐取消;
// 宿主只推「有新消息」(plugin.${v.id}.bus.event),正文由
// host.bus.poll 拉取。dispatch 是异步的:初始为空,数据到了再填。
export default function ${v.component}() {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({ title: ${q(v.name)}, items: [] as any[], raw: "", seen: false })

  function applyMessage(m: any) {
    state.seen = true
    try {
      const body = JSON.parse(m.text || "{}")
      state.title = body.title || ${q(v.name)}
      state.items = Array.isArray(body.items) ? body.items : []
      state.raw = ""
    } catch (e) {
      // 不是约定 JSON 时原样展示,不吞消息。
      state.items = []
      state.raw = String(m.text || "")
    }
  }

  async function poll() {
    try {
      const d = await host.dispatch("host.bus.poll", { pluginId: ${q(v.id)}, limit: 20 })
      const msgs = (d && d.messages) || []
      if (msgs.length > 0) applyMessage(msgs[msgs.length - 1])
    } catch (e) {
      console.log("读取检查结果失败: " + String(e))
    }
  }

  host
    .dispatch("host.bus.subscribe", { pluginId: ${q(v.id)}, topic: ${q("topic/" + v.id + "/#")} })
    .catch((e: any) => console.log("订阅检查结果失败: " + String(e)))
  onEvent("plugin.${v.id}.bus.event", () => { void poll() })
  void poll()

  // 改这里:状态文案与配色;status 约定 ok/warn/error。
  function statusText(s: string) {
    return s === "ok" ? "通过" : s === "warn" ? "警告" : s === "error" ? "失败" : String(s || "")
  }
  function summaryText() {
    if (!state.seen) return "还没有结果:让机器人跑一次 ${v.toolName}。"
    let ok = 0
    for (let i = 0; i < state.items.length; i++) if (state.items[i].status === "ok") ok++
    return state.items.length + " 项 · 通过 " + ok
  }

  return (
    <Column style={{ padding: 10, gap: 6, borderRadius: 8, background: theme().panel }}>
      <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>{state.title}</Text>
      <Text style={{ fontSize: 12, color: theme().tertiary }}>{summaryText()}</Text>
      <Show when={state.items.length > 0}>
        <Column style={{ gap: 4 }}>
          <For each={state.items} key={(i: any) => i.label}>
            {(i: any) => (
              <Column style={{ gap: 2 }}>
                <Row style={{ gap: 6, alignItems: "center" }}>
                  <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>{statusText(i.status)}</Text>
                  <Text style={{ fontSize: 12, color: theme().muted }}>{i.label}</Text>
                </Row>
                <Text style={{ fontSize: 12, color: theme().tertiary }}>{i.detail}</Text>
              </Column>
            )}
          </For>
        </Column>
      </Show>
      <Show when={state.raw !== ""}>
        <Text style={{ fontSize: 12, color: theme().muted }}>{state.raw}</Text>
      </Show>
    </Column>
  )
}
`
}

// uiPanelTSX 是纯 UI 形态:右侧信息栏一张卡,不调任何宿主服务
// (ui.capabilities 为空);需要宿主数据时先在清单里声明对应能力。
export function uiPanelTSX(v: TemplateVars): string {
  return `import { Button, Column, Text, reactive } from "mygo/ui"
import { useSignal } from "mygo/go"

// ${v.name}:纯界面插件,没有 agent 后端。改这里:卡片内容与交互;
// 要读宿主数据(如会话列表),先在 plugin.json 的 ui.capabilities
// 声明 "host.<服务>.<方法>",再从 "mygo/go" 导入 host 用
// await host.dispatch("host.<服务>.<方法>", {...}) 调用。
export default function ${v.component}() {
  const [themeRaw] = useSignal("theme")
  const theme = () => JSON.parse(themeRaw() || "{}")
  const state = reactive({ count: 0 })
  function bump() { state.count++ }
  return (
    <Column style={{ padding: 10, gap: 6, borderRadius: 8, background: theme().panel }}>
      <Text style={{ fontSize: 12, fontWeight: 600, color: theme().fg }}>${v.name}</Text>
      <Text style={{ fontSize: 12, color: theme().tertiary }}>${v.summary}</Text>
      <Text style={{ fontSize: 12, color: theme().muted }}>已点 {state.count} 次</Text>
      <Button onClick={bump}>点我</Button>
    </Column>
  )
}
`
}

// typesDTS 是 ui/ada-plugin.d.ts:作者面类型声明的骨架版(元素 props
// 全集与能力联合类型以 ada pack -types 生成为准,能力声明变化后重跑
// 覆盖本文件)。dispatch 方法联合类型来自清单 ui.capabilities。
export function typesDTS(v: TemplateVars, capabilities: string[]): string {
  const method = capabilities.length > 0 ? capabilities.map((c) => JSON.stringify(c)).join(" | ") : "string"
  return `// ${v.name} 的作者面类型声明(骨架版):全集用 ada pack -types 重新生成覆盖。
// 前端插件作者面(ada_tsx,ui.apiVersion 2):元素/原语在 mygo/ui,
// 宿主调用在 mygo/go(host.dispatch 异步,方法名即 ui.capabilities)。
declare module "mygo/ui" {
  export type Signal<T> = [() => T, (v: T | ((prev: T) => T)) => void];
  export type Style = Record<string, string | number | undefined>;
  export function createSignal<T>(initial: T): Signal<T>;
  export function createMemo<T>(fn: () => T): () => T;
  export function createEffect(fn: () => void): void;
  export function onCleanup(fn: () => void): void;
  export function onMount(fn: () => void): void;
  export function onUnmount(fn: () => void): void;
  /** 对象响应式:属性读写自动跟踪;数组不包装,须整体重赋值。 */
  export function reactive<T extends object>(initial: T): T;
  export function Show(props: { when: any; fallback?: any; children?: any }): any;
  export function For<T>(props: {
    each: readonly T[] | undefined | null;
    key?: (item: T, index: number) => string | number;
    fallback?: any;
    children: (item: T, index: () => number) => any;
  }): any;
  export interface CommonProps {
    style?: Style;
    onClick?: (e: any) => void;
    tooltip?: string;
    disabled?: boolean;
    children?: any;
    [key: string]: any;
  }
  export function Column(props: CommonProps): any;
  export function Row(props: CommonProps): any;
  export function Box(props: CommonProps): any;
  export function ScrollView(props: CommonProps & { followEnd?: boolean; scrollKey?: string }): any;
  export function Text(props: CommonProps): any;
  export function Button(props: CommonProps & { label?: string }): any;
  export function PrimaryButton(props: CommonProps & { label?: string }): any;
  export function Icon(props: CommonProps & { name: string; size?: number; color?: string }): any;
  export function Image(props: CommonProps & { src: string; fit?: string }): any;
  export function Divider(props: CommonProps): any;
  export function Spacer(props: CommonProps): any;
  export function TextInput(props: CommonProps & { value?: string; placeholder?: string; onChange?: (v: string) => void; onSubmit?: (v: string) => void }): any;
  export function Checkbox(props: CommonProps & { checked?: boolean; label?: string; onChange?: (v: boolean) => void }): any;
  export function Segmented(props: CommonProps & { options: string[]; value?: string; onChange?: (v: string) => void }): any;
  export function Markdown(props: CommonProps & { text: string }): any;
  export function toast(message: string): void;
  export function announce(message: string): void;
}
declare module "mygo/go" {
  import type { Signal } from "mygo/ui";
  /** 本插件 ui.capabilities 声明的宿主方法。 */
  export type HostMethod = ${method};
  export const host: {
    dispatch(method: HostMethod, ...args: any[]): Promise<any>;
  };
  export const hostEvents: { emit(event: string, payload?: any): void };
  export function onEvent(event: string, handler: (payload: any) => void): () => void;
  export function useSignal(name: "theme"): Signal<string>;
  export function useSignal<T = any>(name: string): Signal<T>;
}
`
}

// assetsPluginTS 是 assets 形态:清单声明大文件资产(安装后按声明下载,
// 哈希/大小进同意与摘要),工具报告资产是否就绪。资产本体落点是插件
// 目录内相对路径;运行时读它要宿主给出的绝对路径(config.assetPath),
// 骨架不猜路径——没配置就明说。
export function assetsPluginTS(v: TemplateVars): string {
  return `// ${v.name}:${v.summary}
//
// assets 插件:大文件不进插件包,清单 assets 声明下载来源/哈希/大小/
// 落点(${v.asset.path}),安装后由宿主下载校验。改这里:把
// plugin.json 里 assets 的 url/sha256/size 换成真实资产(占位值下不了),
// 再把工具换成真正使用资产的逻辑。
import { read } from "ada:fs"

const ASSET_NAME = ${q(v.asset.name)}
const ASSET_PATH = ${q(v.asset.path)}

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

export function apply(ctx: Ctx, cfg?: Record<string, unknown>): void {
  ctx.log(${q(v.id + " 装配完成")})
  const assetPath = typeof cfg?.assetPath === "string" ? cfg.assetPath : ""
  ctx.tool(
    {
      name: ${q(v.toolName)},
      summary: ${q(v.summary)},
      input: { type: "object", properties: {} },
    },
    () => {
      if (assetPath === "") {
        return {
          status: "error",
          content: "资产 " + ASSET_NAME + " 的运行时路径未配置:它声明落到插件目录内 " + ASSET_PATH +
            ",请在 preset 的 config 里给 assetPath(宿主下载后的绝对路径),骨架不猜路径。",
        }
      }
      try {
        const body = read(assetPath)
        // 改这里:真正使用资产内容;这里只报告大小证明读得到。
        return { status: "ok", content: "资产 " + ASSET_NAME + " 就绪(" + body.length + " 字符)。" }
      } catch (err) {
        return { status: "error", content: "资产 " + ASSET_NAME + " 读不到(" + assetPath + "): " +
          (err instanceof Error ? err.message : String(err)) + "。可能还没下载完成或路径不对。" }
      }
    },
  )
}
`
}

// readmeOf 生成 README:下一步按形态写清怎么激活、面板在哪看。
// dir 是生成落点的绝对路径,ada check 命令照抄即可。
export function readmeOf(shape: ScaffoldShape, v: TemplateVars, dir: string, levelLabel: string): string {
  const lines = [
    "# " + v.id,
    "",
    v.name + ":" + v.summary,
    "",
    "由 `plugin_scaffold`(形态 " + shape + ",落点 " + levelLabel + ")生成。改哪里看各文件里的中文注释。",
    "",
    "## 下一步",
    "",
  ]
  if (shape === "tool" || shape === "assets") {
    lines.push(
      "1. 校验:`ada check \"" + dir + "\"`(清单 + 编译 + 能力);",
      "2. 调 `plugin_activate(dir=\"" + dir + "\")` 动态装配——运行中的机器人进程内挂载,不用重启;权限面扩大时先等用户在桌面插件列表同意再调一次;",
      "3. 下一轮对话让机器人用 tool_find/tool_exec 调用 `" + v.toolName + "` 验证。",
    )
  } else if (shape === "fullstack") {
    lines.push(
      "1. 校验:`ada check \"" + dir + "\"`(清单 + 编译 + 能力);",
      "2. 调 `plugin_activate(dir=\"" + dir + "\")` 动态装配 agent 侧工具(权限面需用户同意时先等桌面插件列表同意再调一次);右侧面板由桌面收到激活通知后自动重扫装载;",
      "3. 面板在对话区右侧信息栏(`panel.right`),标题「" + v.name + "」;",
      "4. 让机器人调用 `" + v.toolName + "`,结果列表应出现在面板里(主题 `" + v.topic + "`)。",
    )
  } else {
    lines.push(
      "1. 校验:`ada check \"" + dir + "\"`(清单 + 编译 + 能力);",
      "2. 调 `plugin_activate(dir=\"" + dir + "\")` 登记——纯 UI 插件不进 agent 装配,桌面收到激活通知后自动重扫装载;",
      "3. 卡片在对话区右侧信息栏(`panel.right`),标题「" + v.name + "」。",
    )
  }
  if (shape === "assets") {
    lines.push(
      "",
      "## 资产声明",
      "",
      v.assetPlaceholder
        ? "`plugin.json` 的 assets 还是占位值(example.com + 全零哈希),**下不了**:换成真实 url/sha256/size 后再安装/启用。"
        : "assets 已按传入参数声明;安装时宿主会下载并校验哈希,落到 `" + v.asset.path + "`。",
      "运行时读资产要在 preset 的 config 里给 `assetPath`(下载后的绝对路径)。",
    )
  }
  lines.push(
    "",
    "## 约定",
    "",
    "- 注释用中文,标识符用英文;一个插件只做一件事;",
    "- 跨插件协作走服务或事件,不 import 别的插件包;",
    "- secret 不进 config/日志,按名字走 `ada:secrets`。",
    "",
  )
  return lines.join("\n")
}
