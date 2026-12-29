// memory-helper:长期记忆的模型入口。
//
// 存储不在这里:记忆由宿主的统一记忆服务持有(单写者、跨会话共享),插件只负责
// 三件事——把工具调用转成 host.memory.* 请求、按最后一条用户消息自动召回、
// 把召回结果追加到请求末尾。
//
// 为什么不再自己读文件:多进程各缓存一份 JSON 时,同一个事实会同时存在于多个
// 机器人、多份进程缓存里;统一记忆的前提是单一事实来源,因此本插件不接收
// path 配置,也不做本地缓存。
//
// 没有宿主时(纯 CLI 直接跑 agent)记忆工具会返回明确错误:记忆是宿主能力。

import { invoke } from "ada:host"
import { current } from "ada:session"
import { appendSystemSection, hasSystemSection } from "ada:prompt"
import { errText, ok, fail, clipRunes } from "ada:tool"
// llm/request 优先级:登记表 seam/llm RequestPriorities 的 memory-helper 条目
// (单一登记处,值由 catalog 守卫测试对账,不要在本文件改数)。
const LLM_REQUEST_PRIORITY = 120

const MARK = "【长期记忆】"
const EVENT_UPDATE = "control/update"
const KIND_CONTEXT_INJECTED = "context/injected"
const INJECT_SOURCE = "记忆召回"
const DEFAULT_RECALL = 5
const MAX_RECALL = 20
const DEFAULT_RECALL_CHARS = 1200
const MAX_TEXT_RUNES = 8192

type Config = { autoRecall?: boolean; recallLimit?: number; recallMaxChars?: number }
type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
  emit?: (event: string, payload: any) => void
  waterfall?: (event: string, handler: (input: any, next: (v: any) => any) => any, priorityOrOptions?: number | { priority?: number; timeoutMs?: number; mode?: "mandatory" | "best-effort" }) => void
}
type Record = { id: string; scope: string; text: string; tags?: string[]; importance?: number }

function clampInt(v: any, fallback: number, lo: number, hi: number): number {
  const n = Number(v)
  if (!Number.isFinite(n)) return fallback
  return Math.max(lo, Math.min(hi, Math.floor(n)))
}

// sessionId 取当前会话身份:宿主用它把调用解析成机器人,插件不自己声明身份。
function sessionId(): string {
  try {
    const s = current()
    return s && typeof s.id === "string" ? s.id : ""
  } catch (err) {
    return ""
  }
}

// call 走 host.memory.*;没有会话身份或宿主没有该扩展时抛出可读错误。
//
// sessionId 不要放进 params:适配器会按本次调用自动填,自带会被拒绝
// (「扩展参数不能自带 sessionId」)。这里只用它确认「当前确实在会话里」。
function call(method: string, params: any): any {
  if (sessionId() === "") throw new Error("没有会话身份,无法访问统一记忆")
  return invoke("memory." + method, params || {})
}

function fmtRecord(rec: Record, maxChars: number): string {
  const tags = Array.isArray(rec.tags) && rec.tags.length > 0 ? " #" + rec.tags.join(",") : ""
  const imp = rec.importance ? " p" + String(rec.importance) : ""
  return "- " + rec.id + " [" + rec.scope + imp + "]" + tags + " " + clipRunes(String(rec.text || ""), maxChars)
}

function fmtRecords(records: Record[], total: number | undefined, header?: string): string {
  if (!Array.isArray(records) || records.length === 0) return "没有命中任何记忆"
  const lines: string[] = []
  if (header) lines.push(header)
  if (typeof total === "number" && total > records.length) {
    lines.push("共 " + String(total) + " 条,显示前 " + String(records.length) + " 条:")
  }
  for (const rec of records) lines.push(fmtRecord(rec, 200))
  return lines.join("\n")
}

// lastUserText 取最后一条用户消息的文本块:多步循环里最后一条 user 就是本轮输入。
function lastUserText(messages: any[]): string {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i]
    if (m === null || typeof m !== "object" || m.role !== "user") continue
    const content = Array.isArray(m.content) ? m.content : []
    let text = ""
    for (const block of content) {
      if (block !== null && typeof block === "object" && typeof block.text === "string" &&
        (block.kind === "text" || block.kind === undefined)) text += block.text + "\n"
    }
    const trimmed = text.trim()
    if (trimmed !== "") return trimmed.length > 2000 ? trimmed.slice(0, 2000) : trimmed
  }
  return ""
}

// reportInjected 把「这一轮召回了几条」上报给宿主:模型看到的,界面上要有一行。
function reportInjected(ctx: Ctx, req: any, text: string): void {
  const sid = sessionId()
  if (sid === "" || typeof ctx.emit !== "function") return
  try {
    ctx.emit(EVENT_UPDATE, {
      sessionId: sid, turnId: typeof req.turnId === "string" ? req.turnId : "",
      kind: KIND_CONTEXT_INJECTED, data: { source: INJECT_SOURCE, text },
    })
  } catch (err) {
    // 上报是展示层能力:宿主不支持时不影响本轮。
  }
}

function applyAutoRecall(s: Config, ctx: Ctx, req: any, next: (v: any) => any, warnOnce: (msg: string) => void): any {
  const out = next(req)
  if (!s.autoRecall) return out
  try {
    const base = out !== null && typeof out === "object" ? out : req
    if (base === null || typeof base !== "object") return out
    const messages = Array.isArray(base.messages) ? base.messages : null
    if (messages === null) return out
    const query = lastUserText(messages)
    if (query === "" || hasSystemSection(messages, MARK)) return out
    const limit = clampInt(s.recallLimit, DEFAULT_RECALL, 1, MAX_RECALL)
    const hits = call("search", { query, limit }) as Record[]
    if (!Array.isArray(hits) || hits.length === 0) return out
    const maxChars = clampInt(s.recallMaxChars, DEFAULT_RECALL_CHARS, 200, 8000)
    const text = MARK + " 以下是与当前请求相关的记忆,引用时以它们为准;不相关可以忽略:\n" +
      hits.map((rec) => fmtRecord(rec, 200)).join("\n")
    appendSystemSection(messages, MARK, clipRunes(text, maxChars))
    reportInjected(ctx, base, text)
    return out
  } catch (err) {
    warnOnce("memory auto-recall 跳过(后续同类错误不再提示): " + errText(err))
    return out
  }
}

export function apply(ctx: Ctx, config?: Config): void {
  const s = config || {}
  const autoRecall = s.autoRecall === true
  ctx.log("memory-helper 装配完成(source=host.memory, autoRecall=" + (autoRecall ? "on" : "off") + ")")
  if (autoRecall) {
    if (typeof ctx.waterfall !== "function") throw new Error("autoRecall 需要宿主提供 ctx.waterfall")
    // 宿主没有 memory 扩展时每轮都会失败:只提示一次,不刷屏。
    let recallWarned = false
    const warnOnce = (msg: string): void => {
      if (recallWarned) return
      recallWarned = true
      ctx.log(msg)
    }
    ctx.waterfall("llm/request", (req: any, next: (v: any) => any) => applyAutoRecall(s, ctx, req, next, warnOnce), { priority: LLM_REQUEST_PRIORITY, mode: "best-effort" })
  }

  ctx.tool({
    name: "memory_write",
    summary: "记住一条长期事实/偏好(名字/性格/语气等人格设定不写这里,属于家目录 SOUL.md);正文相同的记忆会合并(同一作用域内幂等)。默认写自己的作用域;scope=\"leader\" 写编排共享记忆(名单成员都看得到),在多个名单里写 leader:<leaderId>。常驻记忆块用 block:user=用户偏好/约束、project=当前项目稳定事实/决定、task=未完成跟进(每块有容量上限,超限淘汰低重要度旧条目);临时过程/进度/一次性错误不写长期记忆,写任务工作台文件",
    input: {
      type: "object", required: ["text"],
      properties: {
        text: { type: "string", minLength: 1, maxLength: MAX_TEXT_RUNES },
        tags: { type: "array", items: { type: "string" }, description: "可选标签,最多 8 个" },
        importance: { type: "integer", minimum: 1, maximum: 5, description: "重要度 1-5,默认 3" },
        scope: { type: "string", description: "省略=自己的作用域;leader=编排共享记忆(自己是 leader 或只在一个名单时);leader:<leaderId>=指定名单的共享记忆" },
        block: { type: "string", enum: ["user", "project", "task"], description: "写常驻记忆块而不是检索库:user 用户偏好/约束、project 项目稳定事实、task 未完成跟进;persona 只许用户写,不要传" },
      },
    },
  }, (args: any) => {
    try {
      const out = call("write", {
        text: String((args && args.text) || ""),
        tags: Array.isArray(args && args.tags) ? args.tags : [],
        importance: Number((args && args.importance) || 0),
        scope: String((args && args.scope) || ""),
        block: String((args && args.block) || ""),
      }) as any
      if (out && out.block) {
        const evicted = Array.isArray(out.evicted) && out.evicted.length > 0
          ? ";淘汰旧条目 " + String(out.evicted.length) + " 条" : ""
        return ok("已记入记忆块 " + String(out.block) + "(" + String(out.used) + "/" + String(out.cap) + " 字" + evicted + ")" + (out.deduped ? "(已合并)" : ""))
      }
      return ok("已记住 " + String(out && out.record ? out.record.id : "") + (out && out.deduped ? "(已合并)" : ""))
    } catch (err) { return fail("写入记忆失败: " + errText(err)) }
  })

  ctx.tool({
    name: "memory_search",
    readOnly: true,
    summary: "检索长期记忆;回答涉及既往信息时先查再引用",
    input: {
      type: "object", required: ["query"],
      properties: {
        query: { type: "string", minLength: 1 },
        limit: { type: "integer", minimum: 1, maximum: MAX_RECALL, description: "返回条数,默认 8" },
      },
    },
  }, (args: any) => {
    const query = String((args && args.query) || "").trim()
    if (query === "") return fail("memory_search 需要 query")
    try {
      const records = call("search", { query, limit: clampInt(args && args.limit, 8, 1, MAX_RECALL) }) as Record[]
      return ok(fmtRecords(records, undefined, "检索 " + JSON.stringify(query) + ":"))
    } catch (err) { return fail("检索记忆失败: " + errText(err)) }
  })

  ctx.tool({
    name: "memory_list",
    readOnly: true,
    summary: "按时间倒序列出可见范围内的记忆",
    input: {
      type: "object",
      properties: {
        scope: { type: "string", description: "只看某个作用域(如 bot:12 / leader:3);编排共享记忆是 leader:<leaderId>" },
        limit: { type: "integer", minimum: 1, maximum: 100 },
        offset: { type: "integer", minimum: 0 },
      },
    },
  }, (args: any) => {
    try {
      const out = call("list", {
        scope: String((args && args.scope) || ""),
        limit: clampInt(args && args.limit, 20, 1, 100),
        offset: Math.max(0, Number((args && args.offset) || 0)),
      }) as any
      return ok(fmtRecords(out && out.records, out && out.total))
    } catch (err) { return fail("列出记忆失败: " + errText(err)) }
  })

  ctx.tool({
    name: "memory_read",
    readOnly: true,
    summary: "按 id 读取一条记忆的完整正文",
    input: { type: "object", required: ["id"], properties: { id: { type: "string", minLength: 1 } } },
  }, (args: any) => {
    const id = String((args && args.id) || "").trim()
    if (id === "") return fail("memory_read 需要 id")
    try {
      return ok(fmtRecord(call("read", { id }) as Record, 4000))
    } catch (err) { return fail("读取记忆失败: " + errText(err)) }
  })

  ctx.tool({
    name: "memory_update",
    summary: "修改一条自己写入的记忆(正文/标签/重要度)",
    input: {
      type: "object", required: ["id"],
      properties: {
        id: { type: "string", minLength: 1 },
        text: { type: "string", maxLength: MAX_TEXT_RUNES },
        tags: { type: "array", items: { type: "string" } },
        importance: { type: "integer", minimum: 1, maximum: 5 },
      },
    },
  }, (args: any) => {
    const id = String((args && args.id) || "").trim()
    if (id === "") return fail("memory_update 需要 id")
    try {
      call("update", {
        id, text: String((args && args.text) || ""),
        tags: Array.isArray(args && args.tags) ? args.tags : [],
        importance: Number((args && args.importance) || 0),
      })
      return ok("已更新 " + id)
    } catch (err) { return fail("更新记忆失败: " + errText(err)) }
  })

  ctx.tool({
    name: "memory_forget",
    summary: "删除一条自己写入的记忆",
    input: { type: "object", required: ["id"], properties: { id: { type: "string", minLength: 1 } } },
  }, (args: any) => {
    const id = String((args && args.id) || "").trim()
    if (id === "") return fail("memory_forget 需要 id")
    try {
      const out = call("forget", { id }) as any
      return ok(out && out.deleted ? "已删除 " + id : "没有这条记忆: " + id)
    } catch (err) { return fail("删除记忆失败: " + errText(err)) }
  })

  ctx.tool({
    name: "memory_stats",
    readOnly: true,
    summary: "查看当前可见范围内的记忆条数与占用",
    input: { type: "object", properties: {} },
  }, () => {
    try {
      const st = call("stats", {}) as any
      const byScope = st && st.byScope ? Object.keys(st.byScope).map((k) => k + "=" + String(st.byScope[k])).join(", ") : ""
      return ok("记忆 " + String((st && st.total) || 0) + " 条(" + byScope + "),文件 " + String((st && st.bytes) || 0) + " 字节")
    } catch (err) { return fail("读取记忆统计失败: " + errText(err)) }
  })
}
