// tool-result-cap:限制单个工具结果进入模型的字节数。
//
// 为什么必须有上限:工具结果会被写进会话,之后每一次模型请求都带着它。一次
// 200 KB 的文件读取不是「一次多花 200 KB」,而是之后每一轮都多 200 KB——上下文
// 被撑大一个数量级,上游前缀缓存的命中率随之塌下来(实测见 docs/prompt-cache.md)。
//
// 它只改模型看到的内容,不改执行结果本身:Status/Details/Usage 原样保留,
// UI 仍能拿到完整细节。截断用「头 + 省略标记 + 尾」,错误与汇总通常在一头一尾。

const PRIORITY = 250
const DEFAULT_MAX_BYTES = 32 << 10
const MIN_MAX_BYTES = 512
// 大结果本身要跨 JS 边界并用脚本扫描 UTF-8;并发时该单 worker 会排队。
// 默认 2s 会在多路大输出同时收尾时误判超时,给到内核允许的策略上限。
const POST_TIMEOUT_MS = 10_000
// 省略标记的预留空间;标记里的数字最长十位数,320 字节留足了余量。
const MARKER_RESERVE = 320

type Ctx = {
  log: (msg: string) => void
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priorityOrOptions?: number | { priority?: number; timeoutMs?: number }) => void
}

// utf8Len 数的是 UTF-8 字节数:上限与省略标记都以字节为准(对齐 Go 的 len)。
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

// normalize 把上限夹到可用范围:<=0 用默认值,过小抬到下限(否则放不下标记)。
function normalize(v: number): number {
  if (v <= 0) return DEFAULT_MAX_BYTES
  if (v < MIN_MAX_BYTES) return MIN_MAX_BYTES
  return v
}

function normalizeConfig(config?: any): number {
  const c = config !== null && typeof config === "object" ? config : {}
  const raw = c.maxBytes
  if (raw === undefined || raw === null) return DEFAULT_MAX_BYTES
  if (typeof raw !== "number" || !Number.isFinite(raw) || !Number.isInteger(raw)) {
    throw new Error("tool-result-cap: maxBytes 必须是整数")
  }
  return normalize(raw)
}

// cutHead 取前 n 字节,并在字符边界上收口(对齐 Go 的 cutHead)。
function cutHead(s: string, n: number): string {
  if (n >= utf8Len(s)) return s
  if (n <= 0) return ""
  let used = 0
  let out = ""
  for (const ch of s) {
    const size = utf8Len(ch)
    if (used + size > n) break
    out += ch
    used += size
  }
  return out
}

// cutTail 取后 n 字节,并在字符边界上收口(对齐 Go 的 cutTail)。
function cutTail(s: string, n: number): string {
  if (n >= utf8Len(s)) return s
  if (n <= 0) return ""
  const chars = Array.from(s)
  let used = 0
  let start = chars.length
  for (let i = chars.length - 1; i >= 0; i--) {
    const size = utf8Len(chars[i])
    if (used + size > n) break
    used += size
    start = i
  }
  return chars.slice(start).join("")
}

function markerOf(total: number, head: number, tail: number, omitted: number): string {
  return "\n…（结果已截断：原文 " + String(total) + " 字节，保留头 " + String(head) +
    " 与尾 " + String(tail) + " 字节，省略 " + String(omitted) +
    " 字节；需要完整内容请分页读取或缩小范围）\n"
}

// truncate 保留头部与尾部,中间换成省略标记。
// 头尾比例 2:1:文件的尾部常有结论/错误,但头部决定「这是什么」,多留一点更省一次分页。
function truncate(s: string, maxBytes: number): string {
  const total = utf8Len(s)
  let budget = maxBytes - MARKER_RESERVE
  if (budget < Math.floor(maxBytes / 3)) budget = Math.floor(maxBytes / 3)
  let headLen = Math.floor((budget * 2) / 3)
  const tailLen = budget - headLen
  for (;;) {
    const head = cutHead(s, headLen)
    const tail = cutTail(s, tailLen)
    const headBytes = utf8Len(head)
    const tailBytes = utf8Len(tail)
    const omitted = total - headBytes - tailBytes
    const out = head + markerOf(total, headBytes, tailBytes, omitted) + tail
    const outBytes = utf8Len(out)
    if (outBytes <= maxBytes || headLen === 0) return out
    // 标记比预留更长时从头里扣,不牺牲尾部(尾部常带错误与结论)。
    const over = outBytes - maxBytes
    if (over < headLen) headLen -= over
    else headLen = 0
  }
}

// capResult 截断超过上限的文本块;图片/结构化块不动(它们不是「一段正文」)。
function capResult(res: any, maxBytes: number): void {
  if (res === null || typeof res !== "object" || !Array.isArray(res.content)) return
  for (const b of res.content) {
    if (b === null || typeof b !== "object") continue
    if (b.kind !== "text" || typeof b.text !== "string") continue
    if (utf8Len(b.text) <= maxBytes) continue
    b.text = truncate(b.text, maxBytes)
  }
}

export function apply(ctx: Ctx, config?: any): void {
  const maxBytes = normalizeConfig(config)
  ctx.log("tool-result-cap(ts) 装配完成(maxBytes=" + String(maxBytes) + ")")
  ctx.waterfall(
    "tools/post-execute",
    (input: any, next: (v: any) => any) => {
      const out = next(input)
      capResult(out, maxBytes)
      return out
    },
    { priority: PRIORITY, timeoutMs: POST_TIMEOUT_MS },
  )
}
