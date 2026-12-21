// session-stats:把会话事件投影成轮次/消息/工具/当前上下文估算。
//
// 它不写 session,只消费事件;`agent-loop`、compaction 与 UI 都通过
// `Session.Project("turn-stats")` 读同一份派生状态。
// 投影通过 bridge 的 `session.projection` 适配器注册进 seam/session 的
// ProjectionRegistry(见 docs/plugin-authoring.md)。

const SERVICE = "session.projection"
const PROJECTION_NAME = "turn-stats"
// v2: tokens 从「跨调用累计估算」改为「当前实时上下文」；旧检查点必须整体重放。
const PROJECTION_VERSION = 2

type Ctx = {
  log: (msg: string) => void
  provide: (name: string, value: unknown) => void
}

type Stats = {
  turns: number
  messages: number
  toolCalls: number
  tokens: number
  compactedTokens: number
  lastSeq: number
  compactedTo: number
}

// utf8Len 数 UTF-8 字节数(仅用于保持与 Go 侧字符口径一致的辅助估算)。
function runeCount(s: string): number {
  let n = 0
  for (const _ch of s) n++
  return n
}

// estimateTokens 是「4 个 UTF-8 字符 ≈ 1 token」的保守估算,与 Go 版一致。
function estimateTokens(s: string): number {
  const n = runeCount(s)
  if (n === 0) return 0
  return Math.floor((n + 3) / 4)
}

function tokensBlocks(content: any): number {
  if (!Array.isArray(content)) return 0
  let total = 0
  for (const b of content) {
    if (b && b.kind === "text" && typeof b.text === "string") total += estimateTokens(b.text)
  }
  return total
}

function tokensMessage(m: any): number {
  if (!m || !Array.isArray(m.content)) return 0
  return tokensBlocks(m.content)
}

// dataOf 取事件 data;事件经 JSON 边界后 data 已是对象,也容忍字符串形式。
// 数组/标量按 Go Unmarshal 进结构体失败处理(返回 null)。
function dataOf(ev: any): any {
  if (!ev) return null
  const d = ev.data
  if (d === undefined || d === null) return null
  if (typeof d === "string") {
    try {
      const parsed = JSON.parse(d)
      return parsed !== null && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : null
    } catch (_err) {
      return null
    }
  }
  return typeof d === "object" && !Array.isArray(d) ? d : null
}

function num(v: any): number {
  return typeof v === "number" && Number.isFinite(v) ? v : 0
}

function toStats(state: any): Stats {
  const s = state !== null && typeof state === "object" && !Array.isArray(state) ? state : {}
  return {
    turns: num(s.turns),
    messages: num(s.messages),
    toolCalls: num(s.toolCalls),
    tokens: num(s.tokens),
    compactedTokens: num(s.compactedTokens),
    lastSeq: num(s.lastSeq),
    compactedTo: num(s.compactedTo),
  }
}

// applyEvent 是纯函数:不改传入 state,返回 {state, changed}。
function applyEvent(state: any, ev: any): { state: Stats; changed: boolean } {
  const cur = toStats(state)
  const next: Stats = { ...cur }
  let changed = false
  const type = ev && typeof ev.type === "string" ? ev.type : ""
  switch (type) {
    case "turn/start":
      next.turns += 1
      changed = true
      break
    case "user/message": {
      const m = dataOf(ev)
      if (m !== null) {
        next.messages += 1
        next.tokens += tokensMessage(m)
        changed = true
      }
      break
    }
    case "assistant/message": {
      const p = dataOf(ev)
      if (p !== null) {
        next.messages += 1
        const u = p.usage !== null && typeof p.usage === "object" ? p.usage : {}
        const inTok = num(u.inputTokens)
        const outTok = num(u.outputTokens)
        // 每次模型调用的 input 已包含完整提示前缀，output 是刚生成的续写；两者之和
        // 就是此刻模型上下文的真实占用，用它校准/覆盖此前的事件估算，绝不跨调用累加。
        if (inTok > 0 || outTok > 0) next.tokens = inTok + outTok
        else next.tokens += tokensMessage(p.message)
        changed = true
      }
      break
    }
    case "tool/call":
      next.toolCalls += 1
      changed = true
      break
    case "tool/result": {
      const p = dataOf(ev)
      if (p !== null) {
        next.tokens += tokensBlocks(p.result && p.result.content)
        changed = true
      }
      break
    }
    case "compact/summary": {
      const p = dataOf(ev)
      if (p !== null) {
        const rawUpTo = p.upTo === undefined || p.upTo === null ? 0 : Number(p.upTo)
        if (Number.isFinite(rawUpTo) && rawUpTo >= next.compactedTo) {
          next.compactedTo = rawUpTo
          next.compactedTokens += Number(p.tokens) || 0
          // 压缩后旧前缀不再进入模型；以摘要文本重置估算，随后的事件继续累加，
          // 下一次真实模型调用会再用 input+output 校准。
          next.tokens = estimateTokens(typeof p.summary === "string" ? p.summary : "")
          changed = true
        }
      }
      break
    }
  }
  if (!changed) return { state: cur, changed: false }
  const seq = ev && typeof ev.seq === "number" ? ev.seq : 0
  if (seq > next.lastSeq) next.lastSeq = seq
  return { state: next, changed: true }
}

// tokenCount 供 agent-loop 的上下文阈值判断：返回当前仍在模型上下文里的估算，
// 已压缩前缀不再计入；真实 usage 到达时以单次 input+output 覆盖。
function tokenCount(state: any): number {
  const s = toStats(state)
  return s.tokens < 0 ? 0 : s.tokens
}

// compactedToSeq 对应 Go 侧 Stats.CompactedToSeq():已压缩边界的事件 seq。
function compactedToSeq(state: any): number {
  return toStats(state).compactedTo
}

// applyMany 把一批事件一次折叠进状态:长会话首屏重放时,逐条走 JSON 边界
// 会让每次 Project 变成 N 次跨语言往返。实现只是在本进程内循环 applyEvent,
// 与逐条路径完全等价(逐条时 bridge 也是同一个纯函数)。
function applyMany(state: any, events: any): { state: Stats; changed: boolean } {
  let cur = state
  let changedAny = false
  if (!Array.isArray(events)) return { state: toStats(state), changed: false }
  for (const ev of events) {
    const step = applyEvent(cur, ev)
    if (step.changed) {
      cur = step.state
      changedAny = true
    }
  }
  return { state: toStats(cur), changed: changedAny }
}

export function apply(ctx: Ctx): void {
  ctx.log("session-stats(ts) 装配完成(projection=" + PROJECTION_NAME + ")")
  ctx.provide(SERVICE, {
    name: PROJECTION_NAME,
    version: PROJECTION_VERSION,
    apply: applyEvent,
    applyMany,
    tokenCount,
    compactedToSeq,
  })
}
