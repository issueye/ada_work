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
      summary: "读取文本文件(工作区内,或完全权限下的宿主绝对路径)",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["path"],
        properties: {
          path: { type: "string", description: "相对 /workspace 的路径、虚拟路径,或宿主绝对路径(如 E:/codes/x;工作区外仅完全权限可读)" },
        },
      },
    },
    (args: any) => {
      const path = asPath(args?.path)
      try {
        return read(path)
      } catch (err) {
        fail("读取 " + path + " 失败: " + errorText(err))
      }
    },
  )

  ctx.tool(
    {
      name: "write_file",
      summary: "写入工作区文本文件(原子写)",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["path", "content"],
        properties: {
          path: { type: "string", description: "虚拟路径或宿主绝对路径(工作区外仅完全权限可写)" },
          content: { type: "string" },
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
      summary: "精确替换文本(read-before-edit)",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["path", "old", "new"],
        properties: {
          path: { type: "string", description: "虚拟路径或宿主绝对路径(工作区外仅完全权限可编辑)" },
          old: { type: "string" },
          new: { type: "string" },
          all: { type: "boolean", description: "是否替换全部" },
        },
      },
    },
    (args: any) => {
      const path = asPath(args?.path)
      if (typeof args?.old !== "string" || args.old === "") fail("old 不能为空")
      if (typeof args?.new !== "string") fail("new 必须是字符串")
      try {
        const n = edit(path, args.old, args.new, args.all === true)
        return "已替换 " + n + " 处(" + path + ")"
      } catch (err) {
        fail("编辑 " + path + " 失败: " + errorText(err))
      }
    },
  )

  ctx.tool(
    {
      name: "search_files",
      summary: "在工作区搜索文本",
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
      return matches.map((m) => m.Path + ":" + m.Line + ": " + m.Text).join("\n")
    },
  )

  ctx.tool(
    {
      name: "list_dir",
      summary: "列出工作区目录",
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
