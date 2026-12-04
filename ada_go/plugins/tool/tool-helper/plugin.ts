// tool-helper:把「发现工具」和「按名字调用工具」暴露成模型工具。
//
// 它解决的是工具很多时的上下文问题:模型先 tool_find 找到候选,再用 tool_exec
// 只调用需要的那一个。两者都不是绕过工具策略的第二条路径——内层调用走同一个
// tools 注册表(scope/guard/approval/超时/caps 照常执行)。

import { list as listTools, invoke } from "ada:tools"

const FIND_TOOL = "tool_find"
const EXEC_TOOL = "tool_exec"

const DEFAULT_LIMIT = 20
const MAX_LIMIT = 100
const MAX_EXEC_TIMEOUT_MS = 600_000

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

type ToolInfo = {
  name: string
  summary?: string
  readOnly?: boolean
  tags?: string[]
  input?: any
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function ok(text: string): any {
  return { status: "ok", content: text }
}

function fail(text: string): any {
  return { status: "error", content: text }
}

function clamp(n: any, lo: number, hi: number, fallback: number): number {
  const v = Number(n)
  if (!Number.isFinite(v) || v < lo) return fallback
  return Math.min(Math.floor(v), hi)
}

function matches(info: ToolInfo, query: string): boolean {
  const name = String(info.name || "").toLowerCase()
  const summary = String(info.summary || "").toLowerCase()
  if (name.indexOf(query) >= 0 || summary.indexOf(query) >= 0) return true
  for (const tag of info.tags || []) {
    if (String(tag).toLowerCase().indexOf(query) >= 0) return true
  }
  return false
}

export function apply(ctx: Ctx, config?: any): void {
  const c = config || {}
  // 默认拒绝 tool_exec 自身:即使配置漏写,也不能自己调自己。
  const deny = new Set<string>([EXEC_TOOL])
  for (const name of Array.isArray(c.deny) ? c.deny : []) {
    const trimmed = String(name).trim()
    if (trimmed !== "") deny.add(trimmed)
  }
  const defaultLimit = clamp(c.defaultLimit, 1, MAX_LIMIT, DEFAULT_LIMIT)

  ctx.tool(
    {
      name: FIND_TOOL,
      summary: "按名字/摘要查找可用工具;工具很多时先用它缩小范围",
      readOnly: true,
      timeoutMs: 30_000,
      input: {
        type: "object",
        properties: {
          query: {
            type: "string",
            description: "按工具名/摘要做不区分大小写的子串匹配;留空列出全部",
          },
          limit: {
            type: "integer",
            minimum: 1,
            maximum: MAX_LIMIT,
            description: "返回条数上限,缺省 " + String(DEFAULT_LIMIT),
          },
          verbose: { type: "boolean", description: "是否附带输入 schema" },
        },
      },
    },
    (args: any) => {
      const queryRaw = String((args && args.query) || "")
      const query = queryRaw.trim().toLowerCase()
      const limit = clamp(args && args.limit, 1, MAX_LIMIT, defaultLimit)
      let all: ToolInfo[] = []
      try {
        all = listTools() as ToolInfo[]
      } catch (err) {
        return fail("列出工具失败: " + errText(err))
      }
      const matched = all
        .filter((info) => query === "" || matches(info, query))
        .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
      if (matched.length === 0) {
        return ok("没有匹配的工具(查询: " + queryRaw + ")")
      }
      const shown = matched.slice(0, limit)
      let text = query === ""
        ? "共 " + String(matched.length) + " 个可用工具"
        : "查询 " + JSON.stringify(queryRaw) + " 命中 " + String(matched.length) + " 个工具"
      if (shown.length < matched.length) text += ",显示前 " + String(shown.length) + " 个"
      text += ":\n"
      const lines: string[] = []
      for (const info of shown) {
        const readOnly = info.readOnly ? "只读" : "写"
        let line = "- " + String(info.name) + "(" + readOnly + ")"
        if (info.summary) line += ": " + String(info.summary)
        lines.push(line)
        if (args && args.verbose && info.input !== undefined) {
          lines.push("  input: " + JSON.stringify(info.input))
        }
      }
      return ok(text + lines.join("\n"))
    },
  )

  ctx.tool(
    {
      name: EXEC_TOOL,
      summary: "按名字调用另一个工具;目标工具的参数放在 args 对象里",
      timeoutMs: 30_000,
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", minLength: 1, description: "目标工具名;可先用 tool_find 查询" },
          args: { type: "object", description: "目标工具的参数对象,默认 {}" },
          timeoutMs: {
            type: "integer",
            minimum: 1,
            maximum: MAX_EXEC_TIMEOUT_MS,
            description: "本次嵌套调用的附加超时上限(毫秒)",
          },
        },
      },
    },
    (args: any) => {
      const name = String((args && args.name) || "").trim()
      if (name === "") return fail("tool_exec 需要非空的 name")
      if (deny.has(name)) return fail("工具 " + name + " 不允许被 tool_exec 调用")
      const inner = args && args.args !== undefined && args.args !== null ? args.args : {}
      const timeoutMs = Number(args && args.timeoutMs) > 0
        ? Math.min(Math.floor(Number(args.timeoutMs)), MAX_EXEC_TIMEOUT_MS)
        : 0
      let res: any
      try {
        res = invoke(name, inner, { timeoutMs })
      } catch (err) {
        return fail("调用工具 " + name + " 失败: " + errText(err))
      }
      if (!res || typeof res !== "object") {
        return fail("调用工具 " + name + " 失败: 返回结果不是对象")
      }
      if (!Array.isArray(res.content) || res.content.length === 0) {
        res.content = [{ kind: "text", text: "(目标工具没有输出)" }]
      }
      // 原样返回内层结果:状态(ok/error/timeout/denied)与 details 都保留。
      return res
    },
  )
}
