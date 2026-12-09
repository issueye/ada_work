// skill-helper:把「技能」(SKILL.md + 附带文件)暴露成模型工具。
//
// 技能是数据不是代码:每个技能一个目录,里面放 SKILL.md(带 YAML 头),
// 可以有 references/、scripts/ 等附带文件。本插件只做扫描、解析、读取与生成,
// 实际文件操作全部经宿主注入的 ada:fs;路径限制、只读与沙箱由 fs 策略负责。

import { list, read, write } from "ada:fs"
import { insertSystemSection, hasSystemSection } from "ada:prompt"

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
  waterfall?: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}
type Entry = { Path: string; Name: string; Kind: string; Size: number }

// 默认扫描两处:工作区根的 skills/,以及 .ada/skills(隐藏目录更贴近本机习惯)。
const DEFAULT_ROOTS = ["/workspace/skills", "/workspace/.ada/skills"]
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

// Settings 是解析后的配置:工具用 roots,autoInject 决定是否在 llm/request 注入清单。
type Settings = {
  roots: string[]
  pluginSkills: PluginSkill[]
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
  return {
    roots: rootsOf(config),
    pluginSkills: Array.isArray(config?.pluginSkills) ? (config.pluginSkills as PluginSkill[]) : [],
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

// asVirtual 只做词法归一:绝对路径原样,相对路径挂到 /workspace。
function asVirtual(value: unknown): string {
  if (typeof value !== "string" || value.trim() === "") throw new Error("path 不能为空")
  const p = value.trim()
  if (p.includes("\u0000")) throw new Error("path 非法")
  return p.startsWith("/") ? p : "/workspace/" + p
}

function rootsOf(config: any): string[] {
  const raw = config?.roots
  if (!Array.isArray(raw) || raw.length === 0) return DEFAULT_ROOTS
  const out: string[] = []
  for (const item of raw) {
    if (typeof item !== "string" || item.trim() === "") continue
    out.push(asVirtual(item))
  }
  return out.length === 0 ? DEFAULT_ROOTS : out
}

type Frontmatter = { name: string; description: string; body: string; always: boolean }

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
    body,
    always: /^(1|true|yes)$/i.test((meta["always"] || "").trim()),
  }
}

type Skill = {
  id: string
  name: string
  description: string
  path: string
  dir: string
  body: string
  always: boolean
  // fromPlugin 表示这条技能来自插件清单:正文已由宿主读好,不再走 ada:fs。
  fromPlugin?: boolean
}

// scan 扫描所有根目录的下一层:每个目录里找 SKILL.md(或 skill.md)即为一个技能。
function scan(roots: string[]): { skills: Skill[]; skipped: string[] } {
  const skills: Skill[] = []
  const skipped: string[] = []
  for (const root of roots) {
    let entries: Entry[]
    try {
      entries = list(root, false, MAX_SKILLS) as Entry[]
    } catch (err) {
      const msg = errorText(err)
      if (!/not found|no such|ENOENT|不存在/i.test(msg)) skipped.push(root + ": " + msg)
      continue
    }
    for (const entry of entries) {
      if (entry.Kind !== "dir") continue
      const dir = (entry.Path || root + "/" + entry.Name).replace(/\/+$/, "")
      let fileName = ""
      let raw = ""
      for (const candidate of ["SKILL.md", "skill.md"]) {
        try {
          raw = read(dir + "/" + candidate)
          fileName = candidate
          break
        } catch (err) {
          continue
        }
      }
      if (fileName === "") {
        skipped.push(dir + ": 缺少 SKILL.md")
        continue
      }
      const fm = parseSkill(raw)
      skills.push({
        id: entry.Name,
        name: fm.name || entry.Name,
        description: fm.description,
        path: dir + "/" + fileName,
        dir,
        body: fm.body,
        always: fm.always,
      })
    }
  }
  skills.sort((a, b) => a.name.localeCompare(b.name))
  return { skills, skipped }
}

// scanAll 是「工作区技能 + 插件自带技能」的合并结果。
//
// 同 id 时**工作区优先**:用户可以把某个插件技能复制到工作区改出自己的版本,
// 而不必关掉插件。
function scanAll(s: Settings): { skills: Skill[]; skipped: string[] } {
  const out = scan(s.roots)
  const seen: { [id: string]: boolean } = {}
  for (const sk of out.skills) seen[sk.id.toLowerCase()] = true
  for (const p of s.pluginSkills) {
    const name = typeof p.name === "string" ? p.name.trim() : ""
    const path = typeof p.path === "string" ? p.path.trim() : ""
    if (name === "" || path === "") continue
    const dir = path.replace(/[\\/][^\\/]*$/, "")
    const id = dir.replace(/^.*[\\/]/, "") || name
    if (seen[id.toLowerCase()]) continue
    seen[id.toLowerCase()] = true
    out.skills.push({
      id,
      name,
      description: typeof p.description === "string" ? p.description : "",
      path,
      dir,
      // 正文由宿主读好送进来;这里不再解析 frontmatter,清单里的描述是权威的。
      body: typeof p.body === "string" ? p.body : "",
      always: false,
      fromPlugin: true,
    })
  }
  out.skills.sort((a, b) => a.name.localeCompare(b.name))
  return out
}

// findSkillAll 按名称或 id 找技能,同时搜索插件自带技能。
function findSkillAll(s: Settings, name: unknown): Skill {
  if (typeof name !== "string" || name.trim() === "") throw new Error("name 不能为空")
  const want = name.trim().toLowerCase()
  const { skills } = scanAll(s)
  for (const sk of skills) {
    if (sk.id.toLowerCase() === want || sk.name.toLowerCase() === want) return sk
  }
  const names = skills.map((sk) => sk.name + "(" + sk.id + ")").join(", ")
  throw new Error("找不到技能 " + name + ";可用技能: " + (names === "" ? "(无)" : names))
}

// format 把技能渲染成模型可读的几行:名称、目录、描述。
function formatOne(s: Skill): string {
  const desc = s.description === "" ? "(没有描述)" : s.description
  return "- " + s.name + " (" + s.id + "): " + desc + "  [" + s.dir + "]"
}

function siblings(s: Skill): string[] {
  try {
    const entries = list(s.dir, true, MAX_FILES) as Entry[]
    const out: string[] = []
    for (const e of entries) {
      if (e.Kind === "dir") continue
      const rel = e.Path.startsWith(s.dir + "/") ? e.Path.slice(s.dir.length + 1) : e.Name
      if (e.Name === "SKILL.md" || e.Name === "skill.md") continue
      out.push(rel)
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
  return s.dir + "/" + rel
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
function clipRunes(s: string, n: number): string {
  const chars = Array.from(s)
  if (chars.length <= n) return s
  return chars.slice(0, n).join("") + "…"
}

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

// applyAutoInject 是 llm/request 的中间件:先让下游处理请求,再在首条 system 之后
// 插入技能清单与 always 技能的正文。新会话开局就能看到有哪些技能与必须遵守的做法。
//
// 注入只改请求、不写进 session,所以每轮都重新注入(与 memory autoRecall 同语义):
// 否则第二轮起模型就看不到清单了。扫描失败/没有技能时原样返回,绝不让模型请求失败。
function applyAutoInject(s: Settings, ctx: Ctx, req: any, next: (v: any) => any): any {
  const out = next(req)
  if (!s.autoInject) return out
  try {
    const base = out !== null && typeof out === "object" ? out : req
    if (base === null || typeof base !== "object") return out
    const messages = Array.isArray(base.messages) ? base.messages : null
    if (messages === null) return out
    if (hasSystemSection(messages, INDEX_MARK)) return out
    const { skills } = scanAll(s)
    if (skills.length === 0) return out
    let text = skillIndexText(skills, s.maxIndexSkills, s.maxDescRune)
    if (text.length > s.maxIndexBytes) {
      text = clipRunes(text, s.maxIndexBytes) + "\n…(技能清单已按预算截断,用 skill_list 查看全部)"
    }
    const preload = alwaysPreloadText(skills, s.maxPreloadBytes)
    if (preload !== "") text += "\n\n" + preload
    // 去重与插入位置由 ada:prompt 统一,避免每个注入者各写一份 splice。
    insertSystemSection(messages, INDEX_MARK, text)
    return out
  } catch (err) {
    ctx.log("skill 清单注入跳过: " + errorText(err))
    return out
  }
}

export function apply(ctx: Ctx, config?: any): void {
  const s = settingsOf(config)
  ctx.log("skill-helper(ts) 装配完成,技能根: " + s.roots.join(", ") +
    ", autoInject=" + (s.autoInject ? "on" : "off"))

  // autoInject 打开时把技能清单挂到 llm/request:每个新会话的第一轮请求就带着它。
  if (s.autoInject) {
    if (typeof ctx.waterfall !== "function") throw new Error("autoInject 需要宿主提供 ctx.waterfall")
    // 100 排在记忆(120)之后:技能清单是通用方法,记忆是本次请求的具体事实。
    ctx.waterfall("llm/request", (req: any, next: (v: any) => any) => applyAutoInject(s, ctx, req, next), 100)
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
        return "没有技能。在 skills/<id>/SKILL.md 放置技能文件;扫描根: " + s.roots.join(", ")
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
          return truncate(read(p), MAX_BODY)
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
        "路径: " + skill.path + "\n"
      const tail =
        (files.length > 0 ? "\n附带文件: " + files.join(", ") + "\n" : "") +
        "\n---\n" +
        truncate(fm.body.trim(), MAX_BODY)
      return head + tail
    },
  )

  ctx.tool(
    {
      name: "skill_scaffold",
      summary: "新建一个技能目录与 SKILL.md(不覆盖已有技能)",
      timeoutMs: 15000,
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", description: "技能显示名,如 PDF 处理" },
          description: { type: "string", description: "一句话说明什么时候用这个技能" },
          id: { type: "string", description: "目录名(可选,默认由名称生成)" },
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
      const root = s.roots[0]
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
      const content =
        "---\n" +
        "name: " + name + "\n" +
        "description: " + description + "\n" +
        "---\n\n" +
        "# " + name + "\n\n" +
        (description === "" ? "" : description + "\n\n") +
        "在这里写触发条件、步骤与注意事项;附带文件可放在 references/、scripts/ 下。\n"
      try {
        write(path, content, true)
      } catch (err) {
        throw new Error("写入 " + path + " 失败: " + errorText(err))
      }
      return "已创建技能 " + path + "\n提示: skill_show name=" + id + " 可回读;" +
        "skill_list 立刻能看到它(每次调用都重新扫描);" +
        "如果开了 autoInject,下一次模型请求就会带上这份清单。"
    },
  )
}
