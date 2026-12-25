// plugin_activate 工具:把扫描层里的插件在运行中的机器人进程内
// 动态装配(新插件挂载、已装配插件热重载),工具下一轮对话可见,
// 不用重启进程。独立成文件的原因:与 plugin_preset(改 preset
// 数据)语义不同——这是运行时动作;且 plugin.ts 已接近行数上限。
//
// 通道:经 ada:host invoke 调 plugin.activate,宿主在机器人进程
// 内拦截执行(装配状态在那里),不转发桌面。清单里 host 含
// "host"、hostMethods 声明 plugin.activate 是这条通道的授权;
// inject 只声明 optional host——没有 seam-host 的 preset 里
// 本插件其余工具照常可用,激活时明示不可用。所以这里不静态
// import ada:host(模块缺席会让整个插件装配失败,同
// skill-helper 的 skill.touch 先例),走 __adaHost.dispatch 直调。

import { ScaffoldDirs } from "./scaffold.ts"

type ToolSpec = {
  name: string
  summary?: string
  input?: Record<string, unknown>
  readOnly?: boolean
  timeoutMs?: number
}
type ToolResult = {
  status?: "ok" | "denied" | "error" | "timeout"
  content?: string
  details?: unknown
}
type Ctx = {
  tool: (spec: ToolSpec, handler: (args: any) => ToolResult) => void
}

type ActivateResult = {
  status?: string
  pluginId?: string
  version?: string
  dir?: string
  scope?: string
  generation?: number
  expansion?: string[]
  consentPath?: string
  problems?: string[]
  warnings?: string[]
  message?: string
}

// resolveActivateDir 把工具参数解析成宿主绝对路径:
// - 宿主绝对路径(Windows 盘符或 POSIX)原样;
// - /workspace 虚拟路径按项目层落点反推工作区根换算;
// - 相对路径挂到 /workspace 再换算;
// - 只给 id 时返回空 dir,由宿主在扫描层里找(多层同名会报错)。
export function resolveActivateDir(
  args: any,
  dirs: ScaffoldDirs,
): { dir: string; id: string } {
  const id = typeof args?.id === "string" ? args.id.trim() : ""
  let dir = typeof args?.dir === "string" ? args.dir.trim().replace(/\\/g, "/") : ""
  if (dir === "") return { dir: "", id }
  if (/^[A-Za-z]:\//.test(dir)) return { dir, id }
  if (!dir.startsWith("/")) dir = "/workspace/" + dir.replace(/^\.\//, "")
  if (dir === "/workspace" || dir.startsWith("/workspace/")) {
    const ws = (dirs.workspace ?? "").replace(/\\/g, "/").replace(/\/+$/, "")
    const suffix = "/.ada/plugins"
    if (ws.endsWith(suffix)) {
      return { dir: ws.slice(0, -suffix.length) + dir.slice("/workspace".length), id }
    }
    // 反推不出工作区根:原样交给宿主,落点判定会明示不在扫描层。
    return { dir, id }
  }
  return { dir, id }
}

// invokeActivate 经宿主 invoke 调 plugin.activate;通道缺席时
// 抛带补法的错误,不静默降级成「重启试试」。
function invokeActivate(dir: string, id: string): ActivateResult {
  const host = (globalThis as any).__adaHost
  if (!host || typeof host.dispatch !== "function") {
    throw new Error(
      "动态装配通道不可用:当前 preset 没有 seam-host,或宿主未接线 plugin.activate。" +
        "插件目录在扫描层内时,重启机器人进程仍可装配。",
    )
  }
  const raw = host.dispatch("host", "invoke", JSON.stringify({
    method: "plugin.activate",
    params: { dir, id },
    progress: "动态装配插件…",
  }))
  return JSON.parse(raw) as ActivateResult
}

// formatActivate 把宿主结果翻成给模型的一段:状态、下一步、
// 不要做什么(pending 时不要反复重试、不要自己批准权限)。
export function formatActivate(res: ActivateResult): ToolResult {
  const lines: string[] = []
  if (res.message) lines.push(res.message)
  for (const p of res.problems ?? []) lines.push("- 问题:" + p)
  for (const w of res.warnings ?? []) lines.push("- 注意:" + w)
  switch (res.status) {
    case "activated":
    case "reloaded":
      lines.push("下一步:下一轮对话里用 tool_find 找它的工具、tool_exec 调用;不要在本轮假装已经能调。")
      return { status: "ok", content: lines.join("\n"), details: res }
    case "ui_only":
      lines.push("下一步:告知用户面板位置;agent 侧没有工具可调。")
      return { status: "ok", content: lines.join("\n"), details: res }
    case "pending_consent":
      lines.push(
        "下一步:把待同意的权限面告诉用户,请用户在桌面插件列表里行内同意;同意后再次调 plugin_activate 完成装配。" +
          "不要反复重试,不要绕过同意(改小权限面或等用户决定)。",
      )
      return { status: "ok", content: lines.join("\n"), details: res }
    case "rejected":
      lines.push("下一步:用户已拒绝该权限面;不要再次请求,除非权限面发生变化。把拒绝结果如实告诉用户。")
      return { status: "ok", content: lines.join("\n"), details: res }
    case "pending_dependency":
      lines.push("下一步:先激活缺失的提供者插件,或修正 inject/provide,再调 plugin_activate。")
      return { status: "ok", content: lines.join("\n"), details: res }
    default:
      return { status: "error", content: lines.join("\n") || "动态装配返回未知状态", details: res }
  }
}

// registerActivateTool 注册 plugin_activate。
export function registerActivateTool(ctx: Ctx, dirs: ScaffoldDirs): void {
  ctx.tool(
    {
      name: "plugin_activate",
      summary:
        "动态装配插件:plugin_scaffold 生成/改完插件后调它,在运行中的机器人进程内挂载新插件或热重载已装配插件,工具下一轮对话可见,不用重启;" +
        "权限面(caps/host/hostMethods/ui.capabilities/assets)扩大时返回 pending_consent,须用户在桌面插件列表同意后再调一次,agent 不能自己批准(状态机与时序见技能「写一个插件」§六.4)",
      timeoutMs: 60000,
      input: {
        type: "object",
        properties: {
          dir: {
            type: "string",
            description: "插件目录(plugin_scaffold 返回的落点目录,或 /workspace/.ada/plugins/<id>);与 id 二选一",
          },
          id: { type: "string", description: "插件 id;只给 id 时宿主在五级扫描层里找,多层同名时报错请改传 dir" },
        },
      },
    },
    (args: any): ToolResult => {
      try {
        const { dir, id } = resolveActivateDir(args, dirs)
        if (dir === "" && id === "") {
          return { status: "error", content: "plugin_activate 需要 dir(插件目录)或 id(插件 id)之一" }
        }
        return formatActivate(invokeActivate(dir, id))
      } catch (err) {
        return {
          status: "error",
          content: "动态装配失败: " + (err instanceof Error ? err.message : String(err)),
        }
      }
    },
  )
}
