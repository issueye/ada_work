// compaction-basic:把较早的会话事件折叠成一条摘要。
//
// 它不删除历史:只让宿主调用 session.Compact 追加 `compact/summary`;
// agent-loop 的 render 按投影边界跳过旧事件。第一版摘要由事件文本确定性地拼接,
// 不调用模型;useModel=true 时调用一次模型,失败回退确定性摘要。
//
// 与 Go 版的分工:TS 侧只决定「折叠到哪(upTo)」与摘要正文/事件/token 估算;
// 读事件与追加 compact/summary 由 bridge 的 compaction 适配器完成
// (session 是 Go 接口,不进 JSON 边界)。

import { complete } from "ada:llm"

const SERVICE = "compaction"
const DEFAULT_KEEP_RECENT = 8
const DEFAULT_MAX_RUNE = 4096
const LINE_MAX_RUNE = 240

type Ctx = {
  log: (msg: string) => void
  provide: (name: string, value: unknown) => void
}

type Config = {
  keepRecent?: number
  maxSummaryRune?: number
  useModel?: boolean
  model?: string
}

type Settings = {
  keepRecent: number
  maxRunes: number
  useModel: boolean
  model: string
}

function intOf(v: any, field: string): number {
  if (typeof v !== "number" || !Number.isFinite(v) || !Number.isInteger(v)) {
    throw new Error("compaction-basic: " + field + " 必须是整数")
  }
  return v
}

function normalizeConfig(config?: any): Settings {
  const c = config || {}
  let keepRecent = c.keepRecent === undefined || c.keepRecent === null ? 0 : intOf(c.keepRecent, "keepRecent")
  if (keepRecent < 2) keepRecent = DEFAULT_KEEP_RECENT
  let maxRunes = c.maxSummaryRune === undefined || c.maxSummaryRune === null ? 0 : intOf(c.maxSummaryRune, "maxSummaryRune")
  if (maxRunes <= 0) maxRunes = DEFAULT_MAX_RUNE
  let useModel = false
  if (c.useModel !== undefined && c.useModel !== null) {
    if (typeof c.useModel !== "boolean") throw new Error("compaction-basic: useModel 必须是布尔值")
    useModel = c.useModel
  }
  let model = ""
  if (c.model !== undefined && c.model !== null) {
    if (typeof c.model !== "string") throw new Error("compaction-basic: model 必须是字符串")
    model = c.model
  }
  return { keepRecent, maxRunes, useModel, model }
}

// utf8Len 数 UTF-8 字节数:与 Go 的 len/Builder.Len 口径一致。
function utf8Len(s: string): number {
  let n = 0
  for (const ch of s) {
    const c = ch.codePointAt(0) as number
    if (c < 0x80) n += 1
    else if (c < 0x800) n += 2
    else if (c < 0x10000) n += 3
    else n += 4
  }
  return n
}

function runeCount(s: string): number {
  let n = 0
  for (const _ch of s) n++
  return n
}

// estimateTokens 与 core/session-stats 的估算口径一致:4 个 UTF-8 字符 ≈ 1 token。
function estimateTokens(s: string): number {
  const n = runeCount(s)
  if (n === 0) return 0
  return Math.floor((n + 3) / 4)
}

// dataOf 取事件 data(JSON 对象);事件经 JSON 边界后 data 已是对象,
// 也容忍字符串形式。
function dataOf(ev: any): any {
  if (!ev) return null
  if (typeof ev.data === "string") {
    try {
      return JSON.parse(ev.data)
    } catch (_err) {
      return null
    }
  }
  return ev.data !== null && typeof ev.data === "object" ? ev.data : null
}

// messageText 对应 Go 的 llm.Message.Text():只拼文本块。
function messageText(m: any): string {
  if (!m || !Array.isArray(m.content)) return ""
  let out = ""
  for (const b of m.content) {
    if (b && b.kind === "text" && typeof b.text === "string") out += b.text
  }
  return out
}

function tokensBlocks(content: any): number {
  if (!Array.isArray(content)) return 0
  let total = 0
  for (const b of content) {
    if (b && b.kind === "text" && typeof b.text === "string") total += estimateTokens(b.text)
  }
  return total
}

// appendLine 对齐 Go 的 appendLine:每条 240 字截断,超出预算就跳过。
function appendLine(out: string, role: string, text: string, maxRunes: number): string {
  text = text.trim()
  if (text === "") return out
  if (runeCount(text) > LINE_MAX_RUNE) {
    text = Array.from(text).slice(0, LINE_MAX_RUNE).join("") + "…"
  }
  const line = role + ": " + text
  if (utf8Len(out) + runeCount(line) + 1 > maxRunes) return out
  return out + line + "\n"
}

// summary 拼早期对话的确定性摘要,只取 user/message 与 assistant/message。
function summary(events: any[], after: number, maxRunes: number): string {
  let out = ""
  for (const ev of events) {
    if (typeof ev.seq === "number" && ev.seq <= after) continue
    if (ev.type === "user/message") {
      const m = dataOf(ev)
      if (m) out = appendLine(out, "user", messageText(m), maxRunes)
    } else if (ev.type === "assistant/message") {
      const p = dataOf(ev)
      if (p && p.message) out = appendLine(out, "assistant", messageText(p.message), maxRunes)
    }
    if (utf8Len(out) >= maxRunes) break
  }
  return out.trim()
}

// tokens 估算 events[:cut] 中未压缩部分的 token,与 Go 版口径一致。
function tokens(events: any[], after: number): number {
  let total = 0
  for (const ev of events) {
    if (typeof ev.seq === "number" && ev.seq <= after) continue
    if (ev.type === "user/message") {
      const m = dataOf(ev)
      if (m) total += tokensBlocks(m.content)
    } else if (ev.type === "assistant/message") {
      const p = dataOf(ev)
      if (p) {
        total += tokensBlocks(p.message && p.message.content)
        const u = p.usage || {}
        total += Number(u.inputTokens) || 0
        total += Number(u.outputTokens) || 0
      }
    } else if (ev.type === "tool/result") {
      const p = dataOf(ev)
      if (p && p.result) total += tokensBlocks(p.result.content)
    }
  }
  return total
}

// compactedTo 返回已有摘要里最大的 upTo;下次只压缩它之后的前缀。
function compactedTo(events: any[]): number {
  let out = 0
  for (const ev of events) {
    if (ev.type !== "compact/summary") continue
    const p = dataOf(ev)
    if (p && typeof p.upTo === "number" && p.upTo > out) out = p.upTo
  }
  return out
}

// modelSummary 用一次非流式模型调用改写摘要;失败返回 null 让调用方回退确定性摘要。
async function modelSummary(text: string, model: string): Promise<string | null> {
  try {
    const out: any = await complete(
      [
        {
          role: "system",
          content: [{ kind: "text", text: "你是会话压缩器。只输出摘要,保留事实、决定和未完成事项,不要调用工具。" }],
        },
        { role: "user", content: [{ kind: "text", text: "请总结以下早期对话:\n\n" + text }] },
      ],
      { model, maxTokens: 512 },
    )
    if (out && typeof out.text === "string") return out.text
    return null
  } catch (_err) {
    return null
  }
}

export function apply(ctx: Ctx, config?: Config): void {
  const s = normalizeConfig(config)
  ctx.log("compaction-basic(ts) 装配完成(keepRecent=" + String(s.keepRecent) + ", useModel=" + (s.useModel ? "on" : "off") + ")")
  ctx.provide(SERVICE, {
    async compact(req: any): Promise<any> {
      const events: any[] = req && Array.isArray(req.events) ? req.events : []
      if (events.length <= s.keepRecent) return null
      const cut = events.length - s.keepRecent
      const last = compactedTo(events)
      const prev = events[cut - 1]
      const prevSeq = prev && typeof prev.seq === "number" ? prev.seq : 0
      if (cut <= 0 || prevSeq <= 0 || prevSeq <= last) return null
      let text = summary(events.slice(0, cut), last, s.maxRunes)
      if (text === "") text = "已压缩 " + String(cut) + " 条早期事件"
      if (s.useModel) {
        const fromModel = await modelSummary(text, s.model)
        if (fromModel !== null && fromModel.trim() !== "") text = fromModel
      }
      if (runeCount(text) > s.maxRunes) {
        text = Array.from(text).slice(0, s.maxRunes).join("")
      }
      return {
        upTo: prevSeq,
        source: "core/compaction-basic",
        data: { upTo: prevSeq, summary: text, events: cut, tokens: tokens(events.slice(0, cut), last) },
      }
    },
  })
}
