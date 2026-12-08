// time-inject:在每次模型调用前把「当前时间」并入 system prompt。
//
// 为什么走 llm/request waterfall 而不是往 session 里写事件:时间属于派生数据,
// 每轮都该是新的;写进会话事实会让 replay/resume 读到过期的时钟(与
// policy/context-inject 同一口径:只改写请求,不阻断,不落盘)。
//
// 为什么用 UTC 取数再手算偏移:宿主 JS 引擎不必实现完整的本地时区栈,
// getUTC* 是所有实现都认的形态;偏移可以用配置钉死,不依赖机器时区。
type Ctx = {
  log: (msg: string) => void
  waterfall: (event: string, h: (input: any, next: (v: any) => any) => any, priority?: number) => void
  emit: (event: string, payload: any) => void
}

type Config = {
  title?: string
  includeSeconds?: boolean
  utcOffsetMinutes?: number
}

type Block = { kind: string; text: string }
type Message = { role: string; content?: Block[] }

const EVENT_REQUEST = "llm/request"
// EVENT_UPDATE 是控制层的流式更新通道:借它把「已注入上下文」报给宿主展示。
// 宿主只展示,不会再 session/inject 一次——正文已经在这次请求里了。
const EVENT_UPDATE = "control/update"
const KIND_CONTEXT_INJECTED = "context/injected"
const DEFAULT_TITLE = "当前时间"
const WEEKDAYS = ["星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"]

function pad2(n: number): string {
  return n < 10 ? "0" + String(n) : String(n)
}

// offsetLabel 按「东为正」的分钟数给出日常写法(北京是 +480 → UTC+08:00)。
function offsetLabel(eastMinutes: number): string {
  const sign = eastMinutes >= 0 ? "+" : "-"
  const abs = Math.abs(eastMinutes)
  return "UTC" + sign + pad2(Math.floor(abs / 60)) + ":" + pad2(abs % 60)
}

// 机器时区相对 UTC 的偏移,按「东为正」归一(Date.getTimezoneOffset 的符号与习惯相反)。
function systemEastMinutes(): number {
  return -new Date().getTimezoneOffset()
}

// formatNow 用 UTC 取数再按东偏移平移,得到当地「墙上时间」。
function formatNow(eastMinutes: number, includeSeconds: boolean): string {
  const d = new Date(Date.now() + eastMinutes * 60_000)
  const ymd = [
    String(d.getUTCFullYear()),
    pad2(d.getUTCMonth() + 1),
    pad2(d.getUTCDate()),
  ].join("-")
  const hm = pad2(d.getUTCHours()) + ":" + pad2(d.getUTCMinutes())
  const time = includeSeconds ? hm + ":" + pad2(d.getUTCSeconds()) : hm
  const weekday = WEEKDAYS[d.getUTCDay()] || ""
  return ymd + " " + time + " " + weekday + " " + offsetLabel(eastMinutes)
}

// isInjected 判断某个文本块是不是注入段(重试时不能把时间叠成好几段)。
// 判据只用标题行,不看时间值:时间每轮都变,值不可比。
function isInjected(block: Block, marker: string): boolean {
  if (!block || typeof block.text !== "string") return false
  return block.text.replace(/^[\s]+/, "").indexOf(marker) === 0
}

// injectedIndex 返回注入段在 content 里的下标,用于保持位置稳定;没有则 -1。
function injectedIndex(content: Block[], marker: string): number {
  for (let i = 0; i < content.length; i++) {
    if (isInjected(content[i], marker)) return i
  }
  return -1
}

// mergeSystem 把时间并进第一条 system 消息;没有 system 消息时前置一条。
//
// 并进同一条而不是再插一条:有的 OpenAI 兼容端点对多条 system 的拼接方式不一致,
// 单条 system 是各家都认的形态。
function mergeSystem(messages: Message[], body: string, marker: string): Message[] {
  const idx = messages.findIndex((m) => m && m.role === "system")
  if (idx < 0) {
    const head: Message = { role: "system", content: [{ kind: "text", text: body }] }
    return [head].concat(messages)
  }
  const cur = messages[idx]
  const src: Block[] = Array.isArray(cur.content) ? cur.content : []
  const at = injectedIndex(src, marker)
  const kept: Block[] = src.filter((b) => !isInjected(b, marker))
  // 原本有注入段就放回原位,否则追加到末尾:位置稳定,内容不会每轮往后漂。
  const pos = at < 0 ? kept.length : Math.min(at, kept.length)
  const text = (pos > 0 ? "\n\n" : "") + body
  kept.splice(pos, 0, { kind: "text", text: text })
  messages[idx] = { role: "system", content: kept }
  return messages
}

export function apply(ctx: Ctx, config?: Config): void {
  const title = typeof config?.title === "string" && config.title.trim() !== "" ? config.title.trim() : DEFAULT_TITLE
  const includeSeconds = config?.includeSeconds !== false
  const pinned = typeof config?.utcOffsetMinutes === "number" && isFinite(config.utcOffsetMinutes)
    ? Number(config.utcOffsetMinutes)
    : null

  const marker = "## " + title

  ctx.log(
    "time-inject 装配完成(标题=" + title +
      ",时区=" + (pinned === null ? "跟随机器 " + offsetLabel(systemEastMinutes()) : offsetLabel(pinned)) + ")",
  )

  // 50:时间是最轻的附加信息,放在所有上下文注入之后。
  ctx.waterfall(EVENT_REQUEST, (input: any, next: (v: any) => any) => {
    const req = input
    if (req === null || typeof req !== "object" || !Array.isArray(req.messages)) {
      return next(input) // 不是补全请求:原样放行,注入失败不该让整轮失败
    }
    const east = pinned === null ? systemEastMinutes() : pinned
    const body = marker + "\n" + formatNow(east, includeSeconds)
    req.messages = mergeSystem(req.messages, body, marker)
    // 上报给宿主,让这次注入在聊天里显示成「上下文注入 · 当前时间」。
    // 只上报、不阻断:上报失败(宿主不支持该扩展)不影响注入本身。
    const sessionId = typeof req.sessionId === "string" ? req.sessionId : ""
    if (sessionId !== "") {
      try {
        ctx.emit(EVENT_UPDATE, {
          sessionId: sessionId,
          turnId: typeof req.turnId === "string" ? req.turnId : "",
          kind: KIND_CONTEXT_INJECTED,
          data: { source: title, text: body },
        })
      } catch (e) {
        // 上报是展示层能力,失败不让整轮失败。
      }
    }
    return next(req)
  }, 50)
}
