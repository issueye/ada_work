// shell-helper 的 TS 实现:把 shell seam 暴露成模型工具 run_shell。
//
// 安全边界仍属于 shell 实现与策略(shell-guard/sandbox/approval),本插件只做
// 参数映射与结果整理。命令执行走宿主注入模块 ada:shell 的结构化 exec:
// 非零退出、stderr、截断与耗时由工具自己呈现,而不是被宿主当成异常吞掉。
import { exec, platform } from "ada:shell"

type ToolSpec = {
  name: string
  summary?: string
  input?: Record<string, unknown>
  readOnly?: boolean
  timeoutMs?: number
}

type ToolResult = {
  status?: "ok" | "denied" | "error" | "timeout"
  content?: string | Array<{ kind?: string; text: string }>
  details?: unknown
  terminate?: boolean
}

type Ctx = {
  log: (msg: string) => void
  tool: (spec: ToolSpec, handler: (args: RunArgs) => Promise<ToolResult> | ToolResult) => void
}

type Config = {
  program?: string
  args?: string[]
  maxTimeoutSeconds?: number
}

type RunArgs = {
  command?: string
  title?: string
  dir?: string
  timeoutSeconds?: number
}

type ShellResult = {
  stdout: string
  stderr: string
  exitCode: number
  truncated: boolean
  durationMs: number
  timeoutMs?: number
  timeoutClamped?: boolean
  timeoutDefaulted?: boolean
  timedOut?: boolean
  canceled?: boolean
  error?: string
  enforced: boolean
  backend?: string
  mode?: string
}

const MAX_RESULT_BYTES = 64 << 10

// defaultShell 按平台给出默认 shell 与命令前缀;preset 可以覆盖。
function defaultShell(): { program: string; args: string[] } {
  if (platform() === "windows") {
    // Windows 上优先用系统自带的 PowerShell；-NoProfile 避免用户配置影响
    // 命令语义，-NonInteractive 防止 run_shell 卡在交互提示上。
    return { program: "powershell.exe", args: ["-NoLogo", "-NoProfile", "-NonInteractive", "-Command"] }
  }
  return { program: "/bin/sh", args: ["-c"] }
}

function virtualDir(raw: unknown): string {
  if (typeof raw !== "string") return "/workspace"
  const dir = raw.trim().replace(/\\/g, "/")
  if (dir === "") return "/workspace"
  if (dir.startsWith("/")) return dir
  return "/workspace/" + dir.replace(/^\.\//, "")
}

function utf8Size(code: number): number {
  if (code < 0x80) return 1
  if (code < 0x800) return 2
  if (code >= 0xd800 && code <= 0xdbff) return 4
  return 3
}

function utf8Len(s: string): number {
  let n = 0
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    n += utf8Size(c)
    if (c >= 0xd800 && c <= 0xdbff) i++
  }
  return n
}

function truncateUTF8(s: string, limit: number): string {
  let n = 0
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    const size = utf8Size(c)
    if (n + size > limit) return s.slice(0, i)
    n += size
    if (c >= 0xd800 && c <= 0xdbff) i++
  }
  return s
}

function outputText(res: ShellResult): string {
  const parts: string[] = []
  const stdout = res.stdout.trim()
  const stderr = res.stderr.trim()
  if (stdout !== "") parts.push(stdout)
  if (stderr !== "") parts.push("[stderr]\n" + stderr)
  if (parts.length === 0) parts.push("(无输出)")
  if (res.exitCode !== 0) parts.push("[exit " + res.exitCode + "]")
  if (res.truncated) parts.push("[输出已截断]")
  let text = parts.join("\n")
  if (utf8Len(text) > MAX_RESULT_BYTES) {
    text = truncateUTF8(text, MAX_RESULT_BYTES) + "\n[结果已截断]"
  }
  return text
}

function toolError(text: string): ToolResult {
  return { status: "error", content: text }
}

// tailText 取最后输出尾段:超时/取消时模型要看命令卡在哪。
function tailText(s: string, max: number): string {
  const t = s.trim()
  if (t.length <= max) return t
  return "…" + t.slice(t.length - max)
}

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

export function apply(ctx: Ctx, cfg?: Config): void {
  const conf = cfg ?? {}
  const fallback = defaultShell()
  const program = typeof conf.program === "string" && conf.program.trim() !== ""
    ? conf.program.trim()
    : fallback.program
  if (/\s/.test(program)) {
    throw new Error("program 不能包含空白")
  }
  const args = program === fallback.program && (conf.program === undefined || conf.program === "")
    ? fallback.args
    : Array.isArray(conf.args) ? conf.args.map((v) => String(v)) : []

  let maxTimeout = Number(conf.maxTimeoutSeconds)
  if (!Number.isFinite(maxTimeout) || maxTimeout <= 0) maxTimeout = 120
  if (maxTimeout > 1800) maxTimeout = 1800
  maxTimeout = Math.floor(maxTimeout)

  ctx.log("shell-helper(ts) 装配完成,program=" + program + ", maxTimeout=" + maxTimeout + "s")

  ctx.tool(
    {
      name: "run_shell",
      tags: ["shell"],
      summary: "执行程序、构建、测试或文件工具做不到的系统命令;只读文件/目录/文本请用 read_file、list_dir、search_files,不要用 shell 代替文件浏览。必须带 timeoutSeconds 超时(宿主有默认上限并钳制过大值,实际值在结果明示),绝不无限等待;长任务用 background_run 后台执行或拆小范围,超时后不要原样重试",
      readOnly: false,
      timeoutMs: (maxTimeout + 30) * 1000,
      input: {
        type: "object",
        properties: {
          title: {
            type: "string",
            description: "必填：给这次命令起一个简短的卡片标题，说明这次执行要做什么(只用于卡片，不参与执行)",
          },
          command: {
            type: "string",
            description: "要执行的命令,经本机 shell 解析(Windows 默认 PowerShell,其他平台 sh),支持管道与重定向;不要用 Get-Content/Select-String/Get-ChildItem 做本可由文件工具完成的探查",
          },
          dir: {
            type: "string",
            description: "相对工作区的目录;留空表示工作区根目录",
          },
          timeoutSeconds: {
            type: "integer",
            description: "必填：最长运行秒数,按命令预期时长给足但不要贪大(宿主上限内,过大自动钳制并在结果明示实际值;不给走宿主默认 60 并明示)。预计超过上限的长任务改用 background_run 或拆分,不要指望无限等待",
          },
        },
        required: ["command", "title", "timeoutSeconds"],
      },
    },
    async (raw: RunArgs): Promise<ToolResult> => {
      const command = typeof raw?.command === "string" ? raw.command.trim() : ""
      if (command === "") return toolError("command 不能为空")
      const title = typeof raw?.title === "string" ? raw.title.trim() : ""
      if (title === "") return toolError("title 不能为空：请用一句话说明这次命令要做什么")

      // 超时强制:schema 必填;旧调用不给走宿主默认 60 并明示,
      // 给过大钳制到宿主上限并明示原值→实际值,不无限等待。
      const requested = Number(raw?.timeoutSeconds)
      let timeout = requested
      let timeoutNote = ""
      if (!Number.isFinite(timeout) || timeout <= 0) {
        timeout = 60
        timeoutNote = "[超时:未给 timeoutSeconds,宿主默认上限 60s;下次必须显式带超时]"
      } else if (timeout > maxTimeout) {
        timeoutNote = "[超时:请求 " + Math.floor(timeout) + "s 超过宿主上限,已钳制为 " + maxTimeout + "s;更长任务用 background_run 或拆分]"
        timeout = maxTimeout
      }
      timeout = Math.floor(timeout)
      if (timeout <= 0) timeout = 1

      const dir = virtualDir(raw?.dir)
      try {
        const res = await exec(program, args.concat(command), dir, { timeoutMs: timeout * 1000 })
        const actualSeconds = res.timeoutMs ? Math.round(res.timeoutMs / 1000) : timeout
        const details = {
          program,
          dir,
          exitCode: res.exitCode,
          durationMs: res.durationMs,
          timeoutSeconds: actualSeconds,
          timeoutRequestedSeconds: Number.isFinite(requested) && requested > 0 ? Math.floor(requested) : 0,
          timeoutClamped: timeoutNote.indexOf("钳制") >= 0 || !!res.timeoutClamped,
          timeoutDefaulted: timeoutNote.indexOf("默认") >= 0 || !!res.timeoutDefaulted,
          timedOut: !!res.timedOut,
          canceled: !!res.canceled,
          truncated: res.truncated,
          enforced: res.enforced,
          mode: res.mode ?? "",
        }
        if (res.timedOut || res.canceled) {
          // 结构化超时/取消:已运行、超时上限、命令摘要、最后
          // 输出尾段齐全,明示换路不原样重试(进程树已杀)。
          const tail = tailText([res.stdout, res.stderr].filter((s) => s && s.trim() !== "").join("\n"), 4000)
          const head = res.timedOut
            ? "命令超时被终止(进程树已杀,不留孤儿)"
            : "命令被取消(进程树已杀,不留孤儿)"
          return {
            status: "timeout",
            content: [
              head,
              "已运行: " + (res.durationMs / 1000).toFixed(1) + "s;超时上限: " + actualSeconds + "s",
              "命令: " + tailText(command, 200),
              "最后输出尾段:\n" + (tail === "" ? "(无输出)" : tail),
              timeoutNote,
              "提示:不要原样重试。先看尾段卡在哪:拆小范围/先目标包再全量,或用 background_run 后台执行后 background_wait 等结果;确需更久再调大 timeoutSeconds(宿主上限内)。",
            ].filter((s) => s !== "").join("\n"),
            details,
          }
        }
        return {
          // 非零退出是失败而不是绿勾「已完成」:模型/界面都要能识别
          // 起不来的 shell。stdout/stderr 与 [exit N] 仍原样在正文里,不丢诊断信息。
          status: res.exitCode === 0 ? "ok" : "error",
          content: timeoutNote === "" ? outputText(res) : outputText(res) + "\n" + timeoutNote,
          details,
        }
      } catch (err) {
        const msg = errorText(err)
        // CPU 超限多半是命令太重/插件忙碌:给可操作下一步,不让模型原样重试。
        const hint = msg.indexOf("CPU 预算超限") >= 0
          ? "\n提示:命令疑似太重。拆小范围(先目标包再全量),或用 background_run 后台执行后 background_wait 等结果,不要原样重试。"
          : ""
        return toolError("命令执行失败: " + msg + hint)
      }
    },
  )
}
