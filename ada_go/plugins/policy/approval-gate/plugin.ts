// approval-gate:在 tools/pre-execute 里对高风险工具做 fail-closed 审批。
//
// 审批不是 tools 的一部分(seam-api §3.4):gate 只在 waterfall 里问 approval 服务
// (ada:approval.ask),拒绝时抛错,工具 handler 不会被调用。任何非 allow 的结果
// (无审批服务/没有审批人/超时/审批人报错/拒绝)都按拒绝处理。

import { ask as askApproval } from "ada:approval"

const POLICY = "approval-gate"
// 高于其它 pre-execute 策略(先审批,再改写参数)。
const PRIORITY = 300

type Ctx = {
  log: (msg: string) => void
  emit: (event: string, payload?: any) => void
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}

type Settings = {
  tools: Record<string, boolean>
  requireAll: boolean
  backend: string
  timeoutMs: number
}

// strOf/boolOf/intOf 对齐 Go 的 json.Unmarshal:null/缺省取零值,类型不符算配置错误。
function strOf(v: any, field: string): string {
  if (v === undefined || v === null) return ""
  if (typeof v !== "string") throw new Error("approval-gate: " + field + " 必须是字符串")
  return v
}

function boolOf(v: any, field: string): boolean {
  if (v === undefined || v === null) return false
  if (typeof v !== "boolean") throw new Error("approval-gate: " + field + " 必须是布尔值")
  return v
}

function intOf(v: any, field: string): number {
  if (v === undefined || v === null) return 0
  if (typeof v !== "number" || !Number.isFinite(v) || !Number.isInteger(v)) {
    throw new Error("approval-gate: " + field + " 必须是整数")
  }
  return v
}

function normalizeConfig(config?: any): Settings {
  const c = config || {}
  const tools: Record<string, boolean> = {}
  if (c.tools !== undefined && c.tools !== null) {
    if (!Array.isArray(c.tools)) throw new Error("approval-gate: tools 必须是字符串数组")
    for (const raw of c.tools) {
      if (typeof raw !== "string") throw new Error("approval-gate: tools 必须是字符串数组")
      tools[raw.trim()] = true
    }
  }
  return {
    tools,
    requireAll: boolOf(c.requireAll, "requireAll"),
    backend: strOf(c.backend, "backend"),
    timeoutMs: intOf(c.timeoutMs, "timeoutMs"),
  }
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

export function apply(ctx: Ctx, config?: any): void {
  const s = normalizeConfig(config)
  ctx.log("approval-gate(ts) 装配完成(tools=" + Object.keys(s.tools).length + ", requireAll=" + (s.requireAll ? "on" : "off") + ")")
  ctx.waterfall(
    "tools/pre-execute",
    (input: any, next: (v: any) => any) => {
      if (input === null || typeof input !== "object") return next(input)
      const name = typeof input.name === "string" ? input.name : ""
      if (!s.requireAll && !s.tools[name]) return next(input)

      const req: any = {
        id: "tool:" + name,
        source: "tool",
        op: "tool.invoke",
        target: name,
        reason: "工具需要审批: " + name,
      }
      // 详情是审批人的关联键:RPC 需要 sessionId 才能发审批请求,
      // toolCallId 用于把权限弹窗对应到具体的工具调用。
      if (input.sessionId || input.id) {
        const details: any = {}
        if (input.sessionId) details.sessionId = input.sessionId
        if (input.id) details.toolCallId = input.id
        req.details = details
      }
      if (s.timeoutMs > 0) req.timeoutMs = s.timeoutMs

      let out: any
      try {
        out = askApproval(req, s.backend)
      } catch (err) {
        // 宿主调用本身失败同样按拒绝处理(fail-closed)。
        out = { available: true, allow: false, reason: errText(err), error: errText(err) }
      }
      if (!out || out.available !== true) {
        // 没有 approval 服务:与 Go 版一致,不发 approval/decided,直接拒绝。
        throw new Error(POLICY + ": 没有 approval 服务,按拒绝处理")
      }
      const allow = out.allow === true
      const reason = typeof out.reason === "string" ? out.reason : ""
      const approver = typeof out.approver === "string" ? out.approver : ""
      ctx.emit("approval/decided", {
        source: "tool",
        op: "tool.invoke",
        target: name,
        allow,
        approver,
        reason,
      })
      if (out.error) {
        throw new Error(POLICY + ": " + String(out.error))
      }
      if (!allow) {
        throw new Error(POLICY + ": 审批拒绝: " + name + "(" + reason + ")")
      }
      return next(input)
    },
    PRIORITY,
  )
}
