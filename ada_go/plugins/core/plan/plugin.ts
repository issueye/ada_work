// plan:会话级计划(TypeScript 主实现)。
//
// 计划不存内存:每次变更由 ada:plan 写成 `plugin:plan/updated` session 事件,
// 因此 fork/resume/replay 都能恢复;agent-loop 在下一轮请求里注入最新计划,
// 宿主把 plan/updated 事件映射成任务面板更新。
//
// 本脚本只负责:工具参数校验、状态/优先级补全与模型可读文本。
// 落盘格式、Normalize 与事件写入由宿主的 ada:plan 负责(同一份 seam/plan 语义)。

import { get, set, update } from "ada:plan"
import { amendBrief } from "ada:brief"
import { errText, ok, fail } from "ada:tool"

const SET_TOOL = "plan_set"
const UPDATE_TOOL = "plan_update"
const SHOW_TOOL = "plan_show"
const AMEND_TOOL = "brief_amend"

const STATUSES = ["pending", "in_progress", "blocked", "completed"]

type Ctx = {
  tool: (spec: any, handler: (args: any) => any) => void
}

type Step = {
  id?: string
  content: string
  status?: string
  priority?: string
  acceptance?: string
  evidence?: string
  briefRefs?: string[]
}

type Plan = {
  title?: string
  steps: Step[]
}

// planText 与 seam/plan 的 Text 保持一致:状态用 [ ]/[~]/[x],高优先级额外标注。
function planText(p: Plan): string {
  const lines: string[] = []
  let head = "# 当前计划"
  if (typeof p.title === "string" && p.title !== "") head += ": " + p.title
  lines.push(head)
  const steps = Array.isArray(p.steps) ? p.steps : []
  for (let i = 0; i < steps.length; i++) {
    const s = steps[i] || ({} as Step)
    let marker = "[ ]"
    if (s.status === "in_progress") marker = "[~]"
    else if (s.status === "blocked") marker = "[!]"
    else if (s.status === "completed") marker = "[x]"
    let line = String(i + 1) + ". " + marker + " " + String(s.content || "")
    if (s.priority === "high") line += " (high)"
    if (s.acceptance) line += " | 验收: " + s.acceptance
    if (s.evidence) line += " | 证据: " + s.evidence
    if (Array.isArray(s.briefRefs) && s.briefRefs.length > 0) line += " | 契约: " + s.briefRefs.join(",")
    if (s.id) line += " | id: " + s.id
    lines.push(line)
  }
  return lines.join("\n")
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: SET_TOOL,
      tags: ["plan"],
      summary: "创建或整体替换当前会话的计划;每步用 briefRefs 关联任务契约条目 id(如 A1/D1),带 briefRefs 时 acceptance 可省略(验收以契约条目为准,只有更细的步级标准才写);步 id 可省略,宿主按内容继承/补稳定 id;完成时用 plan_update 带 evidence(命令+结果)",
      input: {
        type: "object",
        required: ["steps"],
        properties: {
          title: { type: "string", description: "计划标题(可选)" },
          steps: {
            type: "array",
            minItems: 1,
            items: {
              type: "object",
              required: ["content"],
              properties: {
                id: { type: "string", description: "步的稳定 id(可选,省略由宿主按内容继承上一版或补 s1/s2…;给了必须唯一)" },
                content: { type: "string", description: "步骤内容" },
                status: { type: "string", enum: STATUSES },
                priority: { type: "string", enum: ["high", "medium", "low"] },
                acceptance: { type: "string", description: "验收标准:怎么算这一步做完。带 briefRefs 时可省略(以契约条目为验收口径),只有比契约更细的步级标准才写" },
                evidence: { type: "string", description: "完成证据:跑过的命令+结果/改动文件" },
                briefRefs: {
                  type: "array",
                  items: { type: "string" },
                  description: "关联的任务契约条目 id,如 [\"A1\",\"D1\"];机器人模式汇报逐项核对靠它追溯",
                },
              },
            },
          },
        },
      },
    },
    (args: any) => {
      try {
        // ada:plan.set 会做 Normalize(补默认值、校验上限)并追加事件。
        const p = set(args || {}) as Plan
        return ok("已更新计划\n" + planText(p))
      } catch (err) {
        return fail(errText(err))
      }
    },
  )

  ctx.tool(
    {
      name: UPDATE_TOOL,
      tags: ["plan"],
      summary: "更新计划中某一步的状态(按步 id 或 1 开始的序号,二选一);标 completed 时带 evidence 证明验收通过",
      input: {
        type: "object",
        required: ["status"],
        properties: {
          id: { type: "string", description: "步的稳定 id(plan_set 返回/计划文本里的 id: s1);给了优先按 id 定位,重排后仍准" },
          index: { type: "integer", minimum: 1, description: "步骤序号,从 1 开始(与 id 二选一)" },
          status: { type: "string", enum: STATUSES },
          evidence: { type: "string", description: "完成证据(标 completed 时必填其一:命令+结果/文件清单)" },
        },
      },
    },
    (args: any) => {
      const status = String((args && args.status) || "")
      if (STATUSES.indexOf(status) < 0) return fail("status 非法: " + status)
      let p: Plan | null = null
      try {
        p = get() as Plan | null
      } catch (err) {
        return fail(errText(err))
      }
      if (!p) return fail("还没有计划,先调用 " + SET_TOOL)
      const stepId = typeof args?.id === "string" ? args.id.trim() : ""
      const index = Number(args && args.index)
      const steps = Array.isArray(p.steps) ? p.steps : []
      if (stepId === "" && (!Number.isInteger(index) || index < 1 || index > steps.length)) {
        return fail("index 超出范围: " + String(args && args.index) + "(共 " + String(steps.length) + " 步);也可以传步 id")
      }
      try {
        const next = update(stepId === "" ? index : 0, status, typeof args?.evidence === "string" ? args.evidence : "", stepId) as Plan
        return ok("已更新计划\n" + planText(next))
      } catch (err) {
        return fail(errText(err))
      }
    },
  )

  ctx.tool(
    {
      name: AMEND_TOOL,
      summary: "修订本轮任务契约(append-only):只能新增交付/验收条目,或以新条目 supersede 旧条目(带 reason),不能删改已有验收——被取代的旧条目保留留痕、汇报明示,核对口径以新条目为准。返回新条目 id,plan briefRefs 改关联新 id。不要用修订降低验收门槛自证完成;无契约(AGENT 模式)时报错",
      input: {
        type: "object",
        required: ["section", "text", "reason"],
        properties: {
          section: { type: "string", enum: ["deliverable", "acceptance"], description: "新增条目属于交付还是验收" },
          text: { type: "string", description: "新条目文案(≤200 字,不静默截断)" },
          supersedes: { type: "string", description: "可选:被取代的同段现行条目 id,如 \"A2\";省略为纯新增" },
          reason: { type: "string", description: "为什么修订(必填,汇报明示)" },
        },
      },
    },
    (args: any) => {
      try {
        const rec = amendBrief({
          section: String((args && args.section) || ""),
          text: String((args && args.text) || ""),
          supersedes: typeof args?.supersedes === "string" ? args.supersedes : "",
          reason: String((args && args.reason) || ""),
        }) as any
        let msg = "已修订契约:新增 " + String(rec.id) + "「" + String(rec.text) + "」"
        if (rec.supersedes) {
          msg += ",取代 " + String(rec.supersedes) + "(旧条目保留留痕,核对以 " + String(rec.id) + " 为准,plan briefRefs 请改关联 " + String(rec.id) + ")"
        }
        return ok(msg + ";汇报将明示本次修订。")
      } catch (err) {
        return fail(errText(err))
      }
    },
  )

  ctx.tool(
    {
      name: SHOW_TOOL,
      summary: "查看当前会话的计划",
      readOnly: true,
      input: { type: "object" },
    },
    () => {
      try {
        const p = get() as Plan | null
        if (!p) return ok("当前没有计划")
        return ok(planText(p))
      } catch (err) {
        return fail(errText(err))
      }
    },
  )
}
