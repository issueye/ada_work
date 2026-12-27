// compaction-basic:把较早的会话事件折叠成一条摘要。
//
// 它不删除历史:只让宿主调用 session.Compact 追加 `compact/summary`;
// agent-loop 的 render 按投影边界跳过旧事件。摘要默认由事件文本确定性地拼接,
// 不调用模型;useModel=true 时调用一次模型,失败回退确定性摘要。
// useModel 保持默认关(记忆批 B 取舍):自动压缩发生在上下文已满的当口,
// 再加一次模型调用既花 token 又可能在最需要压缩时失败/超时;确定性路径
// 修好后(剥 preamble、留尾部、状态快照、旧摘要只留最新)质量够用,
// 需要模型摘要的用户可手动「摘要」指令或显式开 useModel。
//
// 确定性摘要口径(记忆批 B):
//   - 容量一律按 rune 计(maxSummaryRune 名副其实),不再字节/rune 混算
//     把中文容量压到约 1/3;
//   - user 行先剥宿主 preamble(编排/记忆块/契约/工作台等【…】段与
//     历史恢复包装),只留用户原话——preamble 每轮重注入,进摘要纯占额;
//   - 预算分配:状态快照(最新 plan)优先,其次最新一条旧摘要(只留
//     最新,不叠加),剩余给对话行且**留尾部丢中间**(最近进展比最旧
//     开场白重要),省略处明示条数;
//   - 单条仍截 240 字:摘要是索引不是原文,细节靠工作台/记忆块恢复。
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

// PREAMBLE_MARKERS 是宿主 preamble 各段的开头标记(ada_chat
// turn_lifecycle 注册表 + supervisor 历史恢复包装)。user 事件正文 =
// preamble + "\n\n" + 用户原话;preamble 每轮由宿主重注入(记忆块
// 压缩后还会整块重注入),折进摘要只会占满 240 字截断、把原话挤掉。
const PREAMBLE_MARKERS = [
  "【常驻记忆】", "【记忆块 ·", "【机器人模式】", "【任务契约】",
  "【任务工作台】", "【子任务任务图】", "【单轮预算】", "【编排",
  "【系统注入", "【此前对话摘要", "【最近任务",
  "以下是本会话此前已经发生的对话",
]

// stripPreamble 剥掉 user 文本里的宿主 preamble 段,只留用户原话。
// 段以空行分隔;以标记开头的段整段丢弃。历史恢复包装的
// 「当前用户消息:」之后是原话(可能再带 preamble,递归剥)。
// 剥完为空(整条都是注入)返回空串,调用方跳过该行。
function stripPreamble(text: string): string {
  let body = text.trim()
  const marker = "当前用户消息:"
  const at = body.lastIndexOf(marker)
  if (at >= 0 && body.indexOf("以下是本会话此前已经发生的对话") >= 0) {
    body = body.slice(at + marker.length).trim()
  }
  const kept: string[] = []
  for (const para of body.split(/\n\s*\n/)) {
    const t = para.trim()
    if (t === "") continue
    let injected = false
    for (const m of PREAMBLE_MARKERS) {
      if (t.startsWith(m)) { injected = true; break }
    }
    if (!injected) kept.push(t)
  }
  return kept.join("\n\n").trim()
}

// clipLine 单条截断:摘要是索引不是原文,240 字够认出这条说了什么。
function clipLine(text: string): string {
  const t = text.trim()
  if (runeCount(t) > LINE_MAX_RUNE) {
    return Array.from(t).slice(0, LINE_MAX_RUNE).join("") + "…"
  }
  return t
}

// planSnapshot 把折叠范围内最新一份 plan 拼成状态快照行:plan 本身
// 有 render 注入兜底(跨压缩边界),摘要里再带一份是给「只读摘要」
// 的恢复路径留状态(步状态/证据指针),不带全文。
function planSnapshot(events: any[], after: number): string {
  let latest: any = null
  for (const ev of events) {
    if (typeof ev.seq === "number" && ev.seq <= after) continue
    if (ev.type === "plugin:plan/updated") {
      const p = dataOf(ev)
      if (p && Array.isArray(p.steps)) latest = p
    }
  }
  if (!latest || latest.steps.length === 0) return ""
  const lines: string[] = []
  for (const st of latest.steps) {
    if (!st || typeof st.content !== "string") continue
    let line = "- [" + (typeof st.status === "string" && st.status !== "" ? st.status : "pending") + "] "
    if (typeof st.id === "string" && st.id !== "") line += st.id + " "
    line += clipLine(st.content)
    if (typeof st.evidence === "string" && st.evidence.trim() !== "") {
      line += ";证据:" + clipLine(st.evidence)
    }
    lines.push(line)
  }
  if (lines.length === 0) return ""
  return "【状态快照·plan】\n" + lines.join("\n")
}

// latestSummary 取折叠范围内最新一条旧 compact/summary 的正文:
// 旧摘要只留最新一份并入新摘要,不再多份叠加占额(更旧的已被
// 最新一份覆盖——它生成时就折叠了它们)。
function latestSummary(events: any[], after: number): string {
  let text = ""
  for (const ev of events) {
    if (typeof ev.seq === "number" && ev.seq <= after) continue
    if (ev.type !== "compact/summary") continue
    const p = dataOf(ev)
    if (p && typeof p.summary === "string" && p.summary.trim() !== "") {
      text = p.summary.trim()
    }
  }
  return text
}

// summary 拼确定性摘要。预算(maxRunes,按 rune 计)分配顺序:
// 状态快照 → 最新旧摘要 → 对话行留尾部(丢中间明示省略条数)。
// 对话行只取 user/message(剥 preamble)与 assistant/message。
function summary(events: any[], after: number, maxRunes: number): string {
  const lines: string[] = []
  for (const ev of events) {
    if (typeof ev.seq === "number" && ev.seq <= after) continue
    if (ev.type === "user/message") {
      const m = dataOf(ev)
      if (!m) continue
      const text = stripPreamble(messageText(m))
      if (text !== "") lines.push("user: " + clipLine(text))
    } else if (ev.type === "assistant/message") {
      const p = dataOf(ev)
      if (!p || !p.message) continue
      const text = messageText(p.message).trim()
      if (text !== "") lines.push("assistant: " + clipLine(text))
    }
  }
  const sections: string[] = []
  let budget = maxRunes
  const snap = planSnapshot(events, after)
  if (snap !== "" && runeCount(snap) <= budget) {
    sections.push(snap)
    budget -= runeCount(snap) + 1
  }
  const prev = latestSummary(events, after)
  if (prev !== "") {
    // 旧摘要最多占一半预算:它代表更早历史,但不能挤掉本段尾部进展。
    const cap = Math.floor(budget / 2)
    if (cap > 0) {
      const kept = runeCount(prev) > cap
        ? Array.from(prev).slice(0, cap).join("") + "…"
        : prev
      sections.push("【此前摘要】\n" + kept)
      budget -= runeCount(kept) + 8
    }
  }
  // 对话行留尾部:从最新往前装,装不下的中间/早期行计数明示。
  const tail: string[] = []
  let used = 0
  for (let i = lines.length - 1; i >= 0; i--) {
    const cost = runeCount(lines[i]) + 1
    if (used + cost > budget) break
    tail.unshift(lines[i])
    used += cost
  }
  const omitted = lines.length - tail.length
  if (omitted > 0) {
    tail.unshift("…(中间省略 " + String(omitted) + " 条对话,以下保留最近部分)")
  }
  if (tail.length > 0) sections.push(tail.join("\n"))
  return sections.join("\n").trim()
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
