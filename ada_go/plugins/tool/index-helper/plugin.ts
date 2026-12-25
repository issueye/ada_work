// index-helper:项目代码索引的模型入口。
//
// 索引不在这里:ada_index 由宿主持有(全局级侧车,按会话工作区注入 root),
// 插件只把 search_code 转成宿主反向方法 index.search,再把命中格式化成
// 模型可读文本。工具不传 root——传了就等于让模型自己声明检索范围,
// 与 memory-helper「身份由宿主按会话解析」是同一条约束。
//
// 索引不可用(无宿主连接、宿主无 index 扩展、索引未建/报错)时工具明确
// 失败并提示回退 search_files:不静默降级成字面搜索冒充索引结果,
// 也不伪造命中。字面精确搜索本来就该走 search_files。

import { invoke } from "ada:host"
import { errText, fail, clipRunes } from "ada:tool"

const DEFAULT_LIMIT = 10
const MAX_LIMIT = 50
// snippet 是块级片段,可能整段函数体:截到够判断相关性即可,
// 细节让模型 read_file 按行号去读,不要把索引结果灌满上下文。
const SNIPPET_RUNES = 400

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}
type Hit = {
  path?: string
  line?: number
  endLine?: number
  symbol?: string
  snippet?: string
  score?: number
}
type SearchResult = {
  hits?: Hit[]
  generation?: number
  coverage?: number
  pending?: number
  model?: unknown
}

function clampInt(v: any, fallback: number, lo: number, hi: number): number {
  const n = Number(v)
  if (!Number.isFinite(n)) return fallback
  return Math.max(lo, Math.min(hi, Math.floor(n)))
}

// coveragePct 把宿主的覆盖率归一成百分数:0–1 的分数与 0–100 的百分数
// 都接受,缺失/非法按 0 处理(尾行会如实标注,不假装全覆盖)。
function coveragePct(coverage: unknown): number {
  const n = Number(coverage)
  if (!Number.isFinite(n) || n <= 0) return 0
  const pct = n <= 1 ? n * 100 : n
  return Math.min(100, pct)
}

// modelState 把宿主的模型状态归一成可读文本:字符串原样、布尔映射
// ready/disabled、对象取 state/status/name;都拿不到就是「未知」,
// 未知不算 ready(尾行照常标注)。
function modelState(model: unknown): string {
  if (typeof model === "string" && model.trim() !== "") return model.trim()
  if (typeof model === "boolean") return model ? "ready" : "disabled"
  if (model !== null && typeof model === "object") {
    const m = model as any
    if (typeof m.ready === "boolean") return m.ready ? "ready" : "disabled"
    for (const key of ["state", "status", "name", "id"]) {
      if (typeof m[key] === "string" && m[key].trim() !== "") return m[key].trim()
    }
  }
  return "未知"
}

function fmtHit(hit: Hit): string {
  const path = String(hit.path || "")
  const line = Number(hit.line) || 0
  const endLine = Number(hit.endLine) || 0
  let head = path + ":" + String(line)
  if (endLine > line) head += "-" + String(endLine)
  const symbol = typeof hit.symbol === "string" ? hit.symbol.trim() : ""
  if (symbol !== "") head += " " + symbol
  const snippet = typeof hit.snippet === "string" ? hit.snippet.trim() : ""
  if (snippet === "") return head
  const body = clipRunes(snippet, SNIPPET_RUNES)
    .split("\n")
    .map((l) => "  " + l)
    .join("\n")
  return head + "\n" + body
}

// freshnessTail 是索引新鲜度尾行:全新鲜(覆盖满、无待更新)且模型 ready
// 时省略——常态下不给模型添噪音;只要有一项不达标就整行标注,
// 让模型知道结果可能漏检/过期,必要时回退 search_files 复核。
function freshnessTail(res: SearchResult): string {
  const pct = coveragePct(res.coverage)
  const pending = Math.max(0, Math.floor(Number(res.pending) || 0))
  const model = modelState(res.model)
  if (pending === 0 && pct >= 99.95 && model === "ready") return ""
  const generation = Number(res.generation)
  const genText = Number.isFinite(generation) ? String(Math.floor(generation)) : "未知"
  return "（索引 generation " + genText + "，覆盖 " + String(Math.round(pct)) +
    "%，" + String(pending) + " 个文件待更新，模型 " + model + "）"
}

function unavailable(err: unknown): any {
  return fail("代码索引不可用: " + errText(err) + "。请回退 search_files 做字面搜索。")
}

export function apply(ctx: Ctx): void {
  ctx.log("index-helper 装配完成(source=host.index)")

  ctx.tool({
    name: "search_code",
    summary: "按语义/符号检索当前会话工作区的代码索引(找定义、相关实现、调用点),只覆盖工作区、不含宿主源码等工作区外目录;字面精确匹配仍用 search_files。索引不可用时会明确报错,届时回退 search_files",
    readOnly: true,
    timeoutMs: 30000,
    input: {
      type: "object", required: ["query"],
      properties: {
        query: { type: "string", minLength: 1, description: "检索词:符号名、概念或自然语言描述" },
        limit: { type: "integer", minimum: 1, maximum: MAX_LIMIT, description: "返回条数,默认 " + DEFAULT_LIMIT },
        mode: { type: "string", description: "检索模式(宿主定义,如 hybrid/lexical/semantic;省略用宿主默认)" },
      },
    },
  }, (args: any) => {
    const query = String((args && args.query) || "").trim()
    if (query === "") return fail("search_code 需要 query")
    const params: any = { query, limit: clampInt(args && args.limit, DEFAULT_LIMIT, 1, MAX_LIMIT) }
    const mode = String((args && args.mode) || "").trim()
    if (mode !== "") params.mode = mode
    let res: SearchResult
    try {
      res = invoke("index.search", params) as SearchResult
    } catch (err) {
      return unavailable(err)
    }
    if (res === null || typeof res !== "object" || !Array.isArray(res.hits)) {
      return unavailable(new Error("宿主返回的索引结果形状无效"))
    }
    // 空结果必须明示检索范围:索引只覆盖当前会话工作区,无匹配不等于
    // 代码不存在——工作区外(宿主源码等)本就查不到,不说清模型会把
    // 「范围外」误读成「没有」,或反过来反复换词重试索引。
    const lines = res.hits.length === 0
      ? ["(无匹配:索引只覆盖当前会话工作区,工作区外代码查不到;确切字符串用 search_files,工作区外路径按权限用 search_files/run_shell 核对)"]
      : res.hits.map(fmtHit)
    const tail = freshnessTail(res)
    if (tail !== "") lines.push(tail)
    return {
      status: "ok",
      content: lines.join("\n"),
      details: {
        generation: res.generation,
        coverage: res.coverage,
        pending: res.pending,
        model: res.model,
        hits: res.hits.length,
      },
    }
  })
}
