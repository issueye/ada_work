// workflow-helper:把多步工作写成**机器人之间的派活编排**。
//
// 它编排的是「谁做什么」,不是「模型按什么顺序调工具」:每一步 = 给项目组里某个成员
// 派一条任务,按顺序或条件执行,并把结果回传给 leader。执行能力由宿主提供
// (`ada:host.invoke("team.assign", …)`),因此工具 scope、审批、任务会话、结果回传
// 全部沿用项目组那一套,插件只负责「按什么顺序派、派给谁、失败怎么办」。
//
// 为什么默认同步(wait:true):编排的意义就是「前一步的结果决定后一步」。
// 异步派发会让后面的步骤拿不到上一步的输出,编排退化成一堆互不相关的任务。
// 需要并行/纯派发时把 wait 写成 false。
//
// 定义是数据:工作区 `workflows/*.json`,leader 用 write_file 就能加一条。

import { list as listFs, read, write } from "ada:fs"
import { invoke } from "ada:host"

const LIST_TOOL = "workflow_list"
const SHOW_TOOL = "workflow_show"
const RUN_TOOL = "workflow_run"

const DEFAULT_DIR = "/workspace/workflows"
const RUNS_DIR = "/workspace/.ada/workflow/runs"

const MAX_STEPS = 50
const MAX_RETRY = 5
const MAX_TEXT_RUNES = 4000
const DEFAULT_TIMEOUT_MS = 600_000
const MAX_TIMEOUT_MS = 1_500_000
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
  defaultTimeoutMs: number
}

type Step = {
  id: string
  bot: string
  task: string
  title?: string
  wait?: boolean
  timeoutSeconds?: number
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
type TeamInfo = { members?: Array<{ botId?: number; name?: string }> }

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

function clampInt(v: any, lo: number, hi: number, fallback: number): number {
  const n = Math.floor(Number(v))
  return Number.isFinite(n) ? Math.min(Math.max(n, lo), hi) : fallback
}

function settingsOf(config: any): Settings {
  const c = config || {}
  return {
    dir: typeof c.dir === "string" && c.dir.trim() !== "" ? c.dir.trim() : DEFAULT_DIR,
    runsDir: typeof c.runsDir === "string" && c.runsDir.trim() !== "" ? c.runsDir.trim() : RUNS_DIR,
    defaultTimeoutMs: clampInt(c.defaultTimeoutMs, 1000, MAX_TIMEOUT_MS, DEFAULT_TIMEOUT_MS),
  }
}

// —— 定义文件:列出、读取、校验 ——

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
    throw new Error("编排名只能包含字母、数字、点、下划线与短横线: " + name)
  }
  if (listNames(s).indexOf(name) < 0) {
    throw new Error("没有编排 " + JSON.stringify(name) + ";先用 workflow_list 看有哪些")
  }
  return parseDefinition(name, String(read(defPath(s.dir, name))))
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
  if (list.length > MAX_STEPS) throw new Error("步骤过多(上限 " + String(MAX_STEPS) + "):拆成多条编排")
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

// normalizeStep 收一步:必须是「派给谁 + 做什么」;拼错的键直接报错(定义是数据契约)。
function normalizeStep(item: any): Step {
  if (!isMap(item)) throw new Error("每个步骤必须是对象")
  const allowed = ["id", "bot", "task", "title", "wait", "timeoutSeconds", "when", "retry", "timeoutMs", "allowFailure", "note"]
  for (const key of Object.keys(item)) {
    if (allowed.indexOf(key) < 0) throw new Error("步骤里有未知字段 " + JSON.stringify(key))
  }
  const id = String(item.id || "").trim()
  if (id === "") throw new Error("步骤缺少 id")
  const bot = String(item.bot || "").trim()
  if (bot === "") throw new Error("步骤 " + id + " 缺少 bot(派给哪个项目组成员)")
  const task = String(item.task || "").trim()
  if (task === "") throw new Error("步骤 " + id + " 缺少 task(派什么活)")
  const st: Step = { id, bot, task }
  if (item.title !== undefined) st.title = String(item.title).trim() || id
  if (item.wait !== undefined) st.wait = item.wait === true
  if (item.timeoutSeconds !== undefined) st.timeoutSeconds = clampInt(item.timeoutSeconds, 1, 1500, 0)
  if (item.when !== undefined) st.when = String(item.when)
  if (item.retry !== undefined) st.retry = normalizeRetry(id, item.retry)
  if (item.timeoutMs !== undefined) st.timeoutMs = clampInt(item.timeoutMs, 1, MAX_TIMEOUT_MS, 0)
  if (item.allowFailure !== undefined) st.allowFailure = item.allowFailure === true
  return st
}

function normalizeRetry(id: string, spec: any): any {
  if (!isMap(spec)) throw new Error("步骤 " + id + " 的 retry 必须是对象")
  return {
    max: clampInt(spec.max, 0, MAX_RETRY, 0),
    backoffMs: clampInt(spec.backoffMs, 0, MAX_BACKOFF_MS, 0),
  }
}

// —— 值表:$.步骤.字段(与 flow 的 use.args 同一套写法) ——

// textOf 把值表里的结果压成一段可读文本(对象转 JSON,缺失留空)。
function textOf(v: any): string {
  if (v === null || v === undefined) return ""
  if (typeof v === "string") return v
  if (typeof v === "number" || typeof v === "boolean") return String(v)
  try {
    return JSON.stringify(v)
  } catch (err) {
    return String(v)
  }
}

function lookup(values: any, path: string): any {
  const parts = path.replace(/^\$\./, "").split(".")
  let cur: any = values
  for (const key of parts) {
    if (cur === null || cur === undefined || typeof cur !== "object") return null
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

// resolveValue 解析参数里的 $.路径:
//   - 整段就是路径(如 "$.api.result")→ 保留原类型,便于 when 比较;
//   - 路径嵌在文本里(如 "接 $.api.result 做页面")→ 按文本替换,对象取 JSON。
// 任务说明本来就是写给人看的一句话,所以这里比 flow 的「只认整段」多支持一步。
function resolveValue(v: any, values: any): any {
  if (typeof v === "string" && v.indexOf("$.") >= 0) {
    const whole = /^\$\.([A-Za-z0-9_.\[\]]+)$/.exec(v)
    if (whole) return lookup(values, "$." + whole[1])
    return v.replace(/\$\.([A-Za-z0-9_.\[\]]+)/g, (_m, path) => textOf(lookup(values, "$." + path)))
  }
  if (Array.isArray(v)) return v.map((x) => resolveValue(x, values))
  if (isMap(v)) {
    const out: any = {}
    for (const key of Object.keys(v)) out[key] = resolveValue(v[key], values)
    return out
  }
  return v
}

// —— when:受限表达式(路径 / 字面量 / 比较 / && || ! / 括号) ——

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
  for (const key of ka) if (!deepEqual(a[key], b[key])) return false
  return true
}

function compare(op: string, a: any, b: any, expr: string): boolean {
  if (op === "==") return deepEqual(a, b)
  if (op === "!=") return !deepEqual(a, b)
  const numeric = typeof a !== "boolean" && typeof b !== "boolean" && a !== null && b !== null &&
    String(a).trim() !== "" && String(b).trim() !== "" &&
    Number.isFinite(Number(a)) && Number.isFinite(Number(b))
  if (!numeric && !(typeof a === "string" && typeof b === "string")) {
    throw new Error("比较两侧类型不可比: " + expr)
  }
  if (numeric) {
    if (op === ">") return Number(a) > Number(b)
    if (op === ">=") return Number(a) >= Number(b)
    if (op === "<") return Number(a) < Number(b)
    return Number(a) <= Number(b)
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
    if (word === "true" || word === "false") {
      out.push({ kind: "lit", value: word === "true" })
      continue
    }
    if (word === "null") {
      out.push({ kind: "lit", value: null })
      continue
    }
    if (Number.isFinite(Number(word))) {
      out.push({ kind: "lit", value: Number(word) })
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
    return t.kind === "path" ? lookup(values, t.value) : t.value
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
      left = truthy(left) && truthy(cmpExpr())
    }
    return left
  }

  function orExpr(): any {
    let left = andExpr()
    while (peek() && peek().kind === "||") {
      next()
      left = truthy(left) || truthy(andExpr())
    }
    return left
  }

  const v = orExpr()
  if (pos !== tokens.length) throw new Error("表达式有多余内容: " + expr)
  if (typeof v !== "boolean") throw new Error("when 的结果必须是布尔: " + expr)
  return v
}

// —— 运行记录(检查点) ——

function newRunID(): string {
  return "wf-" + new Date().toISOString().replace(/[-:.TZ]/g, "").slice(0, 14) + "-" + Math.floor(Math.random() * 1e6).toString(36)
}

const statePath = (dir: string, runId: string): string => dir.replace(/\/+$/, "") + "/" + runId + ".json"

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

// saveState 尽力写检查点:写不进去(只读工作区)只放弃,不让编排失败。
function saveState(s: Settings, runId: string, state: RunState): boolean {
  try {
    const body = JSON.stringify(
      { runId, workflow: state.workflow || "", failed: state.failed || "", updatedAt: new Date().toISOString(),
        values: state.values, completed: state.completed, skipped: state.skipped },
      null, 2,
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
  try {
    if (typeof ctx.emit === "function") ctx.emit(EVENT_UPDATE, { kind: KIND_WORKFLOW, data: { runId, step, text } })
  } catch (err) {}
}

// —— 执行:一步 = 一次 team.assign ——

// resolveBotID 把定义里的 bot(数字 botId 或成员名)解析成数字 botId。
// team.assign 本身只接受数字 botId,不能把名字直接透传过去;旧编排里的名字
// 在这里通过 team_info 的成员表解析，重名时要求改用数字。
function resolveBotID(raw: string): number {
  const text = raw.trim()
  if (/^[1-9][0-9]*$/.test(text)) return Number(text)
  let info: TeamInfo
  try {
    info = invoke("team.info", {}) as TeamInfo
  } catch (err) {
    throw new Error("无法通过成员名解析 botId(" + errText(err) + ");请在步骤 bot 填 team_info 返回的数字 botId")
  }
  const matches = (info.members || []).filter((m) => String(m.name || "").trim() === text)
  if (matches.length === 1 && Number.isInteger(matches[0].botId) && Number(matches[0].botId) > 0) {
    return Number(matches[0].botId)
  }
  if (matches.length > 1) {
    throw new Error("成员名字有多个: " + text + ";请在步骤 bot 填 team_info 返回的数字 botId")
  }
  throw new Error("找不到成员 " + text + ";请在步骤 bot 填 team_info 返回的数字 botId")
}

function execStep(s: Settings, st: Step, values: any): any {
  const timeoutSeconds = st.timeoutSeconds && st.timeoutSeconds > 0
    ? st.timeoutSeconds
    : Math.floor((st.timeoutMs && st.timeoutMs > 0 ? st.timeoutMs : s.defaultTimeoutMs) / 1000)
  let botId: number
  try {
    botId = resolveBotID(st.bot)
  } catch (err) {
    return { ok: false, status: "error", text: errText(err) }
  }
  const args = resolveValue(
    { to: botId, title: st.title || st.id, brief: st.task, wait: st.wait !== false, timeoutSeconds },
    values,
  )
  let task: any
  try {
    task = invoke("team.assign", args)
  } catch (err) {
    return { ok: false, status: "error", text: errText(err) }
  }
  if (!isMap(task)) return { ok: false, status: "error", text: "宿主没有返回任务" }
  const status = String(task.status || "")
  // done = 拿到结果;running = 异步派发成功(没要 wait);其余(failed/timeout)算失败,
  // 好让 retry / allowFailure 把它们当失败处理。
  const ok = status === "done" || status === "running"
  let text = "任务 #" + String(task.id || "") + " · " + String(task.title || st.title || st.id) + " · " + status
  if (status === "done" && task.result) text += "\n结果:\n" + clipRunes(String(task.result), MAX_TEXT_RUNES)
  else if (status === "failed" && task.error) text += "\n失败: " + clipRunes(String(task.error), 600)
  else if (status === "timeout") text += "\n等待超时,成员可能还在跑;用 team_tasks / team_result 查看"
  else text += "\n已派发,完成后宿主会送回结果"
  // text 是给人看的整段;result 是同一个值的别名,写定义时两种都认。
  return { ok, status, text, result: text, taskId: task.id }
}

async function runFlow(ctx: Ctx, s: Settings, def: Definition, opts: any): Promise<any> {
  const state: RunState = opts.resume === true
    ? loadState(s.runsDir, String(opts.runId || ""))
    : { values: isMap(opts.input) ? opts.input : {}, completed: [], skipped: [], workflow: def.name }
  const runId = String(opts.runId || (opts.resume === true ? "" : newRunID()))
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
      report(ctx, runId, st.id, attempt > 1 ? "重试第 " + String(attempt) + " 次" : "派给 " + st.bot)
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

// —— 工具 ——

function stepKind(st: Step): string {
  return "bot:" + st.bot
}

function describeSteps(def: Definition): string {
  const lines: string[] = []
  for (const st of def.steps) {
    let line = "  " + st.id + "  " + stepKind(st) + "  " + clipRunes(st.task, 60)
    if (st.when !== undefined) line += "  [when " + st.when + "]"
    if (st.retry) line += "  [重试 " + String(st.retry.max) + "]"
    if (st.wait === false) line += "  [异步派发]"
    if (st.allowFailure) line += "  [失败继续]"
    lines.push(line)
  }
  return lines.join("\n")
}

function resultText(def: Definition, run: any, persisted: boolean): string {
  const b: string[] = []
  const skipped: string[] = run.state.skipped || []
  const completed: string[] = run.state.completed || []
  b.push("编排「" + def.name + "」" + (run.failure === "" ? "跑完了" : "中途失败") + "(runId " + run.runId + ")")
  if (run.failure !== "") b.push("失败原因:" + run.failure)
  b.push("步骤结果(" + String(completed.length) + "/" + String(def.steps.length) + " 完成):")
  for (const st of def.steps) {
    const out = run.results[st.id]
    if (!out || typeof out !== "object") {
      if (skipped.indexOf(st.id) >= 0) b.push("- " + st.id + "(跳过)")
      else if (completed.indexOf(st.id) >= 0) b.push("- " + st.id + "(已完成,本次续跑未重放)")
      else b.push("- " + st.id + "(未执行)")
      continue
    }
    b.push("- " + st.id + "(" + String(out.status || "ok") + ")")
    if (typeof out.text === "string" && out.text !== "") b.push(indent(out.text, "  "))
  }
  if (!persisted) b.push("注意:运行记录没能写盘(工作区可能只读),runId 无法用于续跑。")
  return b.join("\n")
}

const indent = (text: string, pad: string): string => text.split("\n").map((line) => pad + line).join("\n")

function listText(s: Settings): string {
  const names = listNames(s)
  if (names.length === 0) {
    return "工作区 " + s.dir + " 下还没有编排定义。新建一条:在该目录写 <名字>.json," +
      "形如 {\"workflow\":\"名字\",\"steps\":[{\"id\":\"api\",\"bot\":\"小B\",\"task\":\"补登录接口\"}]}"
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
  return "工作区编排(" + String(names.length) + " 条,目录 " + s.dir + "):\n" + lines.join("\n")
}

export function apply(ctx: Ctx, config?: any): void {
  const s = settingsOf(config)

  ctx.tool(
    {
      name: LIST_TOOL,
      summary: "列出工作区里定义好的机器人派活编排(workflows/*.json);没有定义时说明怎么写",
      readOnly: true,
      timeoutMs: 30_000,
      input: { type: "object", properties: {} },
    },
    () => ({ status: "ok", content: listText(s) }),
  )

  ctx.tool(
    {
      name: SHOW_TOOL,
      summary: "查看一条派活编排:每一步派给谁、做什么、条件与重试;跑之前先看它",
      readOnly: true,
      timeoutMs: 30_000,
      input: {
        type: "object",
        required: ["name"],
        properties: { name: { type: "string", description: "编排名(不带 .json)" } },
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
      const head = "编排「" + def.name + "」" + (def.description === "" ? "" : ":" + def.description)
      return {
        status: "ok",
        content: head + "\n" + describeSteps(def) +
          '\n\n步骤参数里整段 "$.步骤id.结果" 会被替换成前一步的结果;默认同步等待(wait:true)。',
      }
    },
  )

  ctx.tool(
    {
      name: RUN_TOOL,
      summary: "按顺序把编排里的任务派给项目组成员,并把每步结果拿回来",
      timeoutMs: 0,
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", description: "编排名(不带 .json)" },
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
        return { status: "error", content: "编排没有跑起来: " + errText(err) }
      }
      return {
        status: run.failure === "" ? "ok" : "error",
        content: resultText(def, run, run.state.completed.length > 0),
        details: { runId: run.runId, completed: run.state.completed, skipped: run.state.skipped, results: run.results },
      }
    },
  )

  ctx.log("workflow-helper 装配完成(派活编排目录 " + s.dir + ")")
}
