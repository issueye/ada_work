// time-inject:在每次模型调用前把「当前时间」并入 system prompt。
//
// 为什么走 llm/request waterfall 而不是往 session 里写事件:时间属于派生数据,
// 每轮都该是新的;写进会话事实会让 replay/resume 读到过期的时钟(与
// policy/context-inject 同一口径:只改写请求,不阻断,不落盘)。
//
// 为什么用 UTC 取数再手算偏移:宿主 JS 引擎不必实现完整的本地时区栈,
// getUTC* 是所有实现都认的形态;偏移可以用配置钉死,不依赖机器时区。

import { appendSystemSection } from "ada:prompt"

type Ctx = {
  log: (msg: string) => void
  waterfall: (event: string, h: (input: any, next: (v: any) => any) => any, priority?: number) => void
  emit: (event: string, payload: any) => void
}

type Config = {
  title?: string
  includeSeconds?: boolean
  utcOffsetMinutes?: number
  // position: "tail"(默认,放请求最末尾)或 "inline"(插在第一条 system 之后)。
  position?: string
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

// placeTime 把时间块放到请求的**最末尾**,并去重。
//
// 为什么放在最后(而不是并进第一条 system,也不插在 system 区):提示词缓存是**前缀
// 缓存**——命中长度 = 从第 0 个 token 到第一个不同 token。时间默认每分钟变一次
// (开秒后每秒),只要它出现在对话之前,整段对话都会跟着重算;放在最后,稳定的
// system + 技能清单 + 工具索引 + **整段历史对话**全部继续命中,每轮只多算这一小块。
//
// 形态上是一条独立的 system 消息(不是并进别的 system):请求里的消息区本来就有
// system 块(技能/工具索引/工作区上下文),多一条不改变各家端点的处理方式;
// 若某个端点不接受尾部 system,把配置 `position` 设为 "inline" 退回「插在第一条
// system 之后」的旧位置。
//
// 去重与定位由 ada:prompt 统一(appendSystemSection 原位替换 / appendSystemSection
// 追加末尾),时间、记忆召回、后台结果因此共用同一套语义,位置不漂移、不叠段。
function placeTime(messages: Message[], body: string, marker: string, tail: boolean): Message[] {
  if (tail) {
    appendSystemSection(messages, marker, body)
    return messages
  }
  for (let i = 0; i < messages.length; i++) {
    const m = messages[i]
    if (!m || m.role !== "system" || !Array.isArray(m.content)) continue
    const at = injectedIndex(m.content, marker)
    if (at < 0) continue
    const kept: Block[] = m.content.slice()
    kept[at] = { kind: "text", text: body }
    messages[i] = { role: "system", content: kept }
    return messages
  }
  const at = messages.length > 0 && messages[0] && messages[0].role === "system" ? 1 : 0
  messages.splice(at, 0, { role: "system", content: [{ kind: "text", text: body }] })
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

  // 250 + 后序注入(先 next 再注入)= 整条请求的**最后一块**。
  //
  // waterfall 里数值大的先执行;而「先 next、后注入」的处理器,其注入发生在更内层
  // 之后(执行顺序与优先级相反)。两条合起来:优先级最大 → 包在最外层 → 它的注入
  // 最后发生 → 追加到末尾。时间是最易变的一块(多步工具循环跨过整分钟也会变),
  // 所以它必须是最后一个,保证前面的 system / 技能 / 工具索引 / 整段历史对话
  // 都留在缓存前缀里。
  const tail = (typeof config?.position === "string" ? config.position.trim() : "") !== "inline"
  ctx.waterfall(EVENT_REQUEST, (input: any, next: (v: any) => any) => {
    // 先让内层处理:它们可能改写 messages(技能/工具索引/记忆召回),
    // 时间要落在它们之后。
    const out = next(input)
    const req = out !== null && typeof out === "object" ? out : input
    if (req === null || typeof req !== "object" || !Array.isArray(req.messages)) {
      return out // 不是补全请求:原样放行,注入失败不该让整轮失败
    }
    const east = pinned === null ? systemEastMinutes() : pinned
    const body = marker + "\n" + formatNow(east, includeSeconds)
    req.messages = placeTime(req.messages, body, marker, tail)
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
    return out
  }, 250)
}
