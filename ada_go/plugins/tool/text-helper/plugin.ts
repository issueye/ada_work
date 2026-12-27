// text-helper:把 fs seam 的读写/编辑/搜索/列目录暴露成模型工具。
//
// 这是仓库里**唯一**的文件工具实现(原 `plugins/tool/fs` 已并入本插件)。
// 路径限制、只读/沙箱由 fs 实现与策略负责;本插件只做参数校验、路径归一化
// 与结果格式化,实际文件操作全部经宿主注入模块 ada:fs。
import { read, write, edit, search, list } from "ada:fs"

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
}

type Match = { Path: string; Line: number; Text: string }
type Entry = { Path: string; Name: string; Kind: string; Size: number }

// VIRTUAL_ROOTS 是 fs 实现认识的虚拟根:这些路径不再嵌套 /host。
const VIRTUAL_ROOTS = ["/workspace", "/tmp", "/host", "/plugin"]

// 单次读取与单次搜索结果的模型侧预算。
//
// 工具结果会进会话、之后每一轮请求都带着它:一次 200 KB 的文件读取不是「多花
// 200 KB」,而是之后每轮都多 200 KB,并把上游前缀缓存的命中率一起拖下来
// (实测见 docs/prompt-cache.md)。所以 read_file 默认有界、按行分页
// (startLine/endLine/limit 都是行数,不是字节——模型按行思考,字节
// 语义曾让它反复小步读、始终读不到目标段),search_files 只保留片段。
// 单次返回另有 32 KiB 字节封顶,截断时明示总行数与续读行号。
const READ_MAX_BYTES = 32 << 10
const READ_NOTE_RESERVE = 512
const SEARCH_MATCH_RUNES = 240
const SEARCH_MAX_BYTES = 32 << 10

// hostVirtual 把宿主绝对路径编成 /host/...:E:\codes\x → /host/E:/codes/x,
// /home/x → /host/home/x。工作区内的绝对路径同样走这里,由 fs-local 交回
// /workspace 解析;根外路径是否放行由权限档位决定。
function hostVirtual(p: string): string {
  const slash = p.replace(/\\/g, "/")
  return slash.startsWith("/") ? "/host" + slash : "/host/" + slash
}

// asPath 只做词法归一:相对路径挂到 /workspace,虚拟路径原样,宿主绝对路径
// 编成 /host/...;真实越界、符号链接与权限判定由 fs 实现与策略负责。
function asPath(value: unknown): string {
  if (typeof value !== "string" || value.trim() === "") throw new Error("path 不能为空")
  const p = value.trim()
  if (p.includes("\u0000")) throw new Error("path 非法")
  if (p.startsWith("\\\\") || p.startsWith("//")) throw new Error("不支持 UNC 路径: " + p)
  if (/^[A-Za-z]:/.test(p)) {
    if (!/^[A-Za-z]:[\\/]/.test(p)) throw new Error("盘符路径必须是绝对路径: " + p)
    return hostVirtual(p)
  }
  if (p.startsWith("/")) {
    if (VIRTUAL_ROOTS.some((root) => p === root || p.startsWith(root + "/"))) return p
    return hostVirtual(p)
  }
  return "/workspace/" + p
}

// clampLimit 给搜索/列目录一个有界默认值:不传就用 200,超过 1000 直接截到上限,
// 避免脚本用一个巨大 limit 把整个工作区拉进模型上下文。
function clampLimit(value: unknown, def: number, max: number): number {
  const n = Number(value)
  if (!Number.isFinite(n) || n <= 0) return def
  if (n > max) return max
  return Math.floor(n)
}

// utf8Len 数的是字节数而不是字符数:模型需要知道写入了多少字节。
function utf8Len(s: string): number {
  let n = 0
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    if (c < 0x80) n += 1
    else if (c < 0x800) n += 2
    else if (c >= 0xd800 && c <= 0xdbff) {
      n += 4
      i++
    } else n += 3
  }
  return n
}

// splitLines 按行切分并保留每行原换行(CRLF/LF 原样),末行无换行
// 也算一行;空文件 0 行。read_file 返回原文不加行号,模型可直接
// 把片段用作 edit_file 的 old。
function splitLines(s: string): string[] {
  if (s === "") return []
  const lines: string[] = []
  let start = 0
  for (let i = 0; i < s.length; i++) {
    if (s[i] === "\n") {
      lines.push(s.slice(start, i + 1))
      start = i + 1
    }
  }
  if (start < s.length) lines.push(s.slice(start))
  return lines
}

// clipBytes 把超长单行按字节预算裁剪,UTF-8 字符边界收口。
function clipBytes(s: string, limit: number): string {
  let bytes = 0
  for (let i = 0; i < s.length; ) {
    const cp = s.codePointAt(i)
    if (cp === undefined) break
    const size = cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4
    if (bytes + size > limit) return s.slice(0, i)
    bytes += size
    i += cp > 0xffff ? 2 : 1
  }
  return s
}

// clipAround 把一条命中裁成「命中位置附近」的片段,保留头尾省略号。
function clipAround(text: string, query: string, maxRunes: number): string {
  const chars = Array.from(text)
  if (chars.length <= maxRunes) return text
  const at = text.indexOf(query)
  const runeAt = at < 0 ? 0 : Array.from(text.slice(0, at)).length
  const half = Math.floor(maxRunes / 2)
  let start = Math.max(0, runeAt - half)
  let end = Math.min(chars.length, start + maxRunes)
  start = Math.max(0, end - maxRunes)
  return (start > 0 ? "…" : "") + chars.slice(start, end).join("") + (end < chars.length ? "…" : "")
}

// nonNegInt 解析行号这类允许 0 的整数参数(0 表示未传)。
function nonNegInt(value: unknown): number {
  const n = Number(value)
  if (!Number.isFinite(n) || n <= 0) return 0
  return Math.floor(n)
}

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

// fail 统一抛中文上下文错误:底层错误原样透出会丢掉"哪个操作、哪个路径失败"。
function fail(msg: string): never {
  throw new Error(msg)
}

export function apply(ctx: Ctx): void {
  ctx.log("text-helper(ts) 装配完成")

  ctx.tool(
    {
      name: "read_file",
      summary: "读取文本文件的首选工具(工作区内,或完全权限下的宿主绝对路径;按行读:startLine/endLine/limit 都是行数),不要改用 shell 的 Get-Content/cat 读取",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["path"],
        properties: {
          path: { type: "string", description: "相对 /workspace 的路径、虚拟路径,或宿主绝对路径(如 E:/codes/x;工作区外仅完全权限可读)" },
          startLine: { type: "integer", description: "从第几行开始读(1 起,缺省 1)" },
          endLine: { type: "integer", description: "读到第几行(含,缺省读到文件尾或字节封顶)" },
          limit: { type: "integer", description: "本次最多读多少行(缺省不限行数;单次另有 32KiB 字节封顶,截断会明示续读行号)" },
          offset: { type: "integer", description: "旧参数,等同 startLine(行号,不是字节)" },
        },
      },
    },
    (args: any) => {
      const path = asPath(args?.path)
      const startLine = Math.max(1, nonNegInt(args?.startLine) || nonNegInt(args?.offset) || 1)
      const endLine = nonNegInt(args?.endLine)
      const limit = nonNegInt(args?.limit)
      try {
        const content = read(path)
        const lines = splitLines(content)
        const total = lines.length
        if (total === 0) return "（空文件）"
        if (startLine > total) {
          return "（startLine " + startLine + " 超出文件末尾:共 " + total + " 行;行号从 1 起,不是字节偏移）"
        }
        let last = total
        if (endLine > 0) last = Math.min(last, endLine)
        if (limit > 0) last = Math.min(last, startLine + limit - 1)
        if (last < startLine) last = startLine
        // 整文件一次读完且不超字节封顶:原样返回,不加提示行。
        if (startLine === 1 && last === total && utf8Len(content) <= READ_MAX_BYTES) return content
        const budget = READ_MAX_BYTES - READ_NOTE_RESERVE
        const picked: string[] = []
        let bytes = 0
        let end = startLine - 1
        for (let i = startLine - 1; i < last; i++) {
          const size = utf8Len(lines[i])
          if (picked.length > 0 && bytes + size > budget) break
          if (picked.length === 0 && size > budget) {
            picked.push(clipBytes(lines[i], budget))
            end = i + 1
            break
          }
          picked.push(lines[i])
          bytes += size
          end = i + 1
        }
        const parts: string[] = []
        if (startLine > 1) parts.push("…（前 " + (startLine - 1) + " 行已跳过,共 " + total + " 行）")
        parts.push(picked.join(""))
        if (end < total) {
          parts.push("…（本次返回第 " + startLine + "–" + end + " 行,共 " + total +
            " 行;继续读用 startLine=" + (end + 1) + "）")
        } else {
          parts.push("…（本次返回第 " + startLine + "–" + end + " 行,共 " + total + " 行,已到文件尾）")
        }
        return parts.join("\n")
      } catch (err) {
        fail("读取 " + path + " 失败: " + errorText(err))
      }
    },
  )

  ctx.tool(
    {
      name: "write_file",
      tags: ["write"],
      summary: "写入工作区文本文件(原子写)",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["path", "content"],
        properties: {
          path: { type: "string", description: "虚拟路径或宿主绝对路径(工作区外仅完全权限可写)" },
          content: { type: "string", description: "文件完整新内容" },
        },
      },
    },
    (args: any) => {
      const path = asPath(args?.path)
      if (typeof args?.content !== "string") fail("content 必须是字符串")
      try {
        write(path, args.content, true)
      } catch (err) {
        fail("写入 " + path + " 失败: " + errorText(err))
      }
      return "已写入 " + path + "(" + utf8Len(args.content) + " bytes)"
    },
  )

  ctx.tool(
    {
      name: "edit_file",
      tags: ["write"],
      summary: "精确替换文本(read-before-edit);参数是 path/old/new(不是 old_string/new_string);换行 CRLF/LF 自动归一,old/new 直接用 LF 即可,不要写 \\r\\n 字面转义",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["path", "old", "new"],
        properties: {
          path: { type: "string", description: "虚拟路径或宿主绝对路径(工作区外仅完全权限可编辑)" },
          old: { type: "string", description: "要被替换的原文片段,与文件内容逐字一致(换行除外:CRLF 文件也直接用 LF,宿主自动转换)" },
          new: { type: "string", description: "替换后的新文本(换行同 old,宿主保持文件原换行写回)" },
          all: { type: "boolean", description: "是否替换全部" },
        },
      },
    },
    (args: any) => {
      const path = asPath(args?.path)
      if (typeof args?.old !== "string" || args.old === "") fail("old 不能为空")
      if (typeof args?.new !== "string") fail("new 必须是字符串")
      try {
        const res = edit(path, args.old, args.new, args.all === true) as any
        const n = typeof res === "number" ? res : res?.replacements
        const note = typeof res === "object" && res?.note ? ";" + res.note : ""
        return "已替换 " + n + " 处(" + path + note + ")"
      } catch (err) {
        fail("编辑 " + path + " 失败: " + errorText(err))
      }
    },
  )

  ctx.tool(
    {
      name: "search_files",
      summary: "在工作区按字面搜索确切文本(找定义/相关实现先用 search_code,若可用);不要改用 shell 的 Select-String/grep",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["query"],
        properties: {
          query: { type: "string" },
          path: { type: "string", description: "缺省为 /workspace;可给虚拟路径或宿主绝对路径(工作区外仅完全权限可搜)" },
          limit: { type: "integer", description: "缺省 200,上限 1000" },
        },
      },
    },
    (args: any) => {
      if (typeof args?.query !== "string" || args.query.trim() === "") fail("query 不能为空")
      const path = typeof args?.path === "string" && args.path !== "" ? asPath(args.path) : "/workspace"
      const limit = clampLimit(args?.limit, 200, 1000)
      let matches: Match[]
      try {
        matches = search(args.query, path, limit) as Match[]
      } catch (err) {
        fail("搜索失败: " + errorText(err))
      }
      if (matches.length === 0) return "(无匹配)"
      // 一条命中可能是一整行 JSON/日志(几十 KB):只保留命中位置附近的片段,
      // 并给整份结果一个字节预算,避免搜索把半个工作区灌进上下文。
      const lines: string[] = []
      let bytes = 0
      for (const m of matches) {
        const line = m.Path + ":" + m.Line + ": " + clipAround(m.Text, args.query, SEARCH_MATCH_RUNES)
        const size = utf8Len(line) + 1
        if (lines.length > 0 && bytes + size > SEARCH_MAX_BYTES) break
        lines.push(line)
        bytes += size
      }
      let out = lines.join("\n")
      if (lines.length < matches.length) {
        out += "\n…（已显示 " + lines.length + "/" + matches.length + " 条;缩小 path 或换更具体的关键词）"
      }
      return out
    },
  )

  ctx.tool(
    {
      name: "list_dir",
      summary: "列出工作区目录的首选工具,不要改用 shell 的 Get-ChildItem/ls 列出文件",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        properties: {
          path: { type: "string", description: "缺省为 /workspace;可给虚拟路径或宿主绝对路径(工作区外仅完全权限可列)" },
          recursive: { type: "boolean" },
          limit: { type: "integer", description: "缺省 200,上限 1000" },
        },
      },
    },
    (args: any) => {
      const path = typeof args?.path === "string" && args.path !== "" ? asPath(args.path) : "/workspace"
      const recursive = args?.recursive === true
      const limit = clampLimit(args?.limit, 200, 1000)
      // 多取一条来判断「是否被截断」;Limit 是展示上限,不是错误阈值。
      const probe = limit + 1
      let entries: Entry[]
      try {
        entries = list(path, recursive, probe) as Entry[]
      } catch (err) {
        fail("列目录失败: " + errorText(err))
      }
      const more = entries.length > limit
      if (more) entries = entries.slice(0, limit)
      if (entries.length === 0) return "(空目录)"
      const body = entries.map((e) => e.Kind + " " + e.Path).join("\n")
      if (!more) return body
      return body + "\n…（已显示前 " + limit + " 项，可能还有更多；调大 limit 或指定子目录）"
    },
  )
}
