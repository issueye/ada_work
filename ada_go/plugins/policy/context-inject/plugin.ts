// context-inject:识别工作区/项目中的 AGENTS.md(及 README.md / 自定义文件),
// 拼成一段「工作区上下文」并入第一条 system 消息,让机器人/agent 按其约定行事。
//
// AGENTS.md 发现分三档(discoverAgents):默认 "root" 只识别工作区根的
// AGENTS.md;子目录发现必须显式开启("nested":根 + 一层子目录,深层只约束
// 其目录范围、冲突时深层优先);false 关闭发现、只读配置 files。旧配置
// discoverAgents:true 视为 "nested"(它当时的语义就是层级发现),未配置
// 按新默认 "root";nestedAgents:true 是 "nested" 的别名写法。注入段明示
// 优先级:用户当轮指令 > 机器人设定(SOUL.md/Instruction)> 深层 AGENTS.md >
// 根 AGENTS.md > README。AGENTS.md 是项目约定,不覆盖安全/审批边界。
// 机器人与 AGENT 两模式同口径(本插件在 agent 运行时层,与桌面 ExecMode 无关)。
//
// 预算与清单一致:maxBytes 按 AGENTS.md > 静态 text > 其余文件逐段分配,
// 截断/未注入/超发现上限的文件都在注入文本尾部明示;上报宿主的注入清单
// 只含实际进入最终文本的文件(截断的标注截断),不报没进去的。
//
// 头部内容按会话冻结:同一会话第一次读到的版本进 system 头部,之后文件被
// 改动(机器人自己改 README 是常态)也不再改头部——头部一变,整段历史的
// 前缀缓存全废(50 万 token 上下文一次重算约 40 倍扣费)。变化只在请求
// 尾部追加一条短提示,模型需要新版时自己 read_file 重读(读结果进历史后
// 同样被缓存)。新会话重新读最新版。
//
// 每轮 llm/request 不重扫重读:先列目录拿清单签名(候选文件的
// size+mtime、nested 时的子目录集合),签名不变直接复用上次拼好的文本,
// 变了才重读文件。清单拿不到(列目录失败、候选在 /workspace 外、文件在
// 却读失败)时不缓存、每轮重试,宁可多读也不拿旧文本冒充最新。
//
// 它是改写型策略,不是门禁:注入失败(文件不存在、被 fs 策略拒绝)只是跳过,
// 不能让整轮对话失败;安全边界仍由 fs-sandbox / caps 等装饰器负责。
//
// 注入走 llm/request waterfall(优先级见 seam/llm 登记表),不往 session 里写东西:
// 上下文是派生数据,随文件变化而变化,不该成为会话事实。

import { appendSystemSection } from "ada:prompt"

// llm/request 优先级:登记表 seam/llm RequestPriorities 的 context-inject 条目
// (单一登记处,值由 catalog 守卫测试对账,不要在本文件改数)。
const LLM_REQUEST_PRIORITY = 200
const CHANGED_MARK = "【工作区上下文已变更】"
const MAX_FROZEN_SESSIONS = 128
const DEFAULT_TITLE = "工作区上下文"
const TITLE_PREFIX = "## "
const FILE_HEADER = "### "
const DEFAULT_MAX_BYTES = 32 << 10
const MIN_MAX_BYTES = 256
const FILE_TRUNCATED_NOTE = "\n…（本文件已截断,未注入部分可用 read_file 读取）"
const AGENTS_FILE = "AGENTS.md"
const MAX_DISCOVERED = 8
const SKIP_DIRS = ["node_modules", "dist", "vendor", "target", ".git"]
// 剩余预算小于这个数时整段放弃并记未注入:只剩文件头加几十字没有信息量,
// 不如把名额让给尾部明示,让模型知道该 read_file 哪个文件。
const MIN_SEGMENT_BYTES = 96
// 尾部明示(截断/未注入/超上限清单)预留的预算上限;清单更长时明示退化为计数。
const MAX_FOOTER_RESERVE = 512
const PRIORITY_NOTE_NESTED =
  "以下 AGENTS.md 是本工作区的项目约定,动手前先读、按其行事。优先级:用户当轮指令 > " +
  "机器人设定(SOUL.md/Instruction)> 深层目录 AGENTS.md(只约束其目录范围)> 根 AGENTS.md > README;" +
  "冲突时深层优先。AGENTS.md 不覆盖安全与审批边界。"
const PRIORITY_NOTE_ROOT =
  "以下 AGENTS.md 是本工作区的项目约定,动手前先读、按其行事。优先级:用户当轮指令 > " +
  "机器人设定(SOUL.md/Instruction)> 根 AGENTS.md > README。子目录的 AGENTS.md 未自动注入:" +
  "进入某个子目录工作前,先 read_file 该目录的 AGENTS.md(只约束其目录范围,冲突时深层优先)。" +
  "AGENTS.md 不覆盖安全与审批边界。"
const EVENT_UPDATE = "control/update"
const KIND_CONTEXT_INJECTED = "context/injected"

type Ctx = {
  log: (msg: string) => void
  emit?: (event: string, payload: any) => void
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}

type DiscoverMode = "root" | "nested" | "off"

type Settings = {
  title: string
  files: string[]
  text: string
  maxBytes: number
  discoverAgents: DiscoverMode
}

function trim(s: any): string {
  return typeof s === "string" ? s.trim() : ""
}

function normalizeFiles(files: any): string[] {
  const out: string[] = []
  if (!Array.isArray(files)) return out
  for (const item of files) {
    const f = trim(item)
    if (f === "" || out.indexOf(f) >= 0) continue
    out.push(f)
  }
  return out
}

// normalizeDiscover 解析发现档位。向后兼容口径:
// 未配置 = "root"(新默认,只识别根 AGENTS.md);显式 true = "nested"
// (旧语义就是根+一层子目录,显式开过的人不该被新默认悄悄降档);
// false = "off";字符串只认 "root"/"nested"/"off",认不出的按默认 "root"。
// nestedAgents:true 是别名,discoverAgents 显式配置时以它为准。
function normalizeDiscover(c: any): DiscoverMode {
  const d = c.discoverAgents
  if (d === false || d === "off") return "off"
  if (d === true || d === "nested") return "nested"
  if (d === "root") return "root"
  if (c.nestedAgents === true) return "nested"
  return "root"
}

function normalizeConfig(config?: any): Settings {
  const c = config || {}
  let maxBytes = Number(c.maxBytes)
  if (!Number.isFinite(maxBytes) || maxBytes <= 0) maxBytes = DEFAULT_MAX_BYTES
  if (maxBytes < MIN_MAX_BYTES) maxBytes = MIN_MAX_BYTES
  return {
    title: trim(c.title) || DEFAULT_TITLE,
    text: trim(c.text),
    files: normalizeFiles(c.files),
    maxBytes: Math.floor(maxBytes),
    discoverAgents: normalizeDiscover(c),
  }
}

// workspacePath 把相对路径补成 fs 的 /workspace/...
function workspacePath(p: string): string {
  if (p.indexOf("/") === 0) return p
  return "/workspace/" + p.replace(/^\.\//, "")
}

// displayPath 是文件头里显示的路径(去掉 /workspace 前缀,保持简短)。
function displayPath(p: string): string {
  return p.replace(/^\/workspace\//, "").replace(/^\.\//, "")
}

function isAgentsPath(p: string): boolean {
  return displayPath(p).split("/").pop() === AGENTS_FILE
}

// hostFS 返回宿主的 fs 能力;没有 fs 服务时返回 null(只注入静态 text)。
// 这里不静态 import "ada:fs":没有 fs 的 preset 里该模块不会注册,静态导入会让
// 插件装配失败,而上下文注入应当在最小 preset 里也能只注入 text。
// 经 dispatch 调用贡献者:fs 缺席/未授权时 read 抛错,逐文件跳过。
function hostFS(): any {
  const host = (globalThis as any).__adaHost
  if (!host || typeof host.dispatch !== "function") return null
  return {
    read: (path: string) =>
      JSON.parse(host.dispatch("fs", "read", JSON.stringify({ path: String(path) }))).value,
    list: (path: string) =>
      JSON.parse(host.dispatch("fs", "list", JSON.stringify({ path: String(path), limit: 200 }))),
  }
}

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

// cutBytes 按 UTF-8 字节预算截断(不切断多字节字符),不补说明。
function cutBytes(text: string, max: number): string {
  if (max <= 0) return ""
  if (utf8Len(text) <= max) return text
  let out = ""
  let used = 0
  for (const ch of text) {
    const n = utf8Len(ch)
    if (used + n > max) break
    out += ch
    used += n
  }
  return out
}

// mergeSystem 把上下文并进第一条 system 消息;没有 system 消息时新建一条。
// 并进同一条而不是再插一条:有的 OpenAI 兼容端点对多条 system 的拼接方式不一致。
function mergeSystem(messages: any[], text: string): any[] {
  for (const m of messages) {
    if (!m || m.role !== "system") continue
    const blocks = Array.isArray(m.content) ? m.content : []
    blocks.push({ kind: "text", text: "\n\n" + text })
    m.content = blocks
    return messages
  }
  messages.unshift({ role: "system", content: [{ kind: "text", text }] })
  return messages
}

type Entry = { name: string; kind: string; size: number; modTime: string }

// listDir 列一层目录;失败返回 null(与空目录区分:失败时不能拿清单做缓存签名)。
function listDir(fs: any, path: string): Entry[] | null {
  try {
    const v = fs.list(path)
    if (!Array.isArray(v)) return null
    const out: Entry[] = []
    for (const e of v) {
      if (!e || typeof e !== "object") continue
      out.push({
        name: String(e.Name || e.name || ""),
        kind: String(e.Kind || e.kind || ""),
        size: Number(e.Size ?? e.size ?? -1),
        modTime: String(e.ModTime || e.modTime || ""),
      })
    }
    return out
  } catch (_err) {
    return null
  }
}

function entrySig(e: Entry | undefined): string {
  if (!e) return "missing"
  return e.kind + ":" + e.size + ":" + e.modTime
}

type Candidate = { path: string; display: string; agents: boolean; sig: string; known: boolean }

type Gathered = {
  candidates: Candidate[]
  overflow: string[]
  signature: string
  cacheable: boolean
}

// gather 列目录确定候选文件与清单签名,不读文件正文。
// 签名只含与注入相关的条目(候选文件的 size+mtime、nested 时的子目录集合),
// 无关文件变化不 bust 缓存;候选在 /workspace 外或清单拿不到时 cacheable=false。
function gather(fs: any, s: Settings): Gathered {
  const listings = new Map<string, Entry[] | null>()
  const list = (dir: string): Entry[] | null => {
    if (!listings.has(dir)) listings.set(dir, listDir(fs, dir))
    return listings.get(dir) as Entry[] | null
  }
  let cacheable = true
  const sigParts: string[] = ["mode=" + s.discoverAgents]

  const root = list("/workspace")
  if (root === null) cacheable = false
  const rootEntries = root || []

  // 发现:root 只认根 AGENTS.md;nested 再扫一层子目录(只探一层:再深的靠
  // 模型进目录时 read_file,全仓递归会把注入撑爆且多半无关)。
  const discovered: string[] = []
  const overflow: string[] = []
  if (s.discoverAgents !== "off") {
    const dirs: string[] = []
    for (const e of rootEntries) {
      if (e.name === AGENTS_FILE && e.kind !== "dir") discovered.push(AGENTS_FILE)
      if (e.kind === "dir" && e.name !== "" && e.name.indexOf(".") !== 0 && SKIP_DIRS.indexOf(e.name) < 0) {
        dirs.push(e.name)
      }
    }
    if (s.discoverAgents === "nested") {
      dirs.sort()
      sigParts.push("dirs=" + dirs.join(","))
      for (const d of dirs) {
        const sub = list("/workspace/" + d)
        if (sub === null) {
          cacheable = false // 子目录不可读:跳过发现,但清单不完整不能缓存
          continue
        }
        for (const e of sub) {
          if (e.name === AGENTS_FILE && e.kind !== "dir") {
            const p = d + "/" + AGENTS_FILE
            if (discovered.length < MAX_DISCOVERED) discovered.push(p)
            else overflow.push(p)
          }
        }
      }
    }
  }

  // 候选顺序:AGENTS.md 优先占预算(约定先于 README 说明),层级内根在前、
  // 深层在后;配置 files 里已含的去重,其余文件排在静态 text 之后分配。
  const ordered: string[] = discovered.slice()
  for (const f of s.files) {
    if (ordered.indexOf(displayPath(f)) < 0) ordered.push(f)
  }
  const agents = ordered.filter(isAgentsPath)
  const others = ordered.filter((f) => !isAgentsPath(f))

  const candidates: Candidate[] = []
  for (const p of agents.concat(others)) {
    const display = displayPath(p)
    const full = workspacePath(p)
    let sig = "unknown"
    let known = false
    if (full.indexOf("/workspace/") === 0) {
      const rel = full.slice("/workspace/".length)
      const slash = rel.lastIndexOf("/")
      const dir = slash < 0 ? "/workspace" : "/workspace/" + rel.slice(0, slash)
      const base = slash < 0 ? rel : rel.slice(slash + 1)
      const entries = list(dir)
      if (entries === null) {
        cacheable = false
      } else {
        known = true
        sig = entrySig(entries.filter((e) => e.name === base)[0])
      }
    } else {
      cacheable = false // /workspace 外的候选拿不到清单签名,不缓存
    }
    sigParts.push(display + "=" + sig)
    candidates.push({ path: p, display, agents: isAgentsPath(p), sig, known })
  }
  sigParts.push("overflow=" + overflow.join(","))
  return { candidates, overflow, signature: sigParts.join("\n"), cacheable }
}

type Built = {
  text: string
  files: string[] // 实际进入最终文本的文件(含截断注入的)
  truncated: string[]
  dropped: string[] // 有内容但预算不够、整段未注入
  overflow: string[] // 超发现上限未注入
}

const EMPTY_BUILT: Built = { text: "", files: [], truncated: [], dropped: [], overflow: [] }

type Segment = { label: string; text: string; file: boolean }

// footerNote 生成尾部明示:截断/未注入/超上限逐个点名;预算装不下全名时退化为计数。
function footerNote(b: Omit<Built, "text">, maxBytes: number, budget: number): string {
  if (b.truncated.length === 0 && b.dropped.length === 0 && b.overflow.length === 0) return ""
  const parts: string[] = []
  if (b.truncated.length > 0) parts.push("截断:" + b.truncated.join("、"))
  if (b.dropped.length > 0) parts.push("未注入:" + b.dropped.join("、"))
  if (b.overflow.length > 0) {
    parts.push("AGENTS.md 超过发现上限 " + MAX_DISCOVERED + " 份未注入:" + b.overflow.join("、"))
  }
  const full =
    "（注入预算 maxBytes=" + maxBytes + " 内未完整注入——" + parts.join(";") +
    "。需要时用 read_file 读取对应文件。）"
  if (utf8Len(full) <= budget) return full
  const n = b.truncated.length + b.dropped.length + b.overflow.length
  return cutBytes(
    "（另有 " + n + " 个文件因注入预算未完整注入,需要时用 read_file 读取。）",
    budget,
  )
}

// build 按清单读文件、逐段分配预算拼文本。返回的 cacheable 表示这次结果
// 能否按签名缓存:文件在清单里却读失败(策略拒绝等)时不缓存,下轮重试。
function build(fs: any, s: Settings, g: Gathered): { built: Built; cacheable: boolean } {
  let cacheable = g.cacheable
  const segments: Segment[] = []
  const readSegment = (c: Candidate): void => {
    let text = ""
    try {
      text = String(fs.read(workspacePath(c.path))).trim()
    } catch (_err) {
      // 不存在/被策略拒绝:跳过,不往对话里塞错误。清单里明明在却读不到
      // (策略可能随时放行)则不缓存;清单里就没有的是真缺失,签名会跟踪它出现。
      if (c.known && c.sig !== "missing") cacheable = false
      return
    }
    if (text === "") return
    segments.push({ label: c.display, text: FILE_HEADER + c.display + "\n" + text, file: true })
  }
  // 分配顺序即段顺序:AGENTS.md 先占预算,其次静态 text,最后其余文件。
  for (const c of g.candidates) if (c.agents) readSegment(c)
  if (s.text !== "") segments.push({ label: "", text: s.text, file: false })
  for (const c of g.candidates) if (!c.agents) readSegment(c)

  if (segments.length === 0 && g.overflow.length === 0) {
    return { built: EMPTY_BUILT, cacheable }
  }
  const hasDeep = segments.some((seg) => seg.file && seg.label.indexOf("/") >= 0 && isAgentsPath(seg.label))
  const headFull =
    TITLE_PREFIX + s.title + "\n" +
    (segments.some((seg) => seg.file && isAgentsPath(seg.label))
      ? (hasDeep ? PRIORITY_NOTE_NESTED : PRIORITY_NOTE_ROOT) + "\n\n"
      : "")

  // 先预留尾部明示的预算再分配正文,保证最终文本不超 maxBytes 且明示不被截掉。
  const worst: Omit<Built, "text"> = {
    files: [],
    truncated: segments.filter((seg) => seg.file).map((seg) => seg.label),
    dropped: segments.filter((seg) => seg.file).map((seg) => seg.label),
    overflow: g.overflow,
  }
  const reserve = Math.min(utf8Len(footerNote(worst, s.maxBytes, Number.MAX_SAFE_INTEGER)), MAX_FOOTER_RESERVE)
  let remaining = Math.max(0, s.maxBytes - reserve)

  const out: string[] = []
  const built: Built = { text: "", files: [], truncated: [], dropped: [], overflow: g.overflow }
  // 优先级注记不能饿死正文:预算小到注记+一段最小正文都装不下时只留标题。
  const head = utf8Len(headFull) + MIN_SEGMENT_BYTES <= remaining
    ? headFull
    : TITLE_PREFIX + s.title + "\n"
  const headText = cutBytes(head, remaining)
  out.push(headText)
  remaining -= utf8Len(headText)
  for (const seg of segments) {
    // 每段多记 2 字节 join 分隔符,保证拼完不超预算。
    const segBytes = utf8Len(seg.text) + 2
    if (segBytes <= remaining) {
      out.push(seg.text)
      remaining -= segBytes
      if (seg.file) built.files.push(seg.label)
    } else if (remaining >= MIN_SEGMENT_BYTES) {
      const noteBytes = utf8Len(FILE_TRUNCATED_NOTE)
      const cut = cutBytes(seg.text, Math.max(0, remaining - noteBytes - 2))
      out.push(cut + FILE_TRUNCATED_NOTE)
      remaining -= utf8Len(cut) + noteBytes + 2
      if (seg.file) {
        built.files.push(seg.label)
        built.truncated.push(seg.label)
      }
    } else if (seg.file) {
      built.dropped.push(seg.label)
    }
    // 静态 text 装不下时直接放弃:它是 preset 文案不是文件,尾部明示只点名文件。
  }
  const body = out.join("\n\n").trim()
  const footerBudget = Math.max(0, Math.min(remaining + reserve - 2, s.maxBytes - utf8Len(body) - 2))
  const footer = footerNote(built, s.maxBytes, footerBudget)
  built.text = footer === "" ? body : body === "" ? footer : body + "\n\n" + footer
  return { built, cacheable }
}

// reportInjected 把本会话实际注入了哪些文件上报宿主(每会话一次):
// 模型看到的约定,界面上要有一行可核对,补 docs/context-inject.md 的可见性缺口。
// 清单只报实际进入最终文本的;截断/未注入/超上限附注,不冒充已注入。
function reportInjected(ctx: Ctx, req: any, s: Settings, b: Built): void {
  if (typeof ctx.emit !== "function") return
  if (b.files.length === 0 && b.truncated.length === 0 && b.dropped.length === 0 && b.overflow.length === 0) return
  const sid = typeof req.sessionId === "string" ? req.sessionId : ""
  if (sid === "") return
  const notes: string[] = []
  if (b.truncated.length > 0) notes.push("截断:" + b.truncated.join("、"))
  if (b.dropped.length > 0) notes.push("未注入:" + b.dropped.join("、"))
  if (b.overflow.length > 0) notes.push("超发现上限未注入:" + b.overflow.join("、"))
  const text = (b.files.length > 0 ? b.files.join("、") : "无") +
    (notes.length > 0 ? "（" + notes.join(";") + "）" : "")
  try {
    ctx.emit(EVENT_UPDATE, {
      sessionId: sid,
      turnId: typeof req.turnId === "string" ? req.turnId : "",
      kind: KIND_CONTEXT_INJECTED,
      data: { source: s.title, text },
    })
  } catch (_err) {
    // 上报是展示层能力:宿主不支持时不影响本轮。
  }
}

export function apply(ctx: Ctx, config?: any): void {
  const s = normalizeConfig(config)
  // frozen 按会话记头部版本;无会话 id 的请求共用一格(回放/单测)。
  const frozen = new Map<string, Built>()
  // cache 按清单签名记最近一次拼好的文本:签名不变不重读文件。
  let cache: { signature: string; built: Built } | null = null
  const currentBuilt = (): Built => {
    const fs = hostFS()
    if (!fs) {
      // 没有 fs 只能注入静态 text,内容恒定,拼一次即可。
      if (!cache) {
        const g: Gathered = { candidates: [], overflow: [], signature: "no-fs", cacheable: true }
        cache = { signature: g.signature, built: build({ read: () => "" }, s, g).built }
      }
      return cache.built
    }
    const g = gather(fs, s)
    if (cache && cache.signature === g.signature) return cache.built
    const { built, cacheable } = build(fs, s, g)
    cache = cacheable ? { signature: g.signature, built } : null
    if (built.overflow.length > 0 || built.dropped.length > 0 || built.truncated.length > 0) {
      ctx.log(
        "context-inject 未完整注入:截断=[" + built.truncated.join("、") + "] 未注入=[" +
          built.dropped.join("、") + "] 超发现上限=[" + built.overflow.join("、") + "]",
      )
    }
    return built
  }
  ctx.waterfall(
    "llm/request",
    (req: any, next: (v: any) => any) => {
      try {
        if (req && Array.isArray(req.messages)) {
          const current = currentBuilt()
          const key = typeof req.sessionId === "string" && req.sessionId !== "" ? req.sessionId : "__default"
          if (!frozen.has(key)) {
            if (frozen.size >= MAX_FROZEN_SESSIONS) {
              const oldest = frozen.keys().next().value
              if (oldest !== undefined) frozen.delete(oldest)
            }
            frozen.set(key, current)
            reportInjected(ctx, req, s, current)
          }
          const head = (frozen.get(key) as Built).text
          if (head !== "") req.messages = mergeSystem(req.messages, head)
          if (current.text !== head) {
            const files = current.files.length > 0 ? current.files.join("、") : "工作区说明文件"
            appendSystemSection(
              req.messages,
              CHANGED_MARK,
              CHANGED_MARK + " " + files + " 在本会话开始后已被修改,系统区的「" + s.title +
                "」是旧版。需要新版内容时用 read_file 重读对应文件,以文件现行内容为准;不要因为这条提示中断当前任务。",
            )
          }
        }
      } catch (err) {
        // 注入是增强:失败只记日志,不改请求、不打断对话。
        ctx.log("context-inject 注入失败: " + String(err))
      }
      return next(req)
    },
    LLM_REQUEST_PRIORITY,
  )
}
