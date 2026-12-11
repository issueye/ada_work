// ask-helper:向用户提问/通知(TS 后端,界面由宿主的提问通道提供)。
//
// ask_user 支持单题与多题(questions[]);每题还可以单选或多选(multiple)。
// confirm 是是/否;notify_user 单向通知。通道能力来自 ada:ask,
// 没有通道时如实报错,不假装用户回答。

import { ask, notify } from "ada:ask"

const ASK_TOOL = "ask_user"
const CONFIRM_TOOL = "confirm"
const NOTIFY_TOOL = "notify_user"
const DEFAULT_TIMEOUT_MS = 300_000
const MAX_TIMEOUT_MS = 900_000
const MAX_OPTIONS = 6
const MAX_QUESTIONS = 5

type Ctx = { log: (m: string) => void; tool: (spec: any, h: (a: any) => any) => void }
type Item = { question: string; options?: string[]; allowFreeText?: boolean; multiple?: boolean }
type Answer = { id: string; optionId?: string; optionIds?: string[]; text?: string }

function errText(e: any): string { return String(e).replace(/^Error:\s*/, "") }
function ok(t: string): any { return { status: "ok", content: t } }
function fail(t: string): any { return { status: "error", content: t } }
function denied(t: string): any { return { status: "denied", content: t } }
function timeout(t: string): any { return { status: "timeout", content: t } }
function clip(s: string, n: number): string {
  const c = Array.from(s)
  return c.length <= n ? s : c.slice(0, n).join("") + "…"
}
function mapErr(e: any): any {
  const m = errText(e)
  if (/超时/.test(m)) return timeout(m)
  if (/取消|没有可用的提问通道|不可用/.test(m)) return denied(m)
  return fail(m)
}
function timeoutOf(sec: any): number {
  const n = Number(sec)
  if (!Number.isFinite(n) || n <= 0) return DEFAULT_TIMEOUT_MS
  return Math.min(Math.floor(n) * 1000, MAX_TIMEOUT_MS)
}
function buildQuestions(items: Item[]): any[] {
  const out: any[] = []
  for (let i = 0; i < items.length; i++) {
    const item = items[i] || { question: "" }
    const question = String(item.question || "").trim()
    if (question === "") throw new Error("question 不能为空")
    const seen = new Set<string>()
    const options: any[] = []
    for (const raw of item.options || []) {
      const label = String(raw).trim()
      if (label === "" || seen.has(label)) continue
      seen.add(label)
      options.push({ id: "opt-" + String(options.length + 1), label })
    }
    if (options.length > MAX_OPTIONS) throw new Error("选项最多 " + String(MAX_OPTIONS) + " 个")
    let free = options.length === 0
    if (typeof item.allowFreeText === "boolean") free = item.allowFreeText
    if (!free && options.length === 0) throw new Error("没有选项时必须允许自由输入")
    // 多选只对「有选项」的题有意义:没选项时按自由输入处理,不让模型以为能勾选。
    const multiple = options.length > 0 && item.multiple === true
    out.push({ id: "q" + String(i + 1), question, options, allowFreeText: free, multiple })
  }
  if (out.length === 0) throw new Error("至少需要一道题")
  if (out.length > MAX_QUESTIONS) throw new Error("一次最多 " + String(MAX_QUESTIONS) + " 题")
  return out
}
// answerLine 把一道题的回答写成给模型看的一行:多选列出全部选项的文案。
// 回答以 optionIds 为准(seam 会把单选归一成「一项的 optionIds」),text 兜底;
// 选项与自由输入**同时**有时两者都带上,避免用户写的补充说明被丢掉
// (CLI 通道会把它回填成选项文案的拼接,等于 joined 时不算补充)。
function answerLine(q: any, a: Answer): string {
  const opts: any[] = q.options || []
  const ids = Array.isArray(a.optionIds) && a.optionIds.length > 0
    ? a.optionIds
    : (a.optionId ? [a.optionId] : [])
  const labels: string[] = []
  for (const id of ids) {
    const opt = opts.find((o: any) => o.id === id)
    if (opt) labels.push(opt.label)
  }
  const text = String(a.text || "").trim()
  if (labels.length > 0) {
    const joined = labels.join("、")
    const base = "用户选择: " + joined
    if (text !== "" && text !== joined) return base + "；补充: " + text
    return base
  }
  if (text !== "") return "用户回答: " + text
  return "用户没有给出可读的回答"
}
function answersText(questions: any[], answers: Answer[]): string {
  const byID = new Map<string, Answer>()
  for (const a of answers) byID.set(a.id, a)
  const lines: string[] = []
  for (let i = 0; i < questions.length; i++) {
    const q = questions[i]
    const a = byID.get(q.id) || { id: q.id }
    const line = answerLine(q, a)
    if (questions.length === 1) return line
    lines.push(String(i + 1) + ". " + q.question + " → " + line)
  }
  return lines.join("\n")
}
export function apply(ctx: Ctx): void {
  ctx.tool({
    name: ASK_TOOL,
    summary: "向用户提问并等待回答:可以一次问多题(表单式),每题可以单选或多选",
    timeoutMs: MAX_TIMEOUT_MS + 30_000,
    input: {
      type: "object",
      properties: {
        question: { type: "string", minLength: 1, description: "单题提问(与 questions 二选一)" },
        options: { type: "array", maxItems: MAX_OPTIONS, items: { type: "string", minLength: 1 } },
        allowFreeText: { type: "boolean" },
        multiple: { type: "boolean", description: "可多选(勾选多项);只在有 options 时生效,一次至少选一项" },
        questions: {
          type: "array", maxItems: MAX_QUESTIONS,
          items: { type: "object", required: ["question"], properties: {
            question: { type: "string", minLength: 1 },
            options: { type: "array", maxItems: MAX_OPTIONS, items: { type: "string", minLength: 1 } },
            allowFreeText: { type: "boolean" },
            multiple: { type: "boolean", description: "这道题可多选" },
          } },
        },
        timeoutSeconds: { type: "integer", minimum: 1, maximum: 900 },
      },
    },
  }, (args: any) => {
    try {
      const items: Item[] = Array.isArray(args && args.questions) && args.questions.length > 0
        ? args.questions
        : [{ question: (args && args.question) || "", options: (args && args.options) || [], allowFreeText: args && args.allowFreeText, multiple: args && args.multiple }]
      const questions = buildQuestions(items)
      const answers = ask({ questions, timeoutMs: timeoutOf(args && args.timeoutSeconds) }) as Answer[]
      return ok(answersText(questions, answers))
    } catch (e) { return mapErr(e) }
  })

  ctx.tool({
    name: CONFIRM_TOOL,
    summary: "向用户确认一件事(是/否),比 ask_user 更轻",
    timeoutMs: MAX_TIMEOUT_MS + 30_000,
    input: {
      type: "object", required: ["question"],
      properties: {
        question: { type: "string", minLength: 1 },
        timeoutSeconds: { type: "integer", minimum: 1, maximum: 900 },
      },
    },
  }, (args: any) => {
    try {
      const question = String((args && args.question) || "").trim()
      if (question === "") return fail("question 不能为空")
      const questions = [{ id: "q1", question, options: [{ id: "yes", label: "是" }, { id: "no", label: "否" }], allowFreeText: false }]
      const answers = ask({ questions, timeoutMs: timeoutOf(args && args.timeoutSeconds) }) as Answer[]
      const pick = (answers[0] && answers[0].optionId) || ""
      return ok("用户选择: " + (pick === "yes" ? "是" : "否"))
    } catch (e) { return mapErr(e) }
  })

  ctx.tool({
    name: NOTIFY_TOOL,
    summary: "给用户发一条单向通知/提醒,不等回答",
    timeoutMs: 10_000,
    input: {
      type: "object", required: ["text"],
      properties: {
        text: { type: "string", minLength: 1 },
        title: { type: "string" },
        level: { type: "string", enum: ["info", "success", "warning", "error"] },
      },
    },
  }, (args: any) => {
    try {
      const text = String((args && args.text) || "").trim()
      if (text === "") return fail("text 不能为空")
      notify({ text, title: String((args && args.title) || ""), level: String((args && args.level) || "info") })
      return ok("已通知用户")
    } catch (e) { return fail(errText(e)) }
  })
}
