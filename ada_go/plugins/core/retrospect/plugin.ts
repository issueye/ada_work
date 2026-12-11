// retrospect:一轮对话结束后的「回顾与记忆」(TypeScript 主实现)。
//
// 分层(与 AGENTS §3 的决策树一致):
//   - 由谁触发、什么时候触发,属于机制:本插件用 ctx.on("agent/turn-end", …,
//     { background: true }) 注册后台监听,事件到达后由 bridge 在任务预算里执行;
//   - 问模型什么、怎么判定值不值得记、怎么写与去重、怎么召回,都在本脚本里;
//   - 模型调用经 ada:llm(宿主用 seam/llm 与同一条 llm/request 策略链);
//     记忆文件经 ada:fs(走 fs seam 与沙箱/workspace/caps 策略链)。
//
// 为什么用后台监听:内核给单个监听器的上限是 2s(platform/kernel/event.go),
// 一次模型调用远超它。后台监听让事件只做一次 JSON 拷贝就返回,回顾在插件自己的
// 运行时里按 timeoutMs 预算执行,不再需要一个 Go 驱动(见 docs/ts-background.md)。
//
// 已知边界:
//   - 事件里的文本已被 agent-loop 截断(每段 4000 字),更长的历史要读
//     ada:session.history,本插件暂不读;
//   - 同一进程内按服务调用串行读改写记忆文件;多进程同时写会丢更新
//     (ada:fs 没有跨进程锁,与 memory-helper 的边界相同);
//   - 记忆是「会话回顾」通道,与 memory-helper 的显式长期记忆是两个文件、两套语义。

import { read, write } from "ada:fs"
import { complete } from "ada:llm"
import { appendSystemSection } from "ada:prompt"

const SERVICE = "retrospect"
const MARKER = "【会话回顾】"
const DEFAULT_PATH = "/workspace/.ada/retrospect.json"
const MAX_FILE_BYTES = 256 << 10

type Ctx = {
  log: (msg: string) => void
  provide: (name: string, value: any) => void
  on?: (event: string, handler: (payload: any) => any, options?: { background?: boolean; timeoutMs?: number }) => void
  waterfall?: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}

type Config = {
  enabled?: boolean
  path?: string
  timeoutMs?: number
  minChars?: number
  maxTranscriptChars?: number
  model?: string
  maxTokens?: number
  maxMemories?: number
  maxMemoryChars?: number
  maxRecords?: number
  recall?: boolean
  recallLimit?: number
  recallMaxChars?: number
  recallMinScore?: number
}

type Settings = {
  enabled: boolean
  path: string
  timeoutMs: number
  minChars: number
  maxTranscriptChars: number
  model: string
  maxTokens: number
  maxMemories: number
  maxMemoryChars: number
  maxRecords: number
  recall: boolean
  recallLimit: number
  recallMaxChars: number
  recallMinScore: number
}

type TurnEnd = {
  sessionId?: string
  turnId?: string
  state?: string
  model?: string
  userText?: string
  assistantText?: string
  steps?: number
  toolCalls?: number
}

type Record = {
  id: string
  text: string
  tags: string[]
  importance: number
  kinds: string[]
  sessionId: string
  turnId: string
  createdAt: string
  fingerprint: string
}

type Store = { version: number; updatedAt: string; records: Record[] }

type Decision = {
  action: "skip" | "remember"
  reason: string
  kinds: string[]
  memories: { text: string; tags: string[]; importance: number }[]
}

type ReviewResult = {
  action: string
  written: number
  reason: string
  kinds: string[]
}

// 允许的回顾类型:归纳(把零散信息归拢成一条事实)、汇总(一段时间做了什么)、
// 反思(哪里做得不好/下次怎么做)、总结(结论与决定)。模型只能在四者里选。
const KINDS = ["归纳", "汇总", "反思", "总结"]

const SYSTEM_PROMPT = `你是会话回顾器。读下面一轮对话,判断其中有没有值得留到以后的东西。

只在这些情况留下记忆:
- 用户明确表达的偏好、约束、身份、长期目标;
- 项目里稳定的事实、做过的决定与理由;
- 可复用的经验教训(下次遇到同类问题怎么做);
- 没做完、需要以后跟进的事项。

不要留:寒暄与客套、一次性的操作、离开这段对话就没意义的细节、
能直接从代码或文件读到的东西、任何密钥或隐私信息。

只输出一个 JSON 对象,不要输出别的文字,也不要代码块:
{"action":"skip" 或 "remember","reason":"一句话理由","kinds":["归纳"|"汇总"|"反思"|"总结"],"memories":[{"text":"一句话记忆","tags":["短标签"],"importance":1到5}]}

规则:
- action=skip 时 memories 必须是空数组;
- 每条记忆要能独立看懂,不出现「上面的对话」「这个文件」这类指代;
- 最多 {maxMemories} 条;偏好与稳定事实 importance 4-5,教训 3;
- 没有值得记的就 skip,不要为了凑数编造。`

function normalizeConfig(config?: Config): Settings {
  const c = config || {}
  const num = (v: any, d: number, lo: number, hi: number) => {
    const n = Number(v)
    if (!Number.isFinite(n)) return d
    return Math.max(lo, Math.min(hi, Math.floor(n)))
  }
  return {
    enabled: c.enabled !== false,
    path: typeof c.path === "string" && c.path.trim() !== "" ? c.path.trim() : DEFAULT_PATH,
    // 一次回顾的总预算(模型 + 写文件);后台监听的上限是 120s。
    timeoutMs: num(c.timeoutMs, 120_000, 1_000, 120_000),
    minChars: num(c.minChars, 200, 0, 20000),
    maxTranscriptChars: num(c.maxTranscriptChars, 6000, 200, 20000),
    model: typeof c.model === "string" ? c.model.trim() : "",
    maxTokens: num(c.maxTokens, 320, 32, 1024),
    maxMemories: num(c.maxMemories, 3, 1, 8),
    maxMemoryChars: num(c.maxMemoryChars, 800, 20, 4000),
    maxRecords: num(c.maxRecords, 200, 10, 2000),
    recall: c.recall !== false,
    recallLimit: num(c.recallLimit, 4, 1, 8),
    recallMaxChars: num(c.recallMaxChars, 1200, 100, 4000),
    recallMinScore: Math.min(1, Math.max(0.05, Number(c.recallMinScore) || 0.15)),
  }
}

function str(v: any): string {
  return typeof v === "string" ? v : ""
}

function runes(s: string): number {
  let n = 0
  for (const _ of s) n++
  return n
}

function clip(s: string, n: number): string {
  if (runes(s) <= n) return s
  let out = ""
  let i = 0
  for (const ch of s) {
    if (i >= n) break
    out += ch
    i++
  }
  return out + "…"
}

function normalizeText(s: string): string {
  return s.replace(/[\s\u3000]+/g, " ").trim()
}

// fingerprint 用 FNV-1a:稳定、无依赖;去重只要求同一个进程/同一份文件内一致。
function fingerprint(s: string): string {
  let h = 0x811c9dc5
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return "fnv1a-" + h.toString(16).padStart(8, "0")
}

function emptyStore(): Store {
  return { version: 1, updatedAt: new Date().toISOString(), records: [] }
}

function loadStore(s: Settings): Store {
  try {
    const body = read(s.path)
    if (body.length > MAX_FILE_BYTES) throw new Error("记忆文件超过上限")
    const doc = JSON.parse(body)
    if (!doc || typeof doc !== "object" || !Array.isArray(doc.records)) return emptyStore()
    const records: Record[] = []
    for (const r of doc.records) {
      if (!r || typeof r.text !== "string") continue
      records.push({
        id: str(r.id) || fingerprint(normalizeText(r.text)),
        text: r.text,
        tags: Array.isArray(r.tags) ? r.tags.filter((t: any) => typeof t === "string").slice(0, 8) : [],
        importance: typeof r.importance === "number" ? Math.max(1, Math.min(5, r.importance)) : 3,
        kinds: Array.isArray(r.kinds) ? r.kinds.filter((k: any) => typeof k === "string").slice(0, 4) : [],
        sessionId: str(r.sessionId),
        turnId: str(r.turnId),
        createdAt: str(r.createdAt) || new Date().toISOString(),
        fingerprint: str(r.fingerprint) || fingerprint(normalizeText(r.text)),
      })
    }
    return { version: 1, updatedAt: str(doc.updatedAt), records }
  } catch (_err) {
    // 文件不存在与「读坏了」都按空库处理:回顾是增强能力,不能因此让对话失败。
    return emptyStore()
  }
}

function saveStore(s: Settings, doc: Store): void {
  doc.updatedAt = new Date().toISOString()
  // 超容量时先丢「重要度低、最旧」的记录,与 memory-helper 的淘汰顺序一致。
  if (doc.records.length > s.maxRecords) {
    doc.records.sort((x, y) => {
      if (y.importance !== x.importance) return y.importance - x.importance
      return y.createdAt < x.createdAt ? -1 : 1
    })
    doc.records = doc.records.slice(0, s.maxRecords)
  }
  write(s.path, JSON.stringify(doc, null, 2), true)
}

function parseDecision(text: string, s: Settings): Decision | null {
  const body = str(text).trim()
  const start = body.indexOf("{")
  const end = body.lastIndexOf("}")
  if (start < 0 || end <= start) return null
  let raw: any
  try {
    raw = JSON.parse(body.slice(start, end + 1))
  } catch (_err) {
    return null
  }
  if (!raw || typeof raw !== "object") return null
  const action = str(raw.action).trim().toLowerCase()
  if (action !== "skip" && action !== "remember") return null
  const kinds: string[] = Array.isArray(raw.kinds)
    ? raw.kinds.filter((k: any) => typeof k === "string" && KINDS.indexOf(k) >= 0).slice(0, 4)
    : []
  const memories: Decision["memories"] = []
  if (action === "remember" && Array.isArray(raw.memories)) {
    for (const m of raw.memories) {
      if (memories.length >= s.maxMemories) break
      if (!m || typeof m !== "object") continue
      const text = normalizeText(str(m.text))
      if (text === "" || runes(text) < 8) continue
      const importance = typeof m.importance === "number" ? Math.max(1, Math.min(5, Math.round(m.importance))) : 3
      const tags = Array.isArray(m.tags)
        ? m.tags.filter((t: any) => typeof t === "string" && t.trim() !== "").map((t: string) => t.trim()).slice(0, 8)
        : []
      memories.push({ text: clip(text, s.maxMemoryChars), tags, importance })
    }
  }
  return { action, reason: str(raw.reason).slice(0, 300), kinds, memories }
}

function remember(s: Settings, ev: TurnEnd, d: Decision): number {
  if (d.memories.length === 0) return 0
  const doc = loadStore(s)
  const known = new Set(doc.records.map((r) => r.fingerprint))
  const now = new Date().toISOString()
  let written = 0
  for (const m of d.memories) {
    const fp = fingerprint(normalizeText(m.text))
    if (known.has(fp)) continue
    known.add(fp)
    doc.records.push({
      id: fp + "-" + Date.now(),
      text: m.text,
      tags: m.tags,
      importance: m.importance,
      kinds: d.kinds,
      sessionId: str(ev.sessionId),
      turnId: str(ev.turnId),
      createdAt: now,
      fingerprint: fp,
    })
    written++
  }
  if (written > 0) saveStore(s, doc)
  return written
}

// review 是驱动调用的服务方法:一次回顾 = 一次模型判定 + 可能的写入。
function review(ctx: Ctx, s: Settings, payload: TurnEnd): ReviewResult {
  const skip = (reason: string): ReviewResult => ({ action: "skip", written: 0, reason, kinds: [] })
  if (!s.enabled) return skip("disabled")
  if (str(payload.state) !== "done") return skip("aborted")
  const user = str(payload.userText).trim()
  const assistant = str(payload.assistantText).trim()
  if (user === "" || assistant === "") return skip("empty")
  const total = runes(user) + runes(assistant)
  if (total < s.minChars) return skip("too-short")

  const transcript = [
    "【本轮对话】",
    "用户：" + clip(user, s.maxTranscriptChars),
    "助手：" + clip(assistant, s.maxTranscriptChars),
    "（本轮工具调用 " + String(Number(payload.toolCalls) || 0) + " 次）",
  ].join("\n")
  const system = SYSTEM_PROMPT.replace("{maxMemories}", String(s.maxMemories))
  const messages = [
    { role: "system", content: [{ kind: "text", text: system }] },
    { role: "user", content: [{ kind: "text", text: transcript }] },
  ]
  let out: any
  try {
    out = complete(messages, { model: s.model, maxTokens: s.maxTokens })
  } catch (err) {
    ctx.log("回顾失败:模型调用出错: " + String(err))
    return skip("llm-error: " + String(err).slice(0, 200))
  }
  const decision = parseDecision(str(out && out.text), s)
  if (decision === null) {
    ctx.log("回顾失败:模型没有给出可解析的 JSON")
    return skip("bad-json")
  }
  if (decision.action === "skip" || decision.memories.length === 0) {
    return { action: "skip", written: 0, reason: decision.reason, kinds: decision.kinds }
  }
  let written = 0
  try {
    written = remember(s, payload, decision)
  } catch (err) {
    ctx.log("回顾失败:写入记忆出错: " + String(err))
    return skip("write-error")
  }
  ctx.log("回顾:写入 " + String(written) + " 条 " + decision.kinds.join("/") + " — " + decision.reason)
  return { action: "remember", written, reason: decision.reason, kinds: decision.kinds }
}

// 召回:只把与最后一条用户消息有词面重叠的记忆注入请求;没有重叠就不注入,
// 避免每轮都塞一份无关的回顾。
function lastUserText(messages: any[]): string {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i]
    if (!m || m.role !== "user") continue
    if (typeof m.text === "string") return m.text
    const blocks = Array.isArray(m.content) ? m.content : []
    let out = ""
    for (const b of blocks) if (b && typeof b.text === "string") out += b.text
    if (out.trim() !== "") return out
  }
  return ""
}

function tokens(text: string): string[] {
  const out: string[] = []
  const lower = text.toLowerCase()
  for (const w of lower.match(/[a-z0-9_]{2,}/g) || []) out.push(w)
  const cjk = (text.match(/[\u4e00-\u9fff]+/g) || []).join("")
  for (let i = 0; i + 2 <= cjk.length; i++) out.push(cjk.slice(i, i + 2))
  return out
}

function scoreRecord(r: Record, query: string[]): number {
  if (query.length === 0) return 0
  const body = r.text.toLowerCase()
  let hits = 0
  for (const t of query) {
    if (body.indexOf(t) >= 0) hits++
  }
  for (const tag of r.tags) {
    const t = tag.toLowerCase()
    for (const q of query) if (q === t || (t.length >= 2 && q.indexOf(t) >= 0)) hits += 2
  }
  const coverage = hits / query.length
  return coverage + (r.importance / 5) * 0.2
}

function recallText(s: Settings, userText: string): string {
  const doc = loadStore(s)
  if (doc.records.length === 0) return ""
  const query = tokens(userText)
  const scored = doc.records
    .map((r) => ({ r, score: scoreRecord(r, query) }))
    .filter((x) => x.score >= s.recallMinScore)
    .sort((x, y) => y.score - x.score)
    .slice(0, s.recallLimit)
  if (scored.length === 0) return ""
  const lines = [MARKER + "以下是以前对话里留下的、与当前问题相关的记忆:"]
  let used = lines[0].length
  for (const x of scored) {
    const line = "- " + x.r.text
    if (used + line.length > s.recallMaxChars) break
    lines.push(line)
    used += line.length + 1
  }
  return lines.join("\n")
}

export function apply(ctx: Ctx, config?: Config): void {
  const s = normalizeConfig(config)
  const run = (payload: TurnEnd): ReviewResult => review(ctx, s, payload || {})
  ctx.provide(SERVICE, { review: run })
  // 一轮结束后触发回顾:事件立即返回(内核监听器只有 2s),回顾在任务预算里跑。
  // 中止的一轮由 review 自己跳过(state !== "done")。
  if (ctx.on) {
    ctx.on("agent/turn-end", (payload: TurnEnd) => run(payload), {
      background: true,
      timeoutMs: s.timeoutMs,
    })
  }
  if (s.recall && ctx.waterfall) {
    // 优先级 90(最内层)+ 后序注入(先 next 再改写)⇒ 召回段落在请求**最末尾**:
    // 在记忆召回(120)、后台结果(150)、时间(250)之前。这几块都是「换个问法就变」
    // 的内容,只有排在历史对话之后,变化才只废掉自身之后的一小段。
    //
    // 不能放回头部(insertSystemSection):召回按当前问题算,每个新问题都会让
    // 第 1 条 system 之后的内容(技能清单、工具索引与整段历史)一起重算,等于
    // 每轮从第 0 个 token 就失配。见 docs/retrospect.md §3。
    ctx.waterfall(
      "llm/request",
      (req: any, next: (v: any) => any) => {
        const out = next(req)
        try {
          const base = out !== null && typeof out === "object" ? out : req
          if (base === null || typeof base !== "object") return out
          const messages = Array.isArray(base.messages) ? base.messages : null
          if (messages === null) return out
          const query = lastUserText(messages)
          if (query !== "") {
            const text = recallText(s, query)
            if (text !== "") appendSystemSection(messages, MARKER, text)
          }
        } catch (err) {
          ctx.log("回顾召回失败: " + String(err))
        }
        return out
      },
      90,
    )
  }
  ctx.log("回顾已装配:" + s.path)
}
