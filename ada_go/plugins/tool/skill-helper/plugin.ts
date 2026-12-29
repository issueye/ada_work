// skill-helper:把「技能」(SKILL.md + 附带文件)暴露成模型工具。
//
// 技能是数据不是代码:每个技能一个目录,里面放 SKILL.md(带 YAML 头),
// 可以有 references/、scripts/ 等附带文件。本插件只做扫描、解析、读取与生成,
// 实际文件操作全部经宿主注入的 ada:fs;路径限制、只读与沙箱由 fs 策略负责。

import { list, read, write } from "ada:fs"
import { insertSystemSection, hasSystemSection, appendSystemSection } from "ada:prompt"
import { clipRunes } from "ada:tool"
// llm/request 优先级:登记表 seam/llm RequestPriorities 的 skill-helper 条目
// (单一登记处,值由 catalog 守卫测试对账,不要在本文件改数)。
const LLM_REQUEST_PRIORITY = 100

type ToolSpec = {
  name: string
  summary?: string
  input?: Record<string, unknown>
  readOnly?: boolean
  timeoutMs?: number
}
type Ctx = {
  log: (msg: string) => void
  tool: (spec: ToolSpec, handler: (args: any) => any) => void
  waterfall?: (event: string, handler: (input: any, next: (v: any) => any) => any, priorityOrOptions?: number | { priority?: number; timeoutMs?: number; mode?: "mandatory" | "best-effort" }) => void
}
type Entry = { Path: string; Name: string; Kind: string; Size: number }

const MAX_SKILLS = 200
const MAX_BODY = 24 * 1024
const MAX_FILES = 60

// 自动注入的预算:清单只放名称+一行描述,不放大段正文,避免吃掉常驻 token。
const INDEX_MARK = "【可用技能】"
const PRELOAD_MARK = "【必读技能】"
const DEFAULT_INDEX_SKILLS = 50
const DEFAULT_INDEX_DESC_RUNE = 80
const DEFAULT_INDEX_BYTES = 4096
const DEFAULT_PRELOAD_BYTES = 16 * 1024

// PluginSkill 是宿主装载进来的「插件自带技能」:名称/描述/路径由插件清单声明,
// 正文由宿主读好一起送进来(插件目录通常不在 fs 的虚拟根下,JS 侧读不到)。
type PluginSkill = {
  name?: string
  description?: string
  path?: string
  plugin?: string
  body?: string
}

// SkillScope 是技能作用域:global(全局)、bot(这个机器人私有,机器人家目录)、
// leader(编排共享)、workspace(项目目录自带)、plugin(插件自带)。
// 技能 id 一律带作用域前缀,同名技能可以同时存在于不同作用域,不带前缀就分不清。
const SCOPE_ORDER = ["bot", "leader", "workspace", "global", "plugin"]

// SkillEntry 是宿主读好的技能:名称/描述/路径/正文都由宿主提供。
//
// 为什么由宿主读:作用域目录是宿主绝对路径,而 ada:fs 只认虚拟根,
// 让插件拿绝对路径去读要穿过 seam 与沙箱策略;宿主装配时本来就拿着
// 工作区与插件目录,直接读更稳,也让「只读技能」不必开写通道。
type SkillEntry = {
  scope?: string
  id?: string
  name?: string
  description?: string
  path?: string
  body?: string
  // problem 非空表示这条目有问题(如缺 SKILL.md),只用于在清单里说明原因。
  problem?: string
  // files 是技能目录里的附带文件(相对技能目录),由宿主列好——
  // 技能目录在虚拟根之外,插件自己 list 不到。
  files?: string[]
}

// ScopeDir 是宿主交给插件的作用域目录(绝对路径),用于每次调用时实时重扫。
//
// 为什么需要它:宿主只在进程装配时读一次目录,新建/删除的技能在那之后一直反映
// 不出来(要等进程重启)。技能是用户随时会改的数据,清单必须每次调用重扫。
type ScopeDir = { scope?: string; dir?: string }

// Settings 是解析后的配置。
type Settings = {
  // entries 是宿主读好的技能(四个作用域合在一起,id 由本地补前缀)。
  // 只用于没有 scopeDirs 覆盖的作用域(插件自带技能);其余作用域以扫盘为准。
  entries: SkillEntry[]
  // scopeDirs 是可通过 ada:fs 实时重扫的作用域目录(绝对路径)。
  scopeDirs: ScopeDir[]
  // 三个写入目录都是**绝对路径**:技能这一层没有虚拟根,写入靠 fs-local 的
  // 可写白名单。宿主没给就是「这个作用域在本会话不可写」。
  //   scaffoldWorkspace 项目目录里的 .ada/skills(跟着仓库走)
  //   scaffoldBot       机器人家目录里的 skills
  //   scaffoldLeader      编排家目录里的 skills
  scaffoldWorkspace: string
  scaffoldBot: string
  scaffoldLeader: string
  autoInject: boolean
  maxIndexSkills: number
  maxDescRune: number
  maxIndexBytes: number
  maxPreloadBytes: number
}

function clip(v: unknown, def: number, lo: number, hi: number): number {
  if (typeof v !== "number" || !isFinite(v)) return def
  const n = Math.floor(v)
  if (n < lo) return lo
  if (n > hi) return hi
  return n
}

function settingsOf(config: any): Settings {
  const entries: SkillEntry[] = []
  if (Array.isArray(config?.skillEntries)) {
    entries.push(...(config.skillEntries as SkillEntry[]))
  }
  // 兼容旧配置:插件技能单独一项。统一成带 plugin/ 前缀的条目。
  if (Array.isArray(config?.pluginSkills)) {
    for (const p of config.pluginSkills as PluginSkill[]) {
      entries.push({ ...p, scope: "plugin" })
    }
  }
  const scopeDirs: ScopeDir[] = []
  if (Array.isArray(config?.scopeDirs)) {
    scopeDirs.push(...(config.scopeDirs as ScopeDir[]))
  }
  const text = (v: unknown, def: string): string => (typeof v === "string" && v.trim() !== "" ? v.trim() : def)
  return {
    entries,
    scopeDirs,
    scaffoldWorkspace: text(config?.scaffoldWorkspace, "/workspace/.ada/skills"),
    scaffoldBot: text(config?.scaffoldBot, ""),
    scaffoldLeader: text(config?.scaffoldLeader, ""),
    autoInject: config?.autoInject === true,
    maxIndexSkills: clip(config?.maxIndexSkills, DEFAULT_INDEX_SKILLS, 1, MAX_SKILLS),
    maxDescRune: clip(config?.maxDescRune, DEFAULT_INDEX_DESC_RUNE, 0, 400),
    maxIndexBytes: clip(config?.maxIndexBytes, DEFAULT_INDEX_BYTES, 200, 32 * 1024),
    maxPreloadBytes: clip(config?.maxPreloadBytes, DEFAULT_PRELOAD_BYTES, 0, 64 * 1024),
  }
}

// —— 路径与解析 ——

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

type Frontmatter = { name: string; description: string; version: string; body: string; always: boolean }

// parseSkill 解析 SKILL.md:开头 --- 与结尾 --- 之间是简单 key: value;
// 没有头部时整篇都是正文。description 支持引号与单行折行。
function parseSkill(raw: string): Frontmatter {
  const text = raw.replace(/\r\n/g, "\n").replace(/^\uFEFF/, "")
  const meta: Record<string, string> = {}
  let body = text
  if (text.startsWith("---\n")) {
    const end = text.indexOf("\n---", 4)
    if (end >= 0) {
      const head = text.slice(4, end)
      body = text.slice(end + 4).replace(/^\n+/, "")
      for (const line of head.split("\n")) {
        const m = /^([A-Za-z0-9_.-]+)\s*:\s*(.*)$/.exec(line.trim())
        if (m === null) continue
        let value = m[2].trim()
        if ((value.startsWith('"') && value.endsWith('"')) || (value.startsWith("'") && value.endsWith("'"))) {
          value = value.slice(1, -1)
        }
        meta[m[1].toLowerCase()] = value
      }
    }
  }
  return {
    name: (meta["name"] || "").trim(),
    description: (meta["description"] || "").trim(),
    version: (meta["version"] || "").trim(),
    body,
    always: /^(1|true|yes)$/i.test((meta["always"] || "").trim()),
  }
}

type Skill = {
  id: string
  name: string
  description: string
  version: string
  path: string
  dir: string
  body: string
  always: boolean
  // files 是宿主列好的附带文件(相对技能目录)。
  files?: string[]
  // fromPlugin 表示这条技能来自插件清单:正文已由宿主读好,不再走 ada:fs。
  fromPlugin?: boolean
}
// parseFrontmatter 只从正文里取 name/description/always,正文原样保留。
// 宿主已经给了名称与描述时(清单声明的),以宿主的为准。
function fromEntry(e: SkillEntry): Skill | null {
  const scope = typeof e.scope === "string" && e.scope !== "" ? e.scope : "workspace"
  const path = typeof e.path === "string" ? e.path.replace(/\\/g, "/") : ""
  if (path === "") return null
  const local = (typeof e.id === "string" && e.id !== "")
    ? e.id
    : path.replace(/\/[^/]*$/, "").replace(/^.*\//, "")
  if (local === "") return null
  const body = typeof e.body === "string" ? e.body : ""
  const fm = parseSkill(body)
  const name = (typeof e.name === "string" && e.name.trim() !== "") ? e.name.trim() : (fm.name || local)
  const description = typeof e.description === "string" && e.description !== ""
    ? e.description
    : fm.description
  return {
    id: scope + "/" + local,
    name,
    description,
    version: fm.version,
    path,
    dir: path.replace(/\/[^/]*$/, ""),
    body: fm.body === "" ? body : fm.body,
    always: fm.always,
    files: Array.isArray(e.files) ? e.files : undefined,
    fromPlugin: scope === "plugin",
  }
}

// readScopeDir 实时扫一个作用域目录,读出其中的技能。
//
// 读不到目录(用户还没建过)不算错误,静默返回空;目录里有子目录却没有 SKILL.md
// 要记进 skipped,否则「我明明放了技能」会变成没人能解释的问题。
function readScopeDir(scope: string, dir: string, skipped: string[]): SkillEntry[] {
  const out: SkillEntry[] = []
  let kids: Entry[]
  try {
    kids = list(dir, false) as Entry[]
  } catch (err) {
    const msg = errorText(err)
    // 目录不存在是常态(用户还没建过技能),宿主侧同样静默跳过;其它失败要报出来,
    // 否则「技能明明建了却列不出来」无从排查。
    if (!/ENOENT|不存在|no such/i.test(msg)) {
      skipped.push(dir + ": 扫盘失败: " + msg)
    }
    return out
  }
  for (const k of kids) {
    if (out.length >= MAX_SKILLS) break
    if (k.Kind !== "dir") continue
    const skillDir = dir + "/" + k.Name
    let path = ""
    let body = ""
    // 两个大小写变体都认,与宿主的 readSkillDir 口径一致。
    for (const name of ["SKILL.md", "skill.md"]) {
      try {
        body = read(skillDir + "/" + name)
        path = skillDir + "/" + name
        break
      } catch (err) {
        // 换下一个变体;都没有就是「缺 SKILL.md」。
      }
    }
    if (path === "") {
      skipped.push(skillDir + ": 缺少 SKILL.md")
      continue
    }
    out.push({ scope, id: k.Name, path, body: truncate(body, MAX_BODY) })
  }
  return out
}

// scanAll 把宿主给的技能与实时扫盘的结果合成一份清单。
//
// 每个技能的 id 都带作用域前缀(bot/x、leader/x、workspace/x、global/x、plugin/x),
// 所以同名技能在不同作用域下各占一行,不会互相盖住。
//
// 有 scopeDirs 覆盖的作用域一律以扫盘为准:宿主的清单是装配期快照,删掉或新建的
// 技能都不在里面,照抄快照会给出过期答案。
function scanAll(s: Settings): { skills: Skill[]; skipped: string[] } {
  const skills: Skill[] = []
  const skipped: string[] = []
  const seen: { [id: string]: boolean } = {}
  const liveScopes: { [scope: string]: boolean } = {}
  for (const d of s.scopeDirs) {
    if (typeof d?.dir === "string" && d.dir !== "") {
      liveScopes[typeof d.scope === "string" && d.scope !== "" ? d.scope : "workspace"] = true
    }
  }
  const push = (e: SkillEntry): void => {
    // 宿主标了问题的条目(如目录里没有 SKILL.md):报出来,不当技能。
    if (typeof e.problem === "string" && e.problem !== "") {
      const where = typeof e.path === "string" && e.path !== "" ? e.path : String(e.id ?? "?")
      skipped.push(where + ": " + e.problem)
      return
    }
    const sk = fromEntry(e)
    if (sk === null) {
      skipped.push((e && e.path ? String(e.path) : "(没有 path)") + ": 条目缺少可用的路径或目录名")
      return
    }
    const key = sk.id.toLowerCase()
    if (seen[key]) return
    seen[key] = true
    skills.push(sk)
  }
  for (const e of s.entries) {
    const scope = typeof e.scope === "string" && e.scope !== "" ? e.scope : "workspace"
    if (liveScopes[scope]) continue
    push(e)
  }
  for (const d of s.scopeDirs) {
    if (typeof d?.dir !== "string" || d.dir === "") continue
    const scope = typeof d.scope === "string" && d.scope !== "" ? d.scope : "workspace"
    for (const e of readScopeDir(scope, d.dir, skipped)) push(e)
  }
  skills.sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id))
  return { skills, skipped }
}

// findSkillAll 按 id、带作用域的 id 或名称找技能。
//
// 只给名称/裸 id 时按 SCOPE_ORDER 选最具体的一个:同名的 workspace 版本优先于
// bot、leader、global、plugin——用户在工作区改过的那份就是他想要的。
function findSkillAll(s: Settings, name: unknown): Skill {
  if (typeof name !== "string" || name.trim() === "") throw new Error("name 不能为空")
  const want = name.trim().toLowerCase()
  const { skills } = scanAll(s)

  for (const sk of skills) {
    if (sk.id.toLowerCase() === want) return sk
  }
  let best: Skill | null = null
  let bestRank = SCOPE_ORDER.length
  for (const sk of skills) {
    const local = sk.id.includes("/") ? sk.id.slice(sk.id.indexOf("/") + 1) : sk.id
    const byName = sk.name.toLowerCase() === want
    if (!byName && local.toLowerCase() !== want) continue
    const rank = SCOPE_ORDER.indexOf(sk.id.split("/")[0])
    if (rank >= 0 && rank < bestRank) {
      best = sk
      bestRank = rank
    }
  }
  if (best !== null) return best

  const names = skills.map((sk) => sk.name + "(" + sk.id + ")").join(", ")
  throw new Error("找不到技能 " + name + ";可用技能: " + (names === "" ? "(无)" : names))
}

// format 把技能渲染成模型可读的几行:名称、带作用域的 id、目录、描述。
//
// 只给「模型能自己用 fs 读」的作用域打目录。global 与 plugin 目录在虚拟根之外,
// 打印绝对宿主路径会诱导模型拿去 search_files/list_dir——那会被沙箱按
// 「不在工作区内」拒绝,白烧一次调用。这两种作用域正文一律走 skill_show。
function formatOne(s: Skill): string {
  const desc = s.description === "" ? "(没有描述)" : s.description
  const scope = s.id.split("/")[0]
  const where = scope === "workspace" || scope === "bot" || scope === "leader" ? s.dir : "宿主目录,用 skill_show 读"
  return "- " + s.name + " (" + s.id + "): " + desc + "  [" + where + "]"
}

function siblings(s: Skill): string[] {
  // 宿主已经列好的附带文件优先:技能目录在虚拟根之外,这里 list 不到。
  if (s.files && s.files.length > 0) return s.files
  try {
    const entries = list(s.dir, true, MAX_FILES) as Entry[]
    const out: string[] = []
    // list 返回的 Path 是虚拟路径(/host/... 或 /workspace/...),不能直接和 s.dir
    // 比前缀;按技能目录的最后一段定位,再把后面的相对路径截出来。
    const base = s.dir.slice(s.dir.lastIndexOf("/") + 1)
    for (const e of entries) {
      if (e.Kind === "dir") continue
      // 隐藏文件(如技能来源边车 .ada-skill.json)是宿主元数据,不列给模型。
      if (e.Name === "SKILL.md" || e.Name === "skill.md" || e.Name.startsWith(".")) continue
      const at = e.Path.lastIndexOf("/" + base + "/")
      out.push(at >= 0 ? e.Path.slice(at + base.length + 2) : e.Name)
    }
    return out
  } catch (err) {
    return []
  }
}

// withinSkill 只允许读技能目录内的相对文件,拒绝 ..、绝对路径与空值。
function withinSkill(s: Skill, file: unknown): string {
  if (typeof file !== "string" || file.trim() === "") throw new Error("file 不能为空")
  const rel = file.trim()
  if (rel.startsWith("/") || rel.includes("..")) throw new Error("file 必须是技能目录内的相对路径")
  if (rel.startsWith(".")) throw new Error("file 不能是宿主元数据文件")
  return s.dir + "/" + rel
}

// touchSkill 记录一次真实使用(宿主据此判断「过期」)。只有机器人私有技能
// 归宿主管;工作区/编排/插件技能不在这个扩展的范围内。桌面没有 seam-host
// 时 ada:host 不可用(dispatch 报错),静默跳过,不影响 skill_show。
// 这里不静态 import "ada:host":没有 host 服务的 preset 里该模块不会注册,
// 静态导入会让插件装配失败。
function touchSkill(skill: Skill): void {
  if (!skill.id.startsWith("bot/")) return
  try {
    const host = (globalThis as any).__adaHost
    if (!host || typeof host.dispatch !== "function") return
    host.dispatch("host", "invoke", JSON.stringify({
      method: "skill.touch", params: { id: skill.id }, progress: "",
    }))
  } catch (_err) {
    // 使用记录是增强能力,失败不影响读取本身。
  }
}

// slugify 把技能名变成目录名:小写、空格与下划线转 -,只留字母数字与 -。
function slugify(name: string): string {
  const s = name
    .toLowerCase()
    .replace(/[\s_]+/g, "-")
    .replace(/[^a-z0-9-]/g, "")
    .replace(/-+/g, "-")
    .replace(/^-(.*)-$/, "$1")
  return s
}

function truncate(s: string, limit: number): string {
  if (s.length <= limit) return s
  return s.slice(0, limit) + "\n…(已截断,原文 " + s.length + " 字符)"
}

// clipRunes 按字符(而不是 UTF-16 单元)截断,避免把 emoji/中文截成半个。

// skillIndexText 生成注入用的技能清单:只列名称、id 与一行描述。
//
// 不写目录路径:skill_show 会给出路径与正文,清单里重复路径既费 token 也容易被模型抄进回答。
function skillIndexText(s: Skill[], maxSkills: number, maxDescRune: number): string {
  const lines: string[] = [INDEX_MARK]
  const picked = s.slice(0, maxSkills)
  lines.push("可用技能(" + s.length + " 个;需要步骤细节时先 skill_show name=<id>):")
  for (const skill of picked) {
    const desc = maxDescRune > 0 ? clipRunes(skill.description, maxDescRune) : ""
    lines.push("- " + skill.name + " (" + skill.id + ")" + (desc === "" ? "" : ": " + desc))
  }
  if (s.length > picked.length) {
    lines.push("- ……另有 " + (s.length - picked.length) + " 个技能未列出,用 skill_list 查看全部")
  }
  return lines.join("\n")
}

// alwaysPreloadText 把标记 always 的技能正文拼进请求。技能命中不能只靠
// 模型“看到名字后主动 skill_show”:那一步经常被跳过。正文直接进 system 消息,
// 模型在本轮第一次思考前就能读到做法;预算只限制正文,不挤占技能清单。
function alwaysPreloadText(skills: Skill[], maxBytes: number): string {
  if (maxBytes <= 0) return ""
  const picked = skills.filter((s) => s.always && s.body.trim() !== "")
  if (picked.length === 0) return ""
  const lines: string[] = [
    PRELOAD_MARK,
    "以下技能要求在开始任务前遵守;正文已注入本轮上下文,不需要再调用 skill_show。",
  ]
  for (const skill of picked) {
    lines.push("", "## " + skill.name + " (" + skill.id + ")", skill.body.trim())
  }
  let text = lines.join("\n")
  if (text.length > maxBytes) {
    text = clipRunes(text, maxBytes) + "\n…(必读技能正文已按预算截断)"
  }
  return text
}

const CHANGED_MARK = "【技能清单已变更】"
const MAX_FROZEN_SESSIONS = 128

// applyAutoInject 是 llm/request 的中间件:先让下游处理请求,再在首条 system 之后
// 插入技能清单与 always 技能的正文。新会话开局就能看到有哪些技能与必须遵守的做法。
//
// 注入只改请求、不写进 session,所以每轮都重新注入:否则第二轮起模型就看不到
// 清单了。头部文本按会话冻结:会话中途新建/修改技能不再改头部(头部一变整段
// 历史缓存全废),变化只在尾部追加短提示,模型用 skill_list/skill_show 看新版;
// 新会话重新扫描。扫描失败时沿用冻结版,绝不让模型请求失败、也不让头部忽有忽无。
function applyAutoInject(s: Settings, ctx: Ctx, frozen: Map<string, string>, req: any, next: (v: any) => any): any {
  const out = next(req)
  if (!s.autoInject) return out
  try {
    const base = out !== null && typeof out === "object" ? out : req
    if (base === null || typeof base !== "object") return out
    const messages = Array.isArray(base.messages) ? base.messages : null
    if (messages === null) return out
    if (hasSystemSection(messages, INDEX_MARK)) return out
    const key = typeof base.sessionId === "string" && base.sessionId !== "" ? base.sessionId : "__default"
    let current = ""
    try {
      const { skills } = scanAll(s)
      if (skills.length > 0) {
        current = skillIndexText(skills, s.maxIndexSkills, s.maxDescRune)
        if (current.length > s.maxIndexBytes) {
          current = clipRunes(current, s.maxIndexBytes) + "\n…(技能清单已按预算截断,用 skill_list 查看全部)"
        }
        const preload = alwaysPreloadText(skills, s.maxPreloadBytes)
        if (preload !== "") current += "\n\n" + preload
      }
    } catch (err) {
      // 扫描失败沿用冻结版;还没有冻结版就这次不注入,下次再试。
      if (!frozen.has(key)) throw err
      current = frozen.get(key) as string
    }
    if (!frozen.has(key)) {
      if (current === "") return out
      if (frozen.size >= MAX_FROZEN_SESSIONS) {
        const oldest = frozen.keys().next().value
        if (oldest !== undefined) frozen.delete(oldest)
      }
      frozen.set(key, current)
    }
    const head = frozen.get(key) as string
    // 去重与插入位置由 ada:prompt 统一,避免每个注入者各写一份 splice。
    insertSystemSection(messages, INDEX_MARK, head)
    if (current !== head) {
      appendSystemSection(
        messages,
        CHANGED_MARK,
        CHANGED_MARK + " 本会话开始后技能有新增或修改,系统区的技能清单是旧版。需要最新清单用 skill_list,新技能正文用 skill_show 读取;不要因为这条提示中断当前任务。",
      )
    }
    return out
  } catch (err) {
    ctx.log("skill 清单注入跳过: " + errorText(err))
    return out
  }
}

export function apply(ctx: Ctx, config?: any): void {
  const s = settingsOf(config)
  ctx.log("skill-helper(ts) 装配完成,技能数: " + String(s.entries.length) +
    ", autoInject=" + (s.autoInject ? "on" : "off"))

  // autoInject 打开时把技能清单挂到 llm/request:每个新会话的第一轮请求就带着它。
  if (s.autoInject) {
    if (typeof ctx.waterfall !== "function") throw new Error("autoInject 需要宿主提供 ctx.waterfall")
    // 100 排在记忆(120)之后:技能清单是通用方法,记忆是本次请求的具体事实。
    // 头部注入不能 best-effort:worker 忙时被跳过会让头部忽有忽无,整段缓存全废。
    const frozen = new Map<string, string>()
    ctx.waterfall("llm/request", (req: any, next: (v: any) => any) => applyAutoInject(s, ctx, frozen, req, next), { priority: LLM_REQUEST_PRIORITY })
  }

  ctx.tool(
    {
      name: "skill_list",
      summary: "列出可用技能(SKILL.md 的名称与一句话描述)",
      readOnly: true,
      timeoutMs: 10000,
      input: {
        type: "object",
        properties: {
          query: { type: "string", description: "只显示名称/描述/目录名包含该词的技能" },
        },
      },
    },
    (args: any) => {
      const { skills, skipped } = scanAll(s)
      const q = typeof args?.query === "string" ? args.query.trim().toLowerCase() : ""
      const shown = skills.filter(
        (s) => q === "" || s.name.toLowerCase().includes(q) || s.id.toLowerCase().includes(q) || s.description.toLowerCase().includes(q),
      )
      if (shown.length === 0) {
        let msg = "没有技能。技能 id 形如 <workspace|bot|global|plugin>/<skill-id>," +
          "由宿主从 global / bot / workspace / plugin 四个作用域装载。"
        // 读不到的原因要一起给出来:光说"没有技能"会让人以为目录是空的。
        if (skipped.length > 0) msg += "\n跳过的条目: " + skipped.join("; ")
        return msg
      }
      const lines = shown.map(formatOne)
      if (skipped.length > 0) lines.push("跳过的目录: " + skipped.join("; "))
      return "技能(" + shown.length + "):\n" + lines.join("\n")
    },
  )

  ctx.tool(
    {
      name: "skill_show",
      summary: "读取一个技能的 SKILL.md 正文或其附带文件",
      readOnly: true,
      timeoutMs: 15000,
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", description: "技能名或目录名" },
          file: { type: "string", description: "可选:技能目录内的相对文件,如 references/note.md" },
        },
      },
    },
    (args: any) => {
      const skill = findSkillAll(s, args?.name)
      if (typeof args?.file === "string" && args.file.trim() !== "") {
        const p = withinSkill(skill, args.file)
        try {
          const text = truncate(read(p), MAX_BODY)
          touchSkill(skill)
          return text
        } catch (err) {
          throw new Error("读取技能文件 " + p + " 失败: " + errorText(err))
        }
      }
      const fm = parseSkill(
        (() => {
          // 插件自带技能的正文已由宿主读好送进来(插件目录不在 fs 的虚拟根下,
          // 这里再 read() 只会得到 EDENIED)。工作区技能才走文件。
          if (skill.fromPlugin) return skill.body
          try {
            return read(skill.path)
          } catch (err) {
            throw new Error("读取技能 " + skill.id + " 失败: " + errorText(err))
          }
        })(),
      )
      const files = siblings(skill)
      const head =
        "技能: " + (fm.name || skill.id) + " (" + skill.id + ")\n" +
        "描述: " + (fm.description || "(没有描述)") + "\n" +
        "版本: " + (fm.version || "(未标注)") + "\n" +
        "路径: " + skill.path + "\n"
      const tail =
        (files.length > 0 ? "\n附带文件: " + files.join(", ") + "\n" : "") +
        "\n---\n" +
        truncate(fm.body.trim(), MAX_BODY)
      touchSkill(skill)
      return head + tail
    },
  )

  ctx.tool(
    {
      name: "skill_scaffold",
      summary: "新建一个技能目录与 SKILL.md(不覆盖已有技能);scope=bot 只给当前机器人,leader 给整个编排",
      timeoutMs: 15000,
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", description: "技能显示名,如 PDF 处理" },
          description: { type: "string", description: "一句话说明什么时候用这个技能" },
          version: { type: "string", description: "技能版本(可选,默认 1.0.0)" },
          id: { type: "string", description: "目录名(可选,默认由名称生成)" },
          scope: {
            type: "string",
            enum: ["workspace", "bot", "leader"],
            description:
              "作用域:workspace=这个项目自带(跟着仓库走,默认);bot=只给当前机器人(它自己的家目录);" +
              "leader=整个编排共享",
          },
        },
      },
    },
    (args: any) => {
      const name = typeof args?.name === "string" ? args.name.trim() : ""
      if (name === "") throw new Error("name 不能为空")
      const id = (typeof args?.id === "string" && args.id.trim() !== "" ? args.id.trim() : slugify(name))
      if (id === "" || !/^[a-z0-9][a-z0-9-]*$/.test(id)) {
        throw new Error("技能目录名必须是小写字母/数字/-: " + id)
      }
      const scope = typeof args?.scope === "string" && args.scope.trim() !== "" ? args.scope.trim() : "workspace"
      let root = s.scaffoldWorkspace
      if (scope === "bot") {
        if (s.scaffoldBot === "") {
          throw new Error("bot 作用域在本会话不可写:宿主没有给出当前机器人的家目录")
        }
        root = s.scaffoldBot
      } else if (scope === "leader") {
        if (s.scaffoldLeader === "") {
          throw new Error("leader 作用域在本会话不可写:当前会话没有编排上下文")
        }
        root = s.scaffoldLeader
      } else if (scope !== "workspace") {
        throw new Error("未知作用域 " + scope + ";可用 workspace / bot / leader")
      }
      const dir = root + "/" + id
      const path = dir + "/SKILL.md"
      try {
        read(path)
        throw new Error("技能已存在: " + path)
      } catch (err) {
        const msg = errorText(err)
        if (/已存在/.test(msg)) throw err
        if (!/not found|no such|ENOENT|不存在/i.test(msg)) throw new Error("检查 " + path + " 失败: " + msg)
      }
      const description = typeof args?.description === "string" ? args.description.trim() : ""
      const version = typeof args?.version === "string" && args.version.trim() !== ""
        ? args.version.trim()
        : "1.0.0"
      if (!/^[0-9A-Za-z][0-9A-Za-z.+_-]{0,31}$/.test(version)) {
        throw new Error("version 只能由字母、数字与 . + _ - 组成（最长 32 字，且以字母或数字开头）")
      }
      const content =
        "---\n" +
        "name: " + name + "\n" +
        "description: " + description + "\n" +
        "version: " + version + "\n" +
        "---\n\n" +
        "# " + name + "\n\n" +
        (description === "" ? "" : description + "\n\n") +
        "在这里写触发条件、步骤与注意事项;附带文件可放在 references/、scripts/ 下。\n"
      try {
        write(path, content, true)
      } catch (err) {
        throw new Error("写入 " + path + " 失败: " + errorText(err))
      }
      const where = scope === "bot" ? "bot/" + id + "(只给当前机器人)" : scope + "/" + id
      return "已创建技能 " + path + "(" + where + ")\n提示: skill_list 立刻能看到它(每次调用都重新扫盘);" +
        "自动注入的清单在下一次模型请求时刷新。"
    },
  )
}
