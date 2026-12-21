// pty-console 的 agent 后端：pty_* 工具走桌面宿主的 terminal 扩展，操作的是
// 同一个右侧 PTY 控制台（用户能在抽屉里看到输出）。宿主没有声明 terminal
// 扩展时明确拒绝，不退回到另一套旁路 shell。

import { caps, invoke } from "ada:host"

const EXTENSION = "terminal"
const OPEN_TOOL = "pty_open"
const WRITE_TOOL = "pty_write"
const READ_TOOL = "pty_read"
const RESIZE_TOOL = "pty_resize"
const CLOSE_TOOL = "pty_close"

const MAX_READ_CHARS = 32000

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

type TerminalState = {
  id?: number
  running?: boolean
  pid?: number
  cwd?: string
  shell?: string
  cols?: number
  rows?: number
  exitCode?: number
  error?: string
  output?: string
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function ok(text: string): any {
  return { status: "ok", content: text }
}

function denied(text: string): any {
  return { status: "denied", content: text }
}

function failed(text: string): any {
  return { status: "error", content: text }
}

function ensureExtension(): string | null {
  try {
    const c: any = caps()
    if (!c || !Array.isArray(c.extensions) || c.extensions.indexOf(EXTENSION) < 0) {
      return "当前宿主没有声明 terminal 扩展；pty_* 工具只在桌面版 ada_chat 可用"
    }
    return null
  } catch (err) {
    return "RPC client 不可用: " + errText(err)
  }
}

function withTerminal(prefix: string, fn: () => any): any {
  const problem = ensureExtension()
  if (problem !== null) return denied(problem)
  try {
    return fn()
  } catch (err) {
    return failed(prefix + ": " + errText(err))
  }
}

function stateText(s: TerminalState): string {
  const lines: string[] = []
  if (s.running === true) lines.push("状态: 运行中")
  else if (s.id && s.id > 0) lines.push("状态: 已退出 (退出码 " + String(s.exitCode || 0) + ")")
  else lines.push("状态: 未启动")
  if (s.cwd) lines.push("工作区: " + s.cwd)
  if (s.shell) lines.push("Shell: " + s.shell)
  if (s.id && s.id > 0) lines.push("会话: #" + String(s.id))
  if (s.error) lines.push("错误: " + s.error)
  return lines.join("\n")
}

function clipText(text: string, max: number): string {
  const chars = Array.from(text)
  if (chars.length <= max) return text
  return chars.slice(0, max).join("") + "\n(输出已截断；可用 pty_read 继续读取)"
}

/** 把旧的控制序列与回车清理成适合模型阅读的文本；不改 PTY 的原始字节。 */
function cleanOutput(raw: string): string {
  return String(raw || "")
    .replace(/\u001b\][^\u0007]*(?:\u0007|\u001b\\)/g, "")
    .replace(/\u001b\[[0-?]*[ -/]*[@-~]/g, "")
    .replace(/\u001b[()][0-9A-Za-z]/g, "")
    .replace(/\u001b[=>]/g, "")
    .replace(/\u0007/g, "")
    .replace(/\r/g, "")
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: OPEN_TOOL,
      summary: "在当前会话绑定的工作区目录打开（或复用）桌面 PTY 控制台；需要真实交互终端时先调它，再用 pty_write / pty_read",
      readOnly: false,
      input: { type: "object", properties: {} },
    },
    () =>
      withTerminal("打开 PTY 控制台失败", () => {
        const out = invoke("terminal.open", {}) as TerminalState
        return ok(stateText(out) + "\n提示: 用 pty_write 发送输入，用 pty_read 读取输出。")
      }),
  )

  ctx.tool(
    {
      name: WRITE_TOOL,
      summary: "向当前 PTY 控制台写入文本；默认在末尾自动回车。需要发送原始控制键时把 enter 设为 false（如 Ctrl+C = \"\\u0003\"）",
      readOnly: false,
      input: {
        type: "object",
        required: ["text"],
        properties: {
          text: { type: "string", description: "要写入终端的文本（不要把 \\r 再手写一遍；默认自动加）" },
          enter: { type: "boolean", description: "是否在末尾自动加回车，默认 true" },
        },
      },
    },
    (args) =>
      withTerminal("写入 PTY 控制台失败", () => {
        const text = typeof args.text === "string" ? args.text : ""
        if (text.length === 0) return failed("写入 PTY 控制台失败: text 不能为空")
        const enter = args.enter !== false
        invoke("terminal.write", { text: enter ? text + "\r" : text })
        return ok(enter ? "已发送（已自动回车）。请调用 pty_read 读取输出。" : "已写入终端（未自动回车）。")
      }),
  )

  ctx.tool(
    {
      name: READ_TOOL,
      summary: "读取当前 PTY 控制台的新输出；waitMs 是等待新输出或退出的毫秒数（默认 500，最大 20000）",
      readOnly: false,
      input: {
        type: "object",
        properties: {
          waitMs: { type: "integer", minimum: 0, maximum: 20000, description: "没有现成输出时最多等多久；0 表示立即返回" },
        },
      },
    },
    (args) =>
      withTerminal("读取 PTY 控制台失败", () => {
        const wait = typeof args.waitMs === "number" ? Math.max(0, Math.min(20000, Math.floor(args.waitMs))) : 500
        const out = invoke("terminal.read", { waitMs: wait }) as TerminalState
        let text = stateText(out)
        const output = cleanOutput(out.output || "")
        if (output === "") text += "\n(这段时间没有新的输出)"
        else text += "\n--- 新输出 ---\n" + clipText(output, MAX_READ_CHARS)
        return ok(text)
      }),
  )

  ctx.tool(
    {
      name: RESIZE_TOOL,
      summary: "调整当前 PTY 控制台的列数与行数（20–400 列，5–200 行）",
      readOnly: false,
      input: {
        type: "object",
        required: ["cols", "rows"],
        properties: {
          cols: { type: "integer", minimum: 20, maximum: 400, description: "列数" },
          rows: { type: "integer", minimum: 5, maximum: 200, description: "行数" },
        },
      },
    },
    (args) =>
      withTerminal("调整 PTY 控制台尺寸失败", () => {
        invoke("terminal.resize", { cols: args.cols, rows: args.rows })
        return ok("PTY 控制台已调整为 " + String(args.cols) + " 列 × " + String(args.rows) + " 行。")
      }),
  )

  ctx.tool(
    {
      name: CLOSE_TOOL,
      summary: "关闭当前 PTY 控制台并结束其 shell 进程；需要重新使用时再调用 pty_open",
      readOnly: false,
      input: { type: "object", properties: {} },
    },
    () =>
      withTerminal("关闭 PTY 控制台失败", () => {
        invoke("terminal.close", {})
        return ok("PTY 控制台已关闭。")
      }),
  )
}
