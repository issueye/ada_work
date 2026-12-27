// retrospect:一轮对话结束后的「回顾与记忆」(TypeScript 主实现)。
//
// 分层(与 AGENTS §3 的决策树一致):
//   - 触发是机制:ctx.on("agent/turn-end", …, { background: true }) 注册后台监听,
//     事件只做一次 JSON 拷贝就返回,判定在插件运行时里按 timeoutMs 预算执行;
//   - 判定是业务:问模型「这一轮值不值得留」,模型只能回 skip 或 remember
//     (归纳/汇总/反思/总结),提示词与规则都在本脚本里;
//   - 存储与召回归宿主的统一记忆(host.memory.*):本插件不写文件、不自己召回。
//     宿主按 agent 会话解析出机器人,只允许写自己的 bot 作用域;下一轮由
//     memory-helper 的 autoRecall 统一注入,不在这里再实现一套词面匹配。
//   - 可复用的做法还可以落成机器人私有技能(host.skill.write):回顾不只记事实,
//     也把「下次遇到同类问题怎么做」写成 SKILL.md,下一轮由技能索引发现。
//
// 没有宿主记忆(纯 CLI 跑 agent)时,第一次触发就跳过并记一行日志:
// 记忆是宿主能力,不能退化成往工作区里写一个没人读的 JSON。
//
// 已知边界:
//   - 事件里的文本已被 agent-loop 截断(每段 4000 字),更长的历史要读
//     ada:session.history,本插件暂不读;
//   - 一次回顾一次模型调用:高频短对话会多花 token,用 minChars 与 enabled 收口。

import { complete } from "ada:llm"
import { caps, invoke } from "ada:host"
import { clip } from "ada:tool"

const SERVICE = "retrospect"
// 允许的回顾类型:归纳(把零散信息归拢成一条事实)、汇总(一段时间做了什么)、
// 反思(哪里做得不好/下次怎么做)、总结(结论与决定)。模型只能在四者里选。
const KINDS = ["归纳", "汇总", "反思", "总结"]
// 记忆标签的上限与宿主一致(memory.write 只收 8 个)。
const MAX_TAGS = 8
// 技能 id 与宿主 skill.write 的目录约束一致:小写字母/数字/连字符,首字符非连字符。
const SKILL_ID_RE = /^[a-z0-9][a-z0-9-]{1,39}$/

type Ctx = {
  log: (msg: string) => void
  provide: (name: string, value: any) => void
  on?: (event: string, handler: (payload: any) => any, options?: { background?: boolean; timeoutMs?: number }) => void
  emit?: (event: string, payload: any) => void
}

type Config = {
  enabled?: boolean
  timeoutMs?: number
  minChars?: number
  maxTranscriptChars?: number
  model?: string
  maxTokens?: number
  maxMemories?: number
  maxMemoryChars?: number
  maxSkills?: number
  maxSkillChars?: number
}

type Settings = {
  enabled: boolean
  timeoutMs: number
  minChars: number
  maxTranscriptChars: number
  model: string
  maxTokens: number
  maxMemories: number
  maxMemoryChars: number
  maxSkills: number
  maxSkillChars: number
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

type Decision = {
  action: "skip" | "remember"
  reason: string
  kinds: string[]
  memories: { text: string; tags: string[]; importance: number; block: string }[]
  skills: { name: string; id: string; description: string; body: string }[]
}

type ReviewResult = {
  action: string
  written: number
  skillsWritten: number
  reason: string
  kinds: string[]
}

const SYSTEM_PROMPT = `你是会话回顾器。读下面一轮对话,判断其中有没有值得留到以后的东西。

只在这些情况留下记忆:
- 用户明确表达的偏好、约束、身份、长期目标;
- 项目里稳定的事实、做过的决定与理由;
- 可复用的经验教训(下次遇到同类问题怎么做);
- 用户纠正、否定你的做法,或明确要求换个做法(以「反思」记);
- 没做完、需要以后跟进的事项。

只有这一轮形成了「以后同类问题可以复用的做法」时才生成技能:排障步骤、
检查清单、固定流程、可复用的命令组合。一次性操作、只对当前文件有效的改动、
产品/需求类结论不要写成技能;技能不是记忆的另一种写法。

不要留:寒暄与客套、一次性的操作、离开这段对话就没意义的细节、
能直接从代码或文件读到的东西、任何密钥或隐私信息。
临时过程一律不进长期记忆:本轮做了什么、工具流水、当前进度、一次性错误
与绕法——那些进任务工作台文件(plan/notes/errors/deliverable),回顾只
沉淀稳定事实与可复用做法;「汇总」也只留跨任务仍成立的结论,不留过程。

每条记忆必须归入一个常驻记忆块 block:
- user:用户偏好、约束、身份、长期目标;
- project:当前项目的稳定事实、决定与约定;
- task:没做完、需要以后跟进的事项(只写事项本身,不写进度过程)。
人格/语气/价值观属于 persona(SOUL.md),只许用户写,回顾不要产出。

只输出一个 JSON 对象,不要输出别的文字,也不要代码块:
{"action":"skip" 或 "remember","reason":"一句话理由","kinds":["归纳"|"汇总"|"反思"|"总结"],
 "memories":[{"text":"一句话记忆","tags":["短标签"],"importance":1到5,"block":"user"|"project"|"task"}],
 "skills":[{"name":"中文短名","id":"英文小写-连字符","description":"什么时候用","body":"Markdown 步骤"}]}

规则:
- action=skip 时 memories 与 skills 都必须是空数组;
- 最多 {maxMemories} 条记忆(每条不超过 {maxMemoryChars} 字)、最多 {maxSkills} 条技能(正文 {minSkillChars}-{maxSkillChars} 字);没有就给空数组;
- 每条记忆要能独立看懂,不出现「上面的对话」「这个文件」这类指代;
- 技能的 id 只能用小写字母/数字/连字符,body 写具体步骤与检查项(不要空泛口号),
  但要能独立看懂,不要引用本会话的临时文件名或密钥;
- importance 默认 3;用户偏好与稳定事实 4;5 只给用户明确要求长期记住/钉死的
  (重要度 5 不淘汰且有上限,滥用会被宿主降级);
- 【已有技能】清单里已有同主题技能时不要再生成(换 id 也不行,宿主会按同主题拒绝);
  确需补充已有技能时也不要生成新技能,宿主没有合并通道,宁可 skip 技能部分;
- 超限条目会被整条丢弃而不是截断:记忆 ≤{maxMemoryChars} 字、技能 name ≤60 字、
  description ≤80 字、body {minSkillChars}-{maxSkillChars} 字,写之前先数好;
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
    // 一次回顾的总预算(模型 + 写记忆);后台监听的上限是 120s。
    timeoutMs: num(c.timeoutMs, 120_000, 1_000, 120_000),
    minChars: num(c.minChars, 200, 0, 20000),
    // 每段上限与 agent-loop 事件截断对齐(每段 4000 字):配得再大也拿不到更多。
    maxTranscriptChars: num(c.maxTranscriptChars, 4000, 200, 4000),
    model: typeof c.model === "string" ? c.model.trim() : "",
    // 推理模型把 reasoning 也计入输出预算:320 常被思考吃光，content 变成空或
    // 截断的 JSON。默认 4096；这是分类/抽取任务，不需要更大的文本预算。
    maxTokens: num(c.maxTokens, 4096, 32, 4096),
    maxMemories: num(c.maxMemories, 3, 1, 8),
    // 单条上限与宿主记忆块条目上限对齐(300 字):超了宿主会拒写,
    // 回顾产出必须先在这里收口,不能指望宿主截断。
    maxMemoryChars: num(c.maxMemoryChars, 300, 20, 300),
    maxSkills: num(c.maxSkills, 1, 0, 2),
    // 正文与记忆、推理 token 共享同一个输出预算;3000 字加上 3 条记忆很容易
    // 把 4096 吃满。1200 字足够写一段可复用步骤,也给推理留出余量。
    maxSkillChars: num(c.maxSkillChars, 1200, 120, 3000),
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

function normalizeText(s: string): string {
  return s.replace(/[\s\u3000]+/g, " ").trim()
}

// parseDecision 只认「对象里带 action」这一种形状:模型多写几句解释也能救回来,
// 但 action 非法就直接当失败,避免把一段散文当成记忆写进去。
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
        ? m.tags.filter((t: any) => typeof t === "string" && t.trim() !== "").map((t: string) => t.trim()).slice(0, MAX_TAGS)
        : []
      // block 只认三块;非法/缺失按空处理,宿主走统一记忆 Store 旧路,
      // 不把一条好记忆因为分类缺失丢掉。persona 永远不产出。
      const block = ["user", "project", "task"].indexOf(str(m.block).trim()) >= 0 ? str(m.block).trim() : ""
      // 超限整条丢弃不截断(批 C):截断的半句话进常驻记忆比不记更糟。
      if (runes(text) > s.maxMemoryChars) continue
      memories.push({ text, tags, importance, block })
    }
  }
  const skills: Decision["skills"] = []
  if (action === "remember" && s.maxSkills > 0 && Array.isArray(raw.skills)) {
    for (const sk of raw.skills) {
      if (skills.length >= s.maxSkills) break
      if (!sk || typeof sk !== "object") continue
      const name = normalizeText(str(sk.name))
      if (name === "" || runes(name) > 60) continue
      let id = str(sk.id).trim().toLowerCase()
      if (id === "") id = deriveSkillID(name)
      if (!SKILL_ID_RE.test(id)) continue
      // 描述会进入下一轮的技能索引(系统区),按纯文本短句收口,不让它变成
      // 跨轮指令通道;正文仍只在 skill_show 时按需读取。
      const description = normalizeText(str(sk.description))
      if (description === "" || runes(description) > 80) continue
      // 正文保留换行:它是给人读的步骤,不是一句话记忆。
      // 超限整条丢弃不截断(批 C):截断的技能步骤缺尾巴,照做会出错。
      const body = str(sk.body).trim()
      if (runes(body) < 120 || runes(body) > s.maxSkillChars) continue
      skills.push({ name, id, description, body })
    }
  }
  return { action, reason: str(raw.reason).slice(0, 300), kinds, memories, skills }
}

// deriveSkillID 从名称里抽一个合法目录名:全非 ASCII 的名称抽不出结果,
// 此时跳过这条技能,而不是在宿主侧撞出一个随机 id。
function deriveSkillID(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40)
}

// tagsOf 把「回顾类型」并进标签:记忆页与检索都能看出这条是反思还是汇总。
// 类型在前,模型给的短标签在后;去重后截到宿主上限。
function tagsOf(kinds: string[], tags: string[]): string[] {
  const out: string[] = []
  for (const t of (kindList(kinds) || []).concat(tags || [])) {
    const v = String(t).trim()
    if (v === "" || out.indexOf(v) >= 0) continue
    out.push(v)
    if (out.length >= MAX_TAGS) break
  }
  return out
}

function kindList(kinds: string[] | undefined): string[] {
  return Array.isArray(kinds) ? kinds : []
}

// writeMemory 走 host.memory.write:宿主按当前会话解析机器人并强制 bot 作用域,
// 同一份正文重复写会返回 deduped=true(只更新重要度/标签),所以不需要本地去重表。
function writeMemory(m: Decision["memories"][number], kinds: string[]): boolean {
  const res: any = invoke("memory.write", {
    text: m.text,
    tags: tagsOf(kinds, m.tags),
    importance: m.importance,
    // 分层落块:宿主按 block 写常驻记忆块并 enforce 容量/淘汰;
    // block 为空走统一记忆 Store。origin 让审计来源记「回顾」。
    block: m.block,
    origin: "retrospect",
  })
  return !(res && res.deduped === true)
}

// writeSkill 走 host.skill.write:宿主按会话解析机器人,只写自己的私有技能目录;
// 同名目录已存在时宿主返回 existing,不覆盖用户已有内容。
function writeSkill(sk: Decision["skills"][number]): { written: boolean; existing: boolean } {
  const res: any = invoke("skill.write", {
    name: sk.name,
    id: sk.id,
    description: sk.description,
    body: sk.body,
  })
  return { written: Number(res && res.written) > 0, existing: Number(res && res.existing) > 0 }
}

// hostHasMemory 在装配期确认宿主真的有统一记忆:纯 CLI 没有 host 扩展,
// 此时关掉回顾,而不是每轮都发一次注定失败的模型调用。
function hostHasExtension(name: string): boolean {
  try {
    const c: any = caps()
    const ext = Array.isArray(c && c.extensions) ? c.extensions : []
    return ext.indexOf(name) >= 0
  } catch (_err) {
    return false
  }
}

function hostHasMemory(): boolean { return hostHasExtension("memory") }

// existingSkillsText 拉已有技能清单(id/名称/描述)拼成判定上下文:
// 回顾不再盲判定——同主题已有技能时模型应 skip 技能部分,宿主
// 落盘前还会按同主题近重复兜底拒绝。拉不到(旧宿主/无 skill 扩展)
// 返回空串照常判定,不因清单缺失停掉回顾。
function existingSkillsText(): string {
  if (!hostHasExtension("skill")) return ""
  try {
    const res: any = invoke("skill.list", {})
    const skills = Array.isArray(res && res.skills) ? res.skills : []
    if (skills.length === 0) return ""
    const lines = skills.slice(0, 50).map((sk: any) => {
      const desc = clip(normalizeText(str(sk && sk.description)), 60, "")
      return "- " + str(sk && sk.id) + " " + str(sk && sk.name) + (desc !== "" ? ":" + desc : "")
    })
    return "【已有技能】(同主题不要重复生成)\n" + lines.join("\n")
  } catch (_err) {
    return ""
  }
}

// review 是驱动调用的服务方法:一次回顾 = 一次模型判定 + 若干次记忆写入。
async function review(ctx: Ctx, s: Settings, payload: TurnEnd): ReviewResult {
  const skip = (reason: string): ReviewResult => ({ action: "skip", written: 0, skillsWritten: 0, reason, kinds: [] })
  if (str(payload.state) !== "done") return skip("本轮已中止")
  const user = str(payload.userText).trim()
  const assistant = str(payload.assistantText).trim()
  if (user === "" || assistant === "") return skip("这一轮没有内容")
  const total = runes(user) + runes(assistant)
  if (total < s.minChars) return skip("对话太短(不足 " + String(s.minChars) + " 字)")

  const existing = s.maxSkills > 0 ? existingSkillsText() : ""
  const transcript = [
    "【本轮对话】",
    "用户:" + clip(user, s.maxTranscriptChars),
    "助手:" + clip(assistant, s.maxTranscriptChars),
    "(本轮工具调用 " + String(Number(payload.toolCalls) || 0) + " 次)",
    existing,
  ].filter((x) => x !== "").join("\n")
  const system = SYSTEM_PROMPT
    .replace("{maxMemories}", String(s.maxMemories))
    .replace("{maxSkills}", String(s.maxSkills))
    .replace("{maxMemoryChars}", String(s.maxMemoryChars))
    .replace("{maxSkillChars}", String(s.maxSkillChars))
    .replace("{minSkillChars}", "120")
  const messages = [
    { role: "system", content: [{ kind: "text", text: system }] },
    { role: "user", content: [{ kind: "text", text: transcript }] },
  ]
  let out: any
  try {
    out = await complete(messages, { model: s.model, maxTokens: s.maxTokens })
  } catch (err) {
    ctx.log("回顾失败:模型调用出错: " + String(err))
    return skip("模型调用失败: " + String(err).slice(0, 200))
  }
  const decision = parseDecision(str(out && out.text), s)
  if (decision === null) {
    const finish = str(out && out.finish)
    const used = Number(out && out.usage && out.usage.outputTokens) || 0
    // 有的兼容端点截断时仍报 finish=stop；outputTokens 刚好等于预算才是可靠信号。
    if (finish === "length" || (s.maxTokens > 0 && used >= s.maxTokens)) {
      ctx.log("回顾失败:模型输出被截断(finish=" + finish + ",outputTokens=" + String(used) +
        ",maxTokens=" + String(s.maxTokens) + ")")
      return skip("模型输出被截断(达到 maxTokens=" + String(s.maxTokens) + ")")
    }
    ctx.log("回顾失败:模型没有给出可解析的 JSON(finish=" + finish + ",outputTokens=" + String(used) + ")")
    return skip("模型没有给出可解析的判定")
  }
  if (decision.action === "skip" || (decision.memories.length === 0 && decision.skills.length === 0)) {
    return { action: "skip", written: 0, skillsWritten: 0, reason: decision.reason, kinds: decision.kinds }
  }

  let written = 0
  let failed = ""
  for (const m of decision.memories) {
    try {
      if (writeMemory(m, decision.kinds)) written++
    } catch (err) {
      failed = String(err)
    }
  }
  if (failed !== "") ctx.log("回顾失败:写入宿主记忆出错: " + failed)

  let skillsWritten = 0
  let skillsExisting = 0
  if (decision.skills.length > 0) {
    if (!hostHasExtension("skill")) {
      ctx.log("回顾:跳过技能写入(当前宿主没有 skill 扩展)")
    } else {
      for (const sk of decision.skills) {
        try {
          const res = writeSkill(sk)
          if (res.written) skillsWritten++
          else if (res.existing) skillsExisting++
        } catch (err) {
          failed = String(err)
          ctx.log("回顾:写入技能 " + sk.id + " 出错: " + String(err))
        }
      }
      if (skillsWritten > 0) {
        ctx.log("回顾:生成技能 " + String(skillsWritten) + " 个(" +
          decision.skills.map((x) => x.id).join(", ") + ")")
      } else if (skillsExisting > 0) {
        ctx.log("回顾:技能已存在,未覆盖(" + decision.skills.map((x) => x.id).join(", ") + ")")
      }
    }
  }

  if (written === 0 && skillsWritten === 0) {
    if (failed !== "") return skip("写入记忆失败: " + failed.slice(0, 200))
    if (decision.skills.length > 0 && !hostHasExtension("skill")) return skip("宿主不支持技能写入")
    return skip("这几条已经在记忆里")
  }
  if (written > 0) {
    ctx.log("回顾:写入 " + String(written) + " 条 " + decision.kinds.join("/") + " — " + decision.reason)
  }
  return { action: "remember", written, skillsWritten, reason: decision.reason, kinds: decision.kinds }
}

// reportReview 把这一轮的判定上报给宿主(control/update):
// 桌面把它落成助手消息下的一行,「记住 N 条」和「跳过(原因)」都看得见。
// 只写日志的话,用户会以为回顾没生效——这次排查就卡在「没有记录」上。
function reportReview(ctx: Ctx, payload: TurnEnd, r: ReviewResult): void {
  if (typeof ctx.emit !== "function") return
  const sid = str(payload.sessionId)
  if (sid === "") return
  try {
    ctx.emit("control/update", {
      sessionId: sid,
      turnId: str(payload.turnId),
      kind: "retrospect/result",
      data: { action: r.action, written: r.written, skillsWritten: r.skillsWritten, reason: r.reason, kinds: r.kinds },
    })
  } catch (_err) {
    // 上报是展示层能力:宿主不支持时不影响判定结果。
  }
}

export function apply(ctx: Ctx, config?: Config): void {
  const s = normalizeConfig(config)
  // 宿主能力在第一次触发时才确认:装配发生在 hello 之前,那时反向能力还没声明。
  // 没有宿主记忆就别调模型——换来的东西没有地方落,等于白花 token。
  let warned = false
  const run = async (payload: TurnEnd): Promise<ReviewResult> => {
    if (!s.enabled) return { action: "skip", written: 0, skillsWritten: 0, reason: "disabled", kinds: [] }
    if (str(payload.state) !== "done") {
      ctx.log("回顾:跳过(本轮已中止)")
      return { action: "skip", written: 0, skillsWritten: 0, reason: "本轮已中止", kinds: [] }
    }
    if (!hostHasMemory()) {
      if (!warned) {
        warned = true
        ctx.log("回顾未启用:宿主没有 memory 扩展(记忆是宿主能力)")
      }
      const result = { action: "skip", written: 0, skillsWritten: 0, reason: "当前宿主没有统一记忆", kinds: [] }
      // 界面行照常上报;日志只在首次 warned 时打一行,别每轮刷屏。
      reportReview(ctx, payload, result)
      return result
    }
    const result = await review(ctx, s, payload || {})
    reportReview(ctx, payload, result)
    // 每轮都留一行:没有它,「没记」到底是模型判定跳过,还是根本没触发,
    // 日志里分不清。写入成功的日志在 review 里,这里只补跳过/失败。
    if (result.action !== "remember") ctx.log("回顾:跳过(" + result.reason + ")")
    return result
  }
  ctx.provide(SERVICE, { review: run })
  // 一轮结束后触发回顾:事件立即返回(内核监听器只有 2s),回顾在任务预算里跑。
  // 中止的一轮由 review 自己跳过(state !== "done")。
  if (ctx.on) {
    ctx.on("agent/turn-end", (payload: TurnEnd) => run(payload), {
      background: true,
      timeoutMs: s.timeoutMs,
    })
  }
  if (s.enabled) ctx.log("回顾已装配:写入宿主统一记忆与机器人私有技能")
}
