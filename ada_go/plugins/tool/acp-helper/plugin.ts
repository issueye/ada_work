// acp-helper:把 ACP client 的反向能力(读文件/写文件/终端)暴露成模型工具。
//
// 这些工具只在 ACP 连接里可用:客户端声明的能力由 `ada:acp.caps` 反映,
// 宿主仍会再校验一次;会话 id 取自当前工具调用,脚本不能指定别的会话。

import { read, write, run, caps } from "ada:acp"

const READ_TOOL = "acp_read_file"
const WRITE_TOOL = "acp_write_file"
const RUN_TOOL = "acp_run"

const DEFAULT_TIMEOUT_SECONDS = 120
const MAX_TIMEOUT_SECONDS = 600
const MAX_OUTPUT_RUNES = 32 << 10

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

type Caps = { readTextFile?: boolean; writeTextFile?: boolean; terminal?: boolean }

type RunResult = {
  status: string
  output?: string
  truncated?: boolean
  exitCode?: number
  signal?: string
  timedOut?: boolean
  error?: string
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function result(status: string, text: string): any {
  return { status, content: [{ kind: "text", text }] }
}

function ok(text: string): any {
  return result("ok", text)
}

function denied(text: string): any {
  return result("denied", text)
}

function failed(text: string): any {
  return result("error", text)
}

// clip 按字符截断,避免切坏 UTF-8;超限时明确告诉模型输出不完整。
function clip(s: string): string {
  const chars = Array.from(s)
  if (chars.length <= MAX_OUTPUT_RUNES) return s
  return chars.slice(0, MAX_OUTPUT_RUNES).join("") + "\n(输出已截断)"
}

// humanDuration 近似 Go 的 Duration.Round(time.Second).String()。
function humanDuration(seconds: number): string {
  let total = Math.round(seconds)
  if (total < 0) total = 0
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return String(h) + "h" + String(m) + "m" + String(s) + "s"
  if (m > 0) return String(m) + "m" + String(s) + "s"
  return String(s) + "s"
}

// failFrom 把宿主拒绝(会话/能力缺失)映射成 denied,其余按前缀记错误。
function failFrom(prefix: string, err: any): any {
  const msg = errText(err)
  if (/缺少会话|未声明|不可用/.test(msg)) return denied(msg)
  return failed(prefix + msg)
}

function currentCaps(): { caps: Caps | null; problem: string } {
  try {
    return { caps: caps() as Caps, problem: "" }
  } catch (err) {
    return { caps: null, problem: "ACP client 不可用: " + errText(err) }
  }
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: READ_TOOL,
      summary: "通过 ACP client 读取文本文件(客户端视角的绝对路径)",
      readOnly: true,
      timeoutMs: 60_000,
      input: {
        type: "object",
        required: ["path"],
        properties: {
          path: { type: "string", description: "客户端视角的绝对路径" },
          line: { type: "integer", minimum: 1, description: "起始行(可选)" },
          limit: { type: "integer", minimum: 1, description: "最多行数(可选)" },
        },
      },
    },
    (args: any) => {
      const c = currentCaps()
      if (!c.caps) return denied(c.problem)
      if (!c.caps.readTextFile) return denied("ACP client 未声明 fs.readTextFile")
      const path = String((args && args.path) || "").trim()
      if (path === "") return failed("path 不能为空")
      const line = Number(args && args.line) > 0 ? Math.floor(Number(args.line)) : 0
      const limit = Number(args && args.limit) > 0 ? Math.floor(Number(args.limit)) : 0
      try {
        return ok(clip(String(read(path, line, limit))))
      } catch (err) {
        return failFrom("读取失败: ", err)
      }
    },
  )

  ctx.tool(
    {
      name: WRITE_TOOL,
      summary: "通过 ACP client 写入文本文件(客户端视角的绝对路径)",
      timeoutMs: 60_000,
      input: {
        type: "object",
        required: ["path", "content"],
        properties: {
          path: { type: "string", description: "客户端视角的绝对路径" },
          content: { type: "string", description: "完整文件内容" },
        },
      },
    },
    (args: any) => {
      const c = currentCaps()
      if (!c.caps) return denied(c.problem)
      if (!c.caps.writeTextFile) return denied("ACP client 未声明 fs.writeTextFile")
      const path = String((args && args.path) || "").trim()
      if (path === "") return failed("path 不能为空")
      const content = String((args && args.content) || "")
      try {
        return ok(String(write(path, content)))
      } catch (err) {
        return failFrom("写入失败: ", err)
      }
    },
  )

  ctx.tool(
    {
      name: RUN_TOOL,
      summary: "在 ACP client 的终端里执行命令,等待退出并返回输出",
      timeoutMs: (MAX_TIMEOUT_SECONDS + 30) * 1000,
      input: {
        type: "object",
        required: ["command"],
        properties: {
          command: { type: "string", description: "可执行文件名" },
          args: { type: "array", items: { type: "string" } },
          cwd: { type: "string", description: "工作目录(可选)" },
          timeoutSeconds: { type: "integer", minimum: 1, maximum: MAX_TIMEOUT_SECONDS },
          outputByteLimit: { type: "integer", minimum: 1 },
        },
      },
    },
    (args: any) => {
      const c = currentCaps()
      if (!c.caps) return denied(c.problem)
      if (!c.caps.terminal) return denied("ACP client 未声明 terminal")
      const command = String((args && args.command) || "").trim()
      if (command === "") return failed("command 不能为空")
      let timeoutSeconds = DEFAULT_TIMEOUT_SECONDS
      if (Number(args && args.timeoutSeconds) > 0) timeoutSeconds = Math.floor(Number(args.timeoutSeconds))
      if (timeoutSeconds > MAX_TIMEOUT_SECONDS) timeoutSeconds = MAX_TIMEOUT_SECONDS
      const spec: any = { command, timeoutMs: timeoutSeconds * 1000 }
      if (Array.isArray(args && args.args)) spec.args = args.args.map(String)
      if (args && args.cwd) spec.cwd = String(args.cwd)
      if (Number(args && args.outputByteLimit) > 0) spec.outputByteLimit = Math.floor(Number(args.outputByteLimit))

      let res: RunResult
      try {
        res = run(spec) as RunResult
      } catch (err) {
        return failFrom("创建终端失败: ", err)
      }
      const output = clip(String(res.output || ""))
      if (res.status === "failed") {
        if (res.timedOut) {
          return result("timeout", "等待终端超时(" + humanDuration(timeoutSeconds) + ")\n" + output)
        }
        return failed("等待终端失败: " + String(res.error || "") + "\n" + output)
      }
      let text = output
      if (res.truncated) text += "\n(客户端已截断输出)"
      if (typeof res.exitCode === "number" && res.exitCode !== 0) {
        return failed("退出码 " + String(res.exitCode) + "\n" + text)
      }
      if (res.signal) {
        return failed("被信号终止: " + String(res.signal) + "\n" + text)
      }
      return ok(text)
    },
  )
}
