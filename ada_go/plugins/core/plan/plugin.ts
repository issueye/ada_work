// plan:会话级计划(TypeScript 主实现)。
//
// 计划不存内存:每次变更由 ada:plan 写成 `plugin:plan/updated` session 事件,
// 因此 fork/resume/replay 都能恢复;agent-loop 在下一轮请求里注入最新计划,
// control-acp 把它映射成 ACP 的 plan 更新。
//
// 本脚本只负责:工具参数校验、状态/优先级补全与模型可读文本。
// 落盘格式、Normalize 与事件写入由宿主的 ada:plan 负责(同一份 seam/plan 语义)。

import { get, set, update } from "ada:plan"

const SET_TOOL = "plan_set"
const UPDATE_TOOL = "plan_update"
const SHOW_TOOL = "plan_show"

const STATUSES = ["pending", "in_progress", "completed"]

type Ctx = {
  tool: (spec: any, handler: (args: any) => any) => void
}

type Step = {
  content: string
  status?: string
  priority?: string
}

type Plan = {
  title?: string
  steps: Step[]
}

function errText(err: any): string {
  const s = String(err)
  return s.replace(/^Error:\s*/, "")
}

function ok(text: string): any {
  return { status: "ok", content: text }
}

function fail(text: string): any {
  return { status: "error", content: text }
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
    else if (s.status === "completed") marker = "[x]"
    let line = String(i + 1) + ". " + marker + " " + String(s.content || "")
    if (s.priority === "high") line += " (high)"
    lines.push(line)
  }
  return lines.join("\n")
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: SET_TOOL,
      summary: "创建或整体替换当前会话的计划",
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
                content: { type: "string", description: "步骤内容" },
                status: { type: "string", enum: STATUSES },
                priority: { type: "string", enum: ["high", "medium", "low"] },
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
      summary: "更新计划中某一步的状态(1 开始的序号)",
      input: {
        type: "object",
        required: ["index", "status"],
        properties: {
          index: { type: "integer", minimum: 1, description: "步骤序号,从 1 开始" },
          status: { type: "string", enum: STATUSES },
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
      const index = Number(args && args.index)
      const steps = Array.isArray(p.steps) ? p.steps : []
      if (!Number.isInteger(index) || index < 1 || index > steps.length) {
        return fail("index 超出范围: " + String(args && args.index) + "(共 " + String(steps.length) + " 步)")
      }
      try {
        const next = update(index, status) as Plan
        return ok("已更新计划\n" + planText(next))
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
