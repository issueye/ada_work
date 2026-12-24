// context-inject:把工作区里的说明文件(AGENTS.md / README.md / 自定义文件)
// 拼成一段「工作区上下文」,在每次模型调用前并入第一条 system 消息。
//
// 它是改写型策略,不是门禁:注入失败(文件不存在、被 fs 策略拒绝)只是跳过,
// 不能让整轮对话失败;安全边界仍由 fs-sandbox / caps 等装饰器负责。
//
// 注入走 llm/request waterfall(优先级 200),不往 session 里写东西:
// 上下文是派生数据,随文件变化而变化,不该成为会话事实。

const PRIORITY = 200
const DEFAULT_TITLE = "工作区上下文"
const TITLE_PREFIX = "## "
const FILE_HEADER = "### "
const DEFAULT_MAX_BYTES = 32 << 10
const MIN_MAX_BYTES = 256
const TRUNCATED_NOTE = "\n…（上下文已截断）"

type Ctx = {
  log: (msg: string) => void
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}

type Settings = {
  title: string
  files: string[]
  text: string
  maxBytes: number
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

// truncateBytes 按 UTF-8 字节预算截断,并在结尾补可读说明(不切断多字节字符)。
function truncateBytes(text: string, max: number): string {
  if (max <= 0 || utf8Len(text) <= max) return text
  const cut = Math.max(0, max - utf8Len(TRUNCATED_NOTE))
  let out = ""
  let used = 0
  for (const ch of text) {
    const n = utf8Len(ch)
    if (used + n > cut) break
    out += ch
    used += n
  }
  return out + TRUNCATED_NOTE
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

function build(s: Settings): string {
  let body = ""
  if (s.text !== "") body += s.text + "\n"
  const fs = hostFS()
  if (fs && s.files.length > 0) {
    for (const f of s.files) {
      let text = ""
      try {
        text = String(fs.read(workspacePath(f))).trim()
      } catch (_err) {
        continue // 不存在/被策略拒绝:跳过,不要往对话里塞错误
      }
      if (text === "") continue
      body += FILE_HEADER + displayPath(f) + "\n" + text + "\n\n"
    }
  }
  const content = body.trim()
  if (content === "") return ""
  return truncateBytes(TITLE_PREFIX + s.title + "\n" + content, s.maxBytes)
}

export function apply(ctx: Ctx, config?: any): void {
  const s = normalizeConfig(config)
  ctx.waterfall(
    "llm/request",
    (req: any, next: (v: any) => any) => {
      try {
        if (req && Array.isArray(req.messages)) {
          const body = build(s)
          if (body !== "") req.messages = mergeSystem(req.messages, body)
        }
      } catch (err) {
        // 注入是增强:失败只记日志,不改请求、不打断对话。
        ctx.log("context-inject 注入失败: " + String(err))
      }
      return next(req)
    },
    PRIORITY,
  )
}
