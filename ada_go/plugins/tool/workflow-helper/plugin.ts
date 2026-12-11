// workflow-helper:把多步工作写成一条流程,一次跑完,把每步结果交回模型。
//
// 为什么是数据:流程(顺序、条件、重试、超时)是配置不是代码。定义放在工作区
// `workflows/*.json`,模型可以直接用 write_file 写一条新流程,不需要重启进程。
//
// 为什么不用 platform/flow:flow 的步骤词汇是「调内核服务」(service/method),
// 而模型要的是「调工具 / 派子代理 / 问模型」。这里只借 flow 的语义约定
// (when 表达式、步骤结果写进值表、重试与超时、检查点),不复制它的实现——
// 让 L2 引擎认识 agent 词汇会违反 P1/P2。
//
// 已知边界(docs/tool-workflow-helper.md):
//   - 并行分支不支持:jsrt 单线程、宿主工具调用是同步的,Promise.all 也不能真并发。
//     需要并行时用 subagent(各自跑在宿主的执行链上)或 background-helper。
//   - 检查点写 `<工作区>/.ada/workflow/runs/<runId>.json`,只用于本机「继续跑完」。
//   - event 步骤(派发事件)不提供:流程只做「调能力」,不做广播。

import { list as listFs, read, write } from "ada:fs"
import { invoke } from "ada:tools"
import { run as runSubagent } from "ada:subagent"
import { complete } from "ada:llm"

const LIST_TOOL = "workflow_list"
const SHOW_TOOL = "workflow_show"
const RUN_TOOL = "workflow_run"

const DEFAULT_DIR = "/workspace/workflows"
const RUNS_DIR = "/workspace/.ada/workflow/runs"
const DEFAULT_AGENT = "explore"

const MAX_STEPS = 50
const MAX_RETRY = 5
const MAX_TEXT_RUNES = 4000
const DEFAULT_TIMEOUT_MS = 600_000
const MAX_TIMEOUT_MS = 1_800_000
const MAX_BACKOFF_MS = 30_000

const EVENT_UPDATE = "control/update"
const KIND_WORKFLOW = "workflow/update"

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
  emit?: (event: string, payload: any) => void
}

type Settings = {
  dir: string
  runsDir: string
  agent: string
  model: string
  defaultTimeoutMs: number
}

type Step = {
  id: string
  tool?: string
  toolArgs?: any
  agent?: any
  llm?: any
  when?: string
  retry?: any
  timeoutMs?: number
  allowFailure?: boolean
}

type Definition = {
  name: string
  description: string
  steps: Step[]
}

type RunState = { values: any; completed: string[]; skipped: string[]; workflow?: string; failed?: string }

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function isMap(v: any): boolean {
  return v !== null && typeof v === "object" && !Array.isArray(v)
}

// clipRunes 按字符截断(不会把中文/emoji 截成半个)。
function clipRunes(s: string, n: number): string {
  const chars = Array.from(s)
  if (chars.length <= n) return s
  return chars.slice(0, n).join("") + "…"
}

function textOfBlocks(blocks: any): string {
  if (!Array.isArray(blocks)) return ""
  const parts: string[] = []
  for (const b of blocks) {
    if (b && typeof b.text === "string" && b.text !== "") parts.push(b.text)
    else if (b && b.kind === "image") parts.push("[图片]")
  }
  return parts.join("\n")
}

function clampInt(v: any, lo: number, hi: number, fallback: number): number {
  const n = Math.floor(Number(v))
  return Number.isFinite(n) ? Math.min(Math.max(n, lo), hi) : fallback
}

function settingsOf(config: any): Settings {
  const c = config || {}
  return {
    dir: typeof c.dir === "string" && c.dir.trim() !== "" ? c.dir.trim() : DEFAULT_DIR,
    runsDir: typeof c.runsDir === "string" && c.runsDir.trim() !== "" ? c.runsDir.trim() : RUNS_DIR,
    agent: typeof c.agent === "string" && c.agent.trim() !== "" ? c.agent.trim() : DEFAULT_AGENT,
    model: typeof c.model === "string" ? c.model.trim() : "",
    defaultTimeoutMs: clampInt(c.defaultTimeoutMs, 1000, MAX_TIMEOUT_MS, DEFAULT_TIMEOUT_MS),
  }
}

// 定义文件:列出、读取、校验

function defPath(dir: string, name: string): string {
  return dir.replace(/\/+$/, "") + "/" + name + ".json"
}

function listNames(s: Settings): string[] {
  let entries: any[] = []
  try {
    entries = listFs(s.dir, false, 0) as any[]
  } catch (err) {
    return []
  }
  const out: string[] = []
  for (const e of Array.isArray(entries) ? entries : []) {
    const name = String((e && (e.Name || e.name)) || "")
    if (e && (e.Kind || e.kind) === "dir") continue
    if (!name.toLowerCase().endsWith(".json")) continue
    out.push(name.slice(0, -5))
  }
  out.sort()
  return out
}

function loadDefinition(s: Settings, name: string): Definition {
  if (!/^[A-Za-z0-9_.-]{1,64}$/.test(name)) {
    throw new Error("流程名只能包含字母、数字、点、下划线与短横线: " + name)
  }
  if (listNames(s).indexOf(name) < 0) {
    throw new Error("没有流程 " + JSON.stringify(name) + ";先用 workflow_list 看有哪些")
  }
  const text = String(read(defPath(s.dir, name)))
  return parseDefinition(name, text)
}

function parseDefinition(name: string, text: string): Definition {
  let raw: any
  try {
    raw = JSON.parse(text)
  } catch (err) {
    throw new Error("定义不是合法 JSON: " + errText(err))
  }
  if (!isMap(raw)) throw new Error("定义必须是 JSON 对象")
  const list = raw.steps
  if (!Array.isArray(list) || list.length === 0) throw new Error("steps 必须是非空数组")
  if (list.length > MAX_STEPS) {
    throw new Error("步骤过多(上限 " + String(MAX_STEPS) + "):拆成多条流程")
  }
  const steps: Step[] = []
  const ids = new Map<string, boolean>()
  for (const item of list) {
    const st = normalizeStep(item)
    if (ids.has(st.id)) throw new Error("步骤 id 重复: " + st.id)
    ids.set(st.id, true)
    steps.push(st)
  }
  return {
    name: typeof raw.workflow === "string" && raw.workflow.trim() !== "" ? raw.workflow.trim() : name,
    description: typeof raw.description === "string" ? raw.description.trim() : "",
    steps,
  }
}

// normalizeStep 把一步收成统一形态:id 必有,tool/agent/llm 三选一;
// 拼错的键直接报错(定义是数据契约,不能被静默忽略)。
function normalizeStep(item: any): Step {
  if (!isMap(item)) throw new Error("每个步骤必须是对象")
  const allowed = ["id", "tool", "args", "agent", "llm", "when", "retry", "timeoutMs", "allowFailure", "note"]
  for (const key of Object.keys(item)) {
    if (allowed.indexOf(key) < 0) throw new Error("步骤里有未知字段 " + JSON.stringify(key))
  }
  const id = String(item.id || "").trim()
  if (id === "") throw new Error("步骤缺少 id")
  const kinds = [item.tool !== undefined, item.agent !== undefined, item.llm !== undefined].filter(Boolean).length
  if (kinds !== 1) throw new Error("步骤 " + id + " 必须在 tool / agent / llm 里选且只选一个")
  const st: Step = { id }
  if (item.tool !== undefined) {
    st.tool = String(item.tool).trim()
    if (st.tool === "") throw new Error("步骤 " + id + " 的 tool 不能为空")
    st.toolArgs = item.args === undefined ? {} : item.args
    if (!isMap(st.toolArgs)) throw new Error("步骤 " + id + " 的 args 必须是对象")
  }
  if (item.agent !== undefined) st.agent = normalizeAgent(id, item.agent)
  if (item.llm !== undefined) st.llm = normalizeLLM(id, item.llm)
  if (item.when !== undefined) st.when = String(item.when)
  if (item.retry !== undefined) st.retry = normalizeRetry(id, item.retry)
  if (item.timeoutMs !== undefined) st.timeoutMs = clampInt(item.timeoutMs, 1, MAX_TIMEOUT_MS, 0)
  if (item.allowFailure !== undefined) st.allowFailure = item.allowFailure === true
  return st
}

function normalizeAgent(id: string, spec: any): any {
  if (typeof spec === "string") return { prompt: spec }
  if (!isMap(spec)) throw new Error("步骤 " + id + " 的 agent 必须是对象或字符串")
  if (typeof spec.prompt !== "string" || spec.prompt.trim() === "") {
    throw new Error("步骤 " + id + " 的 agent.prompt 不能为空")
  }
  const allowed = ["prompt", "agent", "profile", "description", "timeoutMs"]
  for (const key of Object.keys(spec)) {
    if (allowed.indexOf(key) < 0) throw new Error("步骤 " + id + " 的 agent 有未知字段 " + JSON.stringify(key))
  }
  return spec
}

function normalizeLLM(id: string, spec: any): any {
  if (typeof spec === "string") return { prompt: spec }
  if (!isMap(spec)) throw new Error("步骤 " + id + " 的 llm 必须是对象或字符串")
  if (typeof spec.prompt !== "string" || spec.prompt.trim() === "") {
    throw new Error("步骤 " + id + " 的 llm.prompt 不能为空")
  }
  const allowed = ["prompt", "system", "model", "maxTokens", "temperature"]
  for (const key of Object.keys(spec)) {
    if (allowed.indexOf(key) < 0) throw new Error("步骤 " + id + " 的 llm 有未知字段 " + JSON.stringify(key))
  }
  return spec
}

function normalizeRetry(id: string, spec: any): any {
  if (!isMap(spec)) throw new Error("步骤 " + id + " 的 retry 必须是对象")
  return {
    max: clampInt(spec.max, 0, MAX_RETRY, 0),
    backoffMs: clampInt(spec.backoffMs, 0, MAX_BACKOFF_MS, 0),
  }
}

// 值表:$.step.field 解析(与 flow 的 use.args 同一套写法)

function lookup(values: any, path: string): any {
  const parts = path.replace(/^\$\./, "").split(".")
  let cur: any = values
  for (const key of parts) {
    if (cur === null || cur === undefined) return null
    if (typeof cur !== "object") return null
    if (Array.isArray(cur)) {
      const idx = Number(key)
      if (!Number.isInteger(idx)) return null
      cur = cur[idx]
      continue
    }
    cur = cur[key]
  }
  return cur === undefined ? null : cur
}

// resolveValue 递归解析字符串里的整段路径:整段是 "$\." 时保留原类型,
// 混在文本里时由调用方自己拼(这里只处理「整段是路径」的常见写法)。
function resolveValue(v: any, values: any): any {
  if (typeof v === "string" && v.indexOf("$.") === 0) return lookup(values, v)
  if (Array.isArray(v)) return v.map((x) => resolveValue(x, values))
  if (isMap(v)) {
    const out: any = {}
    for (const key of Object.keys(v)) out[key] = resolveValue(v[key], values)
    return out
  }
  return v
}

// when:受限表达式(路径 / 字面量 / 比较 / && || ! / 括号);没有函数调用与 I/O

function truthy(v: any): boolean {
  if (v === null || v === undefined || v === false) return false
  if (v === 0 || v === "") return false
  return true
}

function deepEqual(a: any, b: any): boolean {
  if (a === b) return true
  if (typeof a === "number" && typeof b === "number") return a === b
  if (a === null || b === null || a === undefined || b === undefined) return false
  if (typeof a !== "object" || typeof b !== "object") return false
  if (Array.isArray(a) !== Array.isArray(b)) return false
  const ka = Object.keys(a)
  const kb = Object.keys(b)
  if (ka.length !== kb.length) return false
  for (const key of ka) {
    if (!deepEqual(a[key], b[key])) return false
  }
  return true
}

function compare(op: string, a: any, b: any, expr: string): boolean {
  if (op === "==") return deepEqual(a, b)
  if (op === "!=") return !deepEqual(a, b)
  const na = Number(a)
  const nb = Number(b)
  const numeric = typeof a !== "boolean" && typeof b !== "boolean" && Number.isFinite(na) && Number.isFinite(nb) && a !== null && b !== null && String(a).trim() !== "" && String(b).trim() !== ""
  const textual = typeof a === "string" && typeof b === "string"
  if (!numeric && !textual) throw new Error("比较两侧类型不可比: " + expr)
  if (numeric) {
    if (op === ">") return na > nb
    if (op === ">=") return na >= nb
    if (op === "<") return na < nb
    return na <= nb
  }
  if (op === ">") return a > b
  if (op === ">=") return a >= b
  if (op === "<") return a < b
  return a <= b
}

function tokenize(expr: string): any[] {
  const out: any[] = []
  let i = 0
  while (i < expr.length) {
    const ch = expr[i]
    if (ch === " " || ch === "\t" || ch === "\n" || ch === "\r") {
      i++
      continue
    }
    if (ch === "(" || ch === ")" || ch === "!") {
      out.push({ kind: ch, value: ch })
      i++
      continue
    }
    if (expr.startsWith("&&", i)) {
      out.push({ kind: "&&", value: "&&" })
      i += 2
      continue
    }
    if (expr.startsWith("||", i)) {
      out.push({ kind: "||", value: "||" })
      i += 2
      continue
    }
    const two = expr.slice(i, i + 2)
    if (two === "==" || two === "!=" || two === ">=" || two === "<=") {
      out.push({ kind: "op", value: two })
      i += 2
      continue
    }
    if (ch === ">" || ch === "<") {
      out.push({ kind: "op", value: ch })
      i++
      continue
    }
    const start = i
    if (ch === '"' || ch === "'") {
      const quote = ch
      i++
      let text = ""
      while (i < expr.length && expr[i] !== quote) {
        if (expr[i] === "\\" && i + 1 < expr.length) {
          i++
          text += expr[i]
          i++
          continue
        }
        text += expr[i]
        i++
      }
      if (i >= expr.length) throw new Error("字符串没有闭合: " + expr)
      i++
      out.push({ kind: "lit", value: text })
      continue
    }
    while (i < expr.length && !/[ \t\n\r()!<>=&|]/.test(expr[i])) i++
    if (i === start) throw new Error("无法识别的字符: " + ch)
    const word = expr.slice(start, i)
    if (word.indexOf("$.") === 0) {
      out.push({ kind: "path", value: word })
      continue
    }
    if (word === "true") {
      out.push({ kind: "lit", value: true })
      continue
    }
    if (word === "false") {
      out.push({ kind: "lit", value: false })
      continue
    }
    if (word === "null") {
      out.push({ kind: "lit", value: null })
      continue
    }
    const num = Number(word)
    if (word.trim() !== "" && Number.isFinite(num)) {
      out.push({ kind: "lit", value: num })
      continue
    }
    throw new Error("表达式里有不认识的字: " + word)
  }
  return out
}

function evalWhen(expr: string, values: any): boolean {
  const tokens = tokenize(expr)
  let pos = 0
  const peek = (): any => (pos < tokens.length ? tokens[pos] : null)
  const next = (): any => tokens[pos++]

  function primary(): any {
    const t = peek()
    if (!t) throw new Error("表达式不完整: " + expr)
    if (t.kind === "!") {
      next()
      return !truthy(primary())
    }
    if (t.kind === "(") {
      next()
      const v = orExpr()
      const close = peek()
      if (!close || close.kind !== ")") throw new Error("缺少右括号: " + expr)
      next()
      return v
    }
    next()
    if (t.kind === "path") return lookup(values, t.value)
    return t.value
  }

  function cmpExpr(): any {
    const left = primary()
    const t = peek()
    if (t && t.kind === "op") {
      next()
      return compare(t.value, left, primary(), expr)
    }
    return left
  }

  function andExpr(): any {
    let left = cmpExpr()
    while (peek() && peek().kind === "&&") {
      next()
      const right = cmpExpr()
      left = truthy(left) && truthy(right)
    }
    return left
  }

  function orExpr(): any {
    let left = andExpr()
    while (peek() && peek().kind === "||") {
      next()
      const right = andExpr()
      left = truthy(left) || truthy(right)
    }
    return left
  }

  const v = orExpr()
  if (pos !== tokens.length) throw new Error("表达式有多余内容: " + expr)
  if (typeof v !== "boolean") throw new Error("when 的结果必须是布尔: " + expr)
  return v
}

// 执行

function newRunID(): string {
  return "wf-" + new Date().toISOString().replace(/[-:.TZ]/g, "").slice(0, 14) + "-" + Math.floor(Math.random() * 1e6).toString(36)
}

function loadState(runsDir: string, runId: string): RunState {
  let text = ""
  try {
    text = String(read(statePath(runsDir, runId)))
  } catch (err) {
    throw new Error("找不到运行记录 " + runId + ": " + errText(err))
  }
  let raw: any
  try {
    raw = JSON.parse(text)
  } catch (err) {
    throw new Error("运行记录不是合法 JSON: " + errText(err))
  }
  return {
    values: isMap(raw.values) ? raw.values : {},
    completed: Array.isArray(raw.completed) ? raw.completed.map((x: any) => String(x)) : [],
    skipped: Array.isArray(raw.skipped) ? raw.skipped.map((x: any) => String(x)) : [],
    workflow: typeof raw.workflow === "string" ? raw.workflow : "",
    failed: typeof raw.failed === "string" ? raw.failed : "",
  }
}

// saveState 尽力写检查点:写不进去(只读工作区)只记日志,不让流程失败。
function saveState(s: Settings, runId: string, state: RunState): boolean {
  try {
    const body = JSON.stringify(
      { runId, workflow: state.workflow || "", failed: state.failed || "", updatedAt: new Date().toISOString(),
        values: state.values, completed: state.completed, skipped: state.skipped },
      null,
      2,
    )
    write(statePath(s.runsDir, runId), body, true)
    return true
  } catch (err) {
    return false
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(() => resolve(), ms))
}

function report(ctx: Ctx, runId: string, step: string, text: string): void {
  // 上报是展示能力:宿主不支持时不影响执行。
  try {
    if (typeof ctx.emit === "function") ctx.emit(EVENT_UPDATE, { kind: KIND_WORKFLOW, data: { runId, step, text } })
  } catch (err) {}
}

function execStep(s: Settings, st: Step, values: any): any {
  const timeoutMs = st.timeoutMs && st.timeoutMs > 0 ? st.timeoutMs : s.defaultTimeoutMs
  if (st.tool !== undefined) {
    const args = isMap(st.toolArgs) ? resolveValue(st.toolArgs, values) : {}
    let res: any
    try {
      res = invoke(st.tool, args, { timeoutMs })
    } catch (err) {
      return { ok: false, status: "error", text: errText(err) }
    }
    const status = String((res && res.status) || "")
    return {
      ok: status === "ok",
      status: status || "ok",
      text: clipRunes(textOfBlocks(res && res.content), MAX_TEXT_RUNES),
      details: res && res.details !== undefined ? res.details : undefined,
    }
  }
  if (st.agent !== undefined) {
    const spec = resolveValue(st.agent, values)
    const profile = String((spec && (spec.agent || spec.profile)) || s.agent)
    let res: any
    try {
      res = runSubagent({
        agent: profile,
        description: "workflow " + st.id,
        prompt: String((spec && spec.prompt) || ""),
        model: s.model,
        timeoutMs: spec && Number(spec.timeoutMs) > 0 ? Math.floor(Number(spec.timeoutMs)) : timeoutMs,
      })
    } catch (err) {
      return { ok: false, status: "error", text: errText(err) }
    }
    const status = String((res && res.status) || "")
    let text = String((res && res.summary) || "").trim()
    if (res && res.error) text = (text === "" ? "" : text + "\n") + "(" + String(res.error) + ")"
    return {
      ok: status === "ok",
      status: status || "ok",
      text: clipRunes(text === "" ? "(子代理没有产出摘要)" : text, MAX_TEXT_RUNES),
      details: { childSessionId: res && res.childSessionId, steps: res && res.steps, toolCalls: res && res.toolCalls },
    }
  }
  const spec = resolveValue(st.llm, values)
  const messages: any[] = []
  if (spec && typeof spec.system === "string" && spec.system.trim() !== "") {
    messages.push({ role: "system", content: [{ kind: "text", text: spec.system }] })
  }
  messages.push({ role: "user", content: [{ kind: "text", text: String((spec && spec.prompt) || "") }] })
  let res: any
  try {
    res = complete(messages, {
      model: String((spec && spec.model) || s.model),
      maxTokens: spec && Number(spec.maxTokens) > 0 ? Math.floor(Number(spec.maxTokens)) : 0,
      temperature: spec && spec.temperature !== undefined ? spec.temperature : undefined,
    })
  } catch (err) {
    return { ok: false, status: "error", text: errText(err) }
  }
  return {
    ok: true,
    status: "ok",
    text: clipRunes(String((res && res.text) || ""), MAX_TEXT_RUNES),
    details: { model: res && res.model, usage: res && res.usage },
  }
}

async function runFlow(ctx: Ctx, s: Settings, def: Definition, opts: any): Promise<any> {
  const state: RunState = opts.resume === true
    ? loadState(s.runsDir, String(opts.runId || ""))
    : { values: isMap(opts.input) ? opts.input : {}, completed: [], skipped: [], workflow: def.name }
  const runId = opts.resume === true ? String(opts.runId || "") : String(opts.runId || newRunID())
  const results: any = {}
  let failure = ""
  for (const st of def.steps) {
    if (state.completed.indexOf(st.id) >= 0) {
      results[st.id] = state.values[st.id]
      continue
    }
    if (st.when !== undefined && st.when.trim() !== "") {
      let pass = false
      try {
        pass = evalWhen(st.when, state.values)
      } catch (err) {
        failure = "步骤 " + st.id + " 的 when 求值失败: " + errText(err)
        break
      }
      if (!pass) {
        state.skipped.push(st.id)
        report(ctx, runId, st.id, "条件不成立,跳过")
        continue
      }
    }
    const tries = st.retry ? Number(st.retry.max || 0) + 1 : 1
    const backoff = st.retry ? Number(st.retry.backoffMs || 0) : 0
    let out: any = { ok: false, status: "error", text: "没有执行" }
    for (let attempt = 1; attempt <= tries; attempt++) {
      report(ctx, runId, st.id, attempt > 1 ? "重试第 " + String(attempt) + " 次" : "运行中")
      out = execStep(s, st, state.values)
      if (out.ok) break
      if (attempt < tries && backoff > 0) await sleep(backoff)
    }
    results[st.id] = out
    state.values[st.id] = out
    if (out.ok || st.allowFailure === true) {
      state.completed.push(st.id)
      saveState(s, runId, state)
      if (!out.ok) report(ctx, runId, st.id, "失败但已允许继续")
      continue
    }
    failure = "步骤 " + st.id + " 失败(" + String(out.status) + "): " + String(out.text).split("\n")[0]
    state.failed = st.id
    saveState(s, runId, state)
    break
  }
  return { runId, results, state, failure }
}

// 工具

function stepKind(st: Step): string {
  if (st.tool !== undefined) return "tool:" + String(st.tool)
  if (st.agent !== undefined) return "agent:" + String((st.agent && (st.agent.agent || st.agent.profile)) || "默认档案")
  return "llm"
}

function describeSteps(def: Definition): string {
  const lines: string[] = []
  for (const st of def.steps) {
    let line = "  " + st.id + "  " + stepKind(st)
    if (st.when !== undefined) line += "  [when " + st.when + "]"
    if (st.retry) line += "  [重试 " + String(st.retry.max) + "]"
    if (st.allowFailure) line += "  [失败继续]"
    lines.push(line)
  }
  return lines.join("\n")
}

function resultText(def: Definition, run: any, persisted: boolean): string {
  const b: string[] = []
  const skipped: string[] = run.state.skipped || []
  const completed: string[] = run.state.completed || []
  b.push("流程「" + def.name + "」" + (run.failure === "" ? "跑完了" : "中途失败") + "(runId " + run.runId + ")")
  if (run.failure !== "") b.push("失败原因:" + run.failure)
  b.push("步骤结果(" + String(completed.length) + "/" + String(def.steps.length) + " 完成):")
  // 按定义顺序列全部步骤:跳过的与没轮到的也要看见,否则模型无法判断流程走到哪。
  for (const st of def.steps) {
    const out = run.results[st.id]
    if (!out || typeof out !== "object") {
      if (skipped.indexOf(st.id) >= 0) b.push("- " + st.id + "(跳过)")
      else if (completed.indexOf(st.id) >= 0) b.push("- " + st.id + "(已完成,本次续跑未重放)")
      else b.push("- " + st.id + "(未执行)")
      continue
    }
    const status = String(out.status || "ok")
    b.push("- " + st.id + "(" + status + ")")
    if (typeof out.text === "string" && out.text !== "") {
      b.push(indent(out.text, "  "))
    }
  }
  if (!persisted) b.push("注意:运行记录没能写盘(工作区可能只读),runId 无法用于续跑。")
  return b.join("\n")
}

const statePath = (dir: string, runId: string): string => dir.replace(/\/+$/, "") + "/" + runId + ".json"
const indent = (text: string, pad: string): string => text.split("\n").map((line) => pad + line).join("\n")

function listText(s: Settings): string {
  const names = listNames(s)
  if (names.length === 0) {
    return "工作区 " + s.dir + " 下还没有流程定义。新建一条:在该目录下写 <name>.json," +
      "形如 {\"workflow\":\"名字\",\"steps\":[{\"id\":\"build\",\"tool\":\"run_shell\",\"args\":{\"command\":\"go build ./...\"}}]}"
  }
  const lines: string[] = []
  for (const name of names) {
    let desc = ""
    let count = ""
    try {
      const def = loadDefinition(s, name)
      desc = def.description
      count = String(def.steps.length) + " 步"
    } catch (err) {
      desc = "(定义有问题: " + errText(err) + ")"
    }
    lines.push("- " + name + (count === "" ? "" : "(" + count + ")") + (desc === "" ? "" : ": " + desc))
  }
  return "工作区流程(" + String(names.length) + " 条,目录 " + s.dir + "):\n" + lines.join("\n")
}

export function apply(ctx: Ctx, config?: any): void {
  const s = settingsOf(config)

  ctx.tool(
    {
      name: LIST_TOOL,
      summary: "列出工作区里定义好的流程(workflows/*.json);没有任何定义时会说明怎么写",
      readOnly: true,
      timeoutMs: 30_000,
      input: { type: "object", properties: {} },
    },
    () => ({ status: "ok", content: listText(s) }),
  )

  ctx.tool(
    {
      name: SHOW_TOOL,
      summary: "查看一条流程的步骤、条件、重试与超时设置;不确定跑不跑之前先看它",
      readOnly: true,
      timeoutMs: 30_000,
      input: {
        type: "object",
        required: ["name"],
        properties: { name: { type: "string", description: "流程名(不带 .json)" } },
      },
    },
    (args: any) => {
      const name = String((args && args.name) || "").trim()
      if (name === "") return { status: "error", content: "workflow_show 需要非空的 name" }
      let def: Definition
      try {
        def = loadDefinition(s, name)
      } catch (err) {
        return { status: "error", content: errText(err) }
      }
      const head = "流程「" + def.name + "」" + (def.description === "" ? "" : ":" + def.description)
      return {
        status: "ok",
        content: head + "\n" + describeSteps(def) + "\n\n步骤里 " + '"$.' + '步骤id.字段" 会被替换成前一步的结果。',
      }
    },
  )

  ctx.tool(
    {
      name: RUN_TOOL,
      summary: "跑一条流程并按步骤返回结果;步骤可以是工具、子代理或模型调用",
      timeoutMs: 0,
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", description: "流程名(不带 .json)" },
          input: { type: "object", description: "初始值表:键名不能和步骤 id 重名" },
          runId: { type: "string", description: "指定运行 id(续跑时用同一个)" },
          resume: { type: "boolean", description: "true 时从 runId 的检查点继续,跳过已完成的步骤" },
        },
      },
    },
    async (args: any) => {
      const name = String((args && args.name) || "").trim()
      if (name === "") return { status: "error", content: "workflow_run 需要非空的 name" }
      let def: Definition
      try {
        def = loadDefinition(s, name)
      } catch (err) {
        return { status: "error", content: errText(err) }
      }
      const input = args && isMap(args.input) ? args.input : {}
      for (const st of def.steps) {
        if (Object.prototype.hasOwnProperty.call(input, st.id)) {
          return { status: "error", content: "input 里的 " + st.id + " 和步骤 id 重名,会覆盖步骤结果" }
        }
      }
      let run: any
      try {
        run = await runFlow(ctx, s, def, {
          input,
          runId: String((args && args.runId) || ""),
          resume: args && args.resume === true,
        })
      } catch (err) {
        return { status: "error", content: "流程没有跑起来: " + errText(err) }
      }
      const persisted = run.state.completed.length > 0
      return {
        status: run.failure === "" ? "ok" : "error",
        content: resultText(def, run, persisted),
        details: { runId: run.runId, completed: run.state.completed, skipped: run.state.skipped, results: run.results },
      }
    },
  )

  ctx.log("workflow-helper 装配完成(定义目录 " + s.dir + ",子代理档案 " + s.agent + ")")
}
