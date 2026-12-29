// tool-helper:把「发现工具」和「按名字调用工具」暴露成模型工具,并把没直接
// 加载的工具做成一份索引随请求注入。
//
// 它解决的是工具很多时的上下文问题:模型先 tool_find 找到候选,再用 tool_exec
// 只调用需要的那一个。两者都不是绕过工具策略的第二条路径——内层调用走同一个
// tools 注册表(scope/guard/approval/超时/caps 照常执行)。

import { list as listTools, invoke } from "ada:tools"
import { insertSystemSection, hasSystemSection, appendSystemSection } from "ada:prompt"
import { errText, ok, fail, clipRunes } from "ada:tool"
// llm/request 优先级:登记表 seam/llm RequestPriorities 的 tool-helper 条目
// (单一登记处,值由 catalog 守卫测试对账,不要在本文件改数)。
const LLM_REQUEST_PRIORITY = 90

const FIND_TOOL = "tool_find"
const EXEC_TOOL = "tool_exec"
// declare_short_task 只在机器人主轮收窄面里直接暴露、由模型直调展开
// 工具面;非收窄会话(AGENT/子代理)的 schema 已被 robot-tool-face
// 摘掉,但注册表 List 仍含它。若索引/tool_find 把它列为隐藏工具并
// 指引 tool_exec 调用,非机器人会话调了只会得到「仅用于机器人主轮」
// 的报错,机器人会话借道调用也绕过直调口径。故三处都不指引它:
// 索引与 tool_find 不列,tool_exec 明示直调/不可用。
const DECLARE_TOOL = "declare_short_task"

const DEFAULT_LIMIT = 20
const MAX_LIMIT = 100
const MAX_EXEC_TIMEOUT_MS = 600_000

// 索引注入的默认预算:只放「工具名 + 一行说明」,不重复 schema。
const INDEX_MARK = "【工具索引】"
const DEFAULT_INDEX_TOOLS = 80
const DEFAULT_INDEX_DESC_RUNE = 60
const DEFAULT_INDEX_BYTES = 4096

// 上报给宿主的控制层更新:与记忆召回等同一条通道,桌面据此显示
// 「上下文注入 · 工具索引」过程行(默认收起,展开能看到完整的工具清单)。
const EVENT_UPDATE = "control/update"
const KIND_CONTEXT_INJECTED = "context/injected"
const DEFAULT_INJECT_SOURCE = "工具索引"

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
  emit?: (event: string, payload: any) => void
  waterfall?: (event: string, handler: (input: any, next: (v: any) => any) => any, priorityOrOptions?: number | { priority?: number; timeoutMs?: number; mode?: "mandatory" | "best-effort" }) => void
}

type ToolInfo = {
  name: string
  summary?: string
  readOnly?: boolean
  tags?: string[]
  input?: any
}

// Settings 是索引注入的配置:注入多大、上报什么来源。
// 哪些工具已直接暴露不在这里配:运行时从 llm/request 的 tools 派生
// (agent-loop 裁剪后的实际 schema),与暴露清单永不漂移,见 hiddenTools。
type Settings = {
  autoInject: boolean
  maxIndexTools: number
  maxDescRune: number
  maxIndexBytes: number
  // injectSource 是桌面「上下文注入 · <来源>」行显示的名字。
  injectSource: string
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

function clip(n: any, lo: number, hi: number, fallback: number): number {
  const v = Number(n)
  if (!Number.isFinite(v)) return fallback
  const i = Math.floor(v)
  if (i < lo) return lo
  if (i > hi) return hi
  return i
}

// clipRunes 按字符(而不是 UTF-16 单元)截断,避免把中文/emoji 截成半个。

function settingsOf(config: any): Settings {
  const c = config || {}
  return {
    autoInject: c.autoInject === true,
    maxIndexTools: clip(c.maxIndexTools, 1, MAX_LIMIT, DEFAULT_INDEX_TOOLS),
    maxDescRune: clip(c.maxDescRune, 0, 200, DEFAULT_INDEX_DESC_RUNE),
    maxIndexBytes: clip(c.maxIndexBytes, 200, 32 * 1024, DEFAULT_INDEX_BYTES),
    injectSource: typeof c.injectSource === "string" && c.injectSource.trim() !== ""
      ? c.injectSource.trim()
      : DEFAULT_INJECT_SOURCE,
  }
}

// hiddenTools 列出「没直接暴露给模型」的工具:注册表减去本次请求
// tools 里已带 schema 的名字。暴露面只有一个事实源(agent-loop 的
// toolsExpose,源头 scripts/tool-expose.json),这里不另配一份名单——
// 两份名单必然漂移,漂移的后果是索引重复列已暴露工具或漏列隐藏工具。
//
// find/exec 不在请求 tools 里时返回空:入口本身不可达(子代理 scope
// 收窄、裁剪把入口也裁掉),注入索引只会指引模型去调不存在的入口。
// 全部工具都已暴露时差集为空,同样不注入。
function hiddenTools(req: any): ToolInfo[] {
  const shown = new Set<string>()
  for (const tool of Array.isArray(req && req.tools) ? req.tools : []) {
    const name = String((tool && tool.name) || "").trim()
    if (name !== "") shown.add(name)
  }
  if (!shown.has(FIND_TOOL) || !shown.has(EXEC_TOOL)) return []
  let all: ToolInfo[] = []
  try {
    all = listTools() as ToolInfo[]
  } catch (err) {
    return []
  }
  const out = all
    .filter((info) => !shown.has(String(info.name)) && String(info.name) !== DECLARE_TOOL)
    .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
  return out
}

// toolIndexText 生成注入用的工具索引:只有「名字 + 一行说明」。
//
// 不写输入 schema:那正是要省掉的东西;模型需要参数时用 tool_find verbose=true 看,
// 或者直接按其常识传参再按错误信息修正。
function toolIndexText(s: Settings, hidden: ToolInfo[]): string {
  const lines: string[] = [INDEX_MARK]
  const picked = hidden.slice(0, s.maxIndexTools)
  lines.push(
    "以下 " + String(hidden.length) + " 个工具没有直接加载(为省上下文,只有常用的直接暴露):",
    "需要时先 tool_find(query=<关键词>, verbose=true) 看参数,再 tool_exec(name=<工具名>, args={...}) 调用。",
  )
  for (const info of picked) {
    const desc = s.maxDescRune > 0 && info.summary ? clipRunes(String(info.summary), s.maxDescRune) : ""
    lines.push("- " + String(info.name) + (desc === "" ? "" : ": " + desc))
  }
  if (hidden.length > picked.length) {
    lines.push("- ……另有 " + String(hidden.length - picked.length) + " 个未列出,用 tool_find 查全部")
  }
  let text = lines.join("\n")
  if (text.length > s.maxIndexBytes) {
    text = clipRunes(text, s.maxIndexBytes) + "\n…(工具索引已按预算截断,用 tool_find 查全部)"
  }
  return text
}

const CHANGED_MARK = "【工具索引已变更】"
const MAX_FROZEN_SESSIONS = 128

// applyAutoInject 是 llm/request 的中间件:先让下游处理,再把工具索引插进 system。
//
// 与技能清单同一语义:只改请求、不写进 session,所以每轮都重新注入;头部文本
// 按会话冻结:会话中途动态装配新插件/工具集变化不再改头部(头部一变整段历史
// 缓存全废),变化只在尾部追加短提示,模型用 tool_find 看最新工具;新会话重新
// 派生。没有隐藏工具且没有冻结版时不插入,避免每轮多一条空消息。
//
// 注入之后还要**上报**给宿主(control/update → context/injected):模型看到了什么,
// 界面上就该有对应的一行——与 memory-helper 的上下文注入行同一形态,
// 默认收起、展开能看到完整的工具清单。上报失败只影响展示,不影响本轮。
function applyAutoInject(s: Settings, ctx: Ctx, frozen: Map<string, string>, req: any, next: (v: any) => any): any {
  const out = next(req)
  if (!s.autoInject) return out
  try {
    const base = out !== null && typeof out === "object" ? out : req
    if (base === null || typeof base !== "object") return out
    const messages = Array.isArray(base.messages) ? base.messages : null
    if (messages === null) return out
    if (hasSystemSection(messages, INDEX_MARK)) return out
    // 机器人主轮默认面(declare_short_task 在面、tool_exec 不在面):
    // 面外工具是故意收窄的,索引注入只会指引模型借道 tool_exec
    // 绕过声明展开;冻结版同理不注入。展开后 tool_exec 回到面里,
    // 索引恢复正常注入。
    const shownNames = new Set<string>()
    for (const tool of Array.isArray(base.tools) ? base.tools : []) {
      const name = String((tool && tool.name) || "").trim()
      if (name !== "") shownNames.add(name)
    }
    if (shownNames.has("declare_short_task") && !shownNames.has(EXEC_TOOL)) return out
    const key = typeof base.sessionId === "string" && base.sessionId !== "" ? base.sessionId : "__default"
    const hidden = hiddenTools(base)
    const current = hidden.length === 0 ? "" : toolIndexText(s, hidden)
    if (!frozen.has(key)) {
      if (current === "") return out
      if (frozen.size >= MAX_FROZEN_SESSIONS) {
        const oldest = frozen.keys().next().value
        if (oldest !== undefined) frozen.delete(oldest)
      }
      frozen.set(key, current)
    }
    const head = frozen.get(key) as string
    insertSystemSection(messages, INDEX_MARK, head)
    reportInjected(ctx, s, base, head)
    if (current !== head) {
      appendSystemSection(
        messages,
        CHANGED_MARK,
        CHANGED_MARK + " 本会话开始后可用工具集有变化,系统区的工具索引是旧版。需要最新工具用 tool_find 查找;不要因为这条提示中断当前任务。",
      )
    }
    return out
  } catch (err) {
    ctx.log("工具索引注入跳过: " + errText(err))
    return out
  }
}

// reportInjected 把「这一轮注入了哪些工具」上报给宿主。
//
// 没有会话 id 时跳过:回放/单测里没有会话绑定,宿主那边也展示不了。
function reportInjected(ctx: Ctx, s: Settings, req: any, text: string): void {
  const sessionId = typeof req.sessionId === "string" ? req.sessionId : ""
  if (sessionId === "" || typeof ctx.emit !== "function") return
  try {
    ctx.emit(EVENT_UPDATE, {
      sessionId,
      turnId: typeof req.turnId === "string" ? req.turnId : "",
      kind: KIND_CONTEXT_INJECTED,
      data: { source: s.injectSource, text },
    })
  } catch (err) {
    // 上报是展示层能力:宿主不支持这个扩展时不该让整轮失败。
  }
}

export function apply(ctx: Ctx, config?: any): void {
  const settings = settingsOf(config)
  const c = config || {}
  // 默认拒绝 tool_exec 自身:即使配置漏写,也不能自己调自己。
  const deny = new Set<string>([EXEC_TOOL])
  for (const name of Array.isArray(c.deny) ? c.deny : []) {
    const trimmed = String(name).trim()
    if (trimmed !== "") deny.add(trimmed)
  }
  const defaultLimit = clamp(c.defaultLimit, 1, MAX_LIMIT, DEFAULT_LIMIT)

  // 工具索引随每次请求注入(与技能清单同一挂载点,优先级 90;
  // 技能 100 在前:清单是「怎么做」,索引是「能用什么」)。
  if (settings.autoInject) {
    if (typeof ctx.waterfall !== "function") {
      throw new Error("autoInject 需要宿主提供 ctx.waterfall")
    }
    // 头部注入不能 best-effort:worker 忙时被跳过会让头部忽有忽无,整段缓存全废。
    const frozen = new Map<string, string>()
    ctx.waterfall("llm/request", (req: any, next: (v: any) => any) => applyAutoInject(settings, ctx, frozen, req, next), { priority: LLM_REQUEST_PRIORITY })
  }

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
        .filter((info) => String(info.name) !== DECLARE_TOOL && (query === "" || matches(info, query)))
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
      // ToolDef 的预算放到参数允许的上限:外层若固定 30s,子代理这类自身预算
      // 更长的目标(或调用方传更大的 timeoutMs)都会被外层提前掐断。
      timeoutMs: MAX_EXEC_TIMEOUT_MS,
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
    async (args: any) => {
      const name = String((args && args.name) || "").trim()
      if (name === "") return fail("tool_exec 需要非空的 name")
      if (name === DECLARE_TOOL) {
        return fail("declare_short_task 不能经 tool_exec 调用:机器人主轮请直接调用它展开工具面;AGENT/子代理/任务会话没有收窄面,无需声明展开")
      }
      if (deny.has(name)) return fail("工具 " + name + " 不允许被 tool_exec 调用")
      const inner = args && args.args !== undefined && args.args !== null ? args.args : {}
      const timeoutMs = Number(args && args.timeoutMs) > 0
        ? Math.min(Math.floor(Number(args.timeoutMs)), MAX_EXEC_TIMEOUT_MS)
        : 0
      let res: any
      try {
        res = await invoke(name, inner, { timeoutMs })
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
