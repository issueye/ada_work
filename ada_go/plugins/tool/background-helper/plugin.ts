// background-helper:把命令/脚本放到后台执行,返回 job id;完成后结果在下一轮
// llm/request 自动进入同一会话。
//
// 执行仍走 shell 链(guard/sandbox/approval/workspace 照常);后台与 job 状态由
// 宿主 `ada:jobs` 管理(agent 进程内存,重启即丢)。本脚本负责配置、工具文案与
// 「完成结果注入请求」的格式化。

import { appendSystemSection } from "ada:prompt"
import { run, get, list, wait, cancel, takeCompleted } from "ada:jobs"
import { current as currentSession } from "ada:session"
import { errText, ok, fail, clip } from "ada:tool"
// llm/request 优先级:登记表 seam/llm RequestPriorities 的 background-helper 条目
// (单一登记处,值由 catalog 守卫测试对账,不要在本文件改数)。
const LLM_REQUEST_PRIORITY = 150

const RUN_TOOL = "background_run"
const STATUS_TOOL = "background_status"
const LIST_TOOL = "background_list"
const WAIT_TOOL = "background_wait"
const CANCEL_TOOL = "background_cancel"

const DEFAULT_MAX_CONCURRENT = 4
const DEFAULT_TIMEOUT_SECONDS = 600
const DEFAULT_MAX_TIMEOUT_SECONDS = 1800
const DEFAULT_MAX_INJECT_BYTES = 16 << 10
const WAIT_LIMIT_SECONDS = 300
// 机器人主轮等待封顶(主轮阻塞审计):主轮只管派发/汇报,
// background_wait 一等 5 分钟就把会话占死、新消息只能
// steer/排队。机器人主轮单次最多等 20 秒,未完返回仍在
// 运行+结束本轮口径,完成结果自动回送补报;子代理/AGENT
// 会话 execMode 不是 robot,等待口径不变。
const ROBOT_MAIN_WAIT_LIMIT_SECONDS = 20

function robotMain(): boolean {
  try {
    const cur: any = currentSession()
    return !!cur && String(cur.execMode || "") === "robot"
  } catch (e) { return false }
}
const COMPLETED_MARKER = "【后台任务完成】"

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priorityOrOptions?: number | { priority?: number; timeoutMs?: number; mode?: "mandatory" | "best-effort" }) => void
}

type Config = {
  program?: string
  args?: string[]
  maxConcurrent?: number
  defaultTimeoutSeconds?: number
  maxTimeoutSeconds?: number
  maxInjectBytes?: number
  injectCompletedResults?: boolean
}

type Settings = {
  program: string
  args: string[]
  maxConcurrent: number
  timeoutMs: number
  maxTimeoutMs: number
  maxInjectBytes: number
  inject: boolean
}

type Job = {
  id: string
  session?: string
  label?: string
  command?: string
  status: string
  exitCode: number
  stdout?: string
  stderr?: string
  error?: string
  started?: string
  durationMs?: number
  timeoutMs?: number
  timeoutClamped?: boolean
  timeoutDefaulted?: boolean
  notified?: boolean
}

function runeLen(s: string): number {
  return Array.from(s).length
}

function clampInt(v: any, lo: number, hi: number, fallback: number): number {
  const n = Number(v)
  if (!Number.isFinite(n) || n < lo) return fallback
  return Math.min(Math.floor(n), hi)
}

function normalizeConfig(config?: Config): Settings {
  const c = config || {}
  let timeoutMs = Number(c.defaultTimeoutSeconds) > 0
    ? Math.floor(Number(c.defaultTimeoutSeconds)) * 1000
    : DEFAULT_TIMEOUT_SECONDS * 1000
  let maxTimeoutMs = Number(c.maxTimeoutSeconds) > 0
    ? Math.floor(Number(c.maxTimeoutSeconds)) * 1000
    : DEFAULT_MAX_TIMEOUT_SECONDS * 1000
  if (timeoutMs > maxTimeoutMs) timeoutMs = maxTimeoutMs
  return {
    program: typeof c.program === "string" ? c.program.trim() : "",
    args: Array.isArray(c.args) ? c.args.map(String) : [],
    maxConcurrent: clampInt(c.maxConcurrent, 1, 32, DEFAULT_MAX_CONCURRENT),
    timeoutMs,
    maxTimeoutMs,
    maxInjectBytes: clampInt(c.maxInjectBytes, 256, 1 << 20, DEFAULT_MAX_INJECT_BYTES),
    inject: c.injectCompletedResults !== false,
  }
}

// humanDuration 近似 Go 的 Duration.Round(time.Second).String()。
function humanDuration(ms: number): string {
  let total = Math.round(ms / 1000)
  if (total < 0) total = 0
  if (total < 60) return String(total) + "s"
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return String(h) + "h" + String(m) + "m" + String(s) + "s"
  return String(m) + "m" + String(s) + "s"
}

function output(j: Job): string {
  const parts: string[] = []
  if (j.stdout) parts.push(String(j.stdout))
  if (j.stderr) parts.push("stderr:\n" + String(j.stderr))
  return parts.length === 0 ? "(无输出)" : parts.join("\n")
}

function renderLine(j: Job): string {
  let line = j.id
  if (j.session) line += " [session " + j.session + "]"
  line += " " + (j.status || "running")
  if (j.label) line += " · " + j.label
  if (j.command) line += " · `" + clip(String(j.command), 80) + "`"
  if (j.status === "running") {
    const started = Date.parse(String(j.started || ""))
    line += " · " + humanDuration(Number.isFinite(started) ? Date.now() - started : 0)
  } else {
    if (j.exitCode) line += " · exit=" + String(j.exitCode)
    line += " · " + humanDuration(Number(j.durationMs) || 0)
  }
  return line
}

function render(j: Job): string {
  let text = renderLine(j)
  if (j.timeoutMs) {
    text += "\n超时上限: " + humanDuration(Number(j.timeoutMs) || 0)
    if (j.timeoutClamped) text += "(宿主钳制)"
    if (j.timeoutDefaulted) text += "(宿主默认)"
  }
  if (j.status === "timeout") {
    // 结构化超时与 run_shell 同口径:已运行/上限/命令/尾段
    // 在错误与输出里齐全,明示换路不原样重试。
    text += "\n已运行: " + humanDuration(Number(j.durationMs) || 0) +
      ";命令: " + clip(String(j.command || ""), 200)
  }
  if (j.error) text += "\n错误: " + j.error
  text += "\n输出:\n" + clip(output(j), 4000)
  if (j.status === "timeout") {
    text += "\n提示:不要原样重试。拆小范围/缩短单次工作量,或确需更久再调大 timeoutSeconds(宿主上限内)。"
  }
  return text
}

function renderCompleted(jobs: Job[], maxBytes: number): string {
  let text = COMPLETED_MARKER + "\n"
  text += "这是后台任务的真实结果:若它是验证命令,立即 plan_update 回写对应步 evidence(命令与结果)并据此核对契约条目;结果未回前不得宣称验证完成,已汇报过的要补报结论。\n"
  for (let i = 0; i < jobs.length; i++) {
    text += render(jobs[i]) + "\n"
    if (runeLen(text) >= maxBytes) {
      text += "…(其余结果已省略)"
      break
    }
  }
  return clip(text, maxBytes)
}

export function apply(ctx: Ctx, config?: Config): void {
  const s = normalizeConfig(config)

  // 完成结果注入:优先级(登记表 background-helper 条目)包住下游、post-next 追加,每个任务只投递一次。
  // 必须 post-next:memory-helper 同样 post-next 取 lastUserText 作
  // 自动召回 query,本插件若在 next 前先把完成结果追加为最后一条 user
  // 消息,召回 query 就变成后台结果文本而非用户原话(与 robot-dispatch
  // 批1 同口径)。post-next 后完成结果仍是请求最后一条消息;下游报错时
  // 不取任务(takeCompleted 不调用),结果留待下一次请求投递,不丢。
  if (s.inject) {
    ctx.waterfall(
      "llm/request",
      (req: any, next: (v: any) => any) => {
        const out = next(req)
        try {
          const target = out !== null && typeof out === "object" ? out : req
          if (target && Array.isArray(target.messages) && target.sessionId) {
            const done = takeCompleted() as Job[]
            if (Array.isArray(done) && done.length > 0) {
              const text = renderCompleted(done, s.maxInjectBytes)
              // 后台结果是「这次才有的新事实」,每轮都可能出现,所以追加到**请求最末尾**:
              // 它排在稳定内容与历史对话之后,变化只废掉自身之后的一小段。
              appendSystemSection(target.messages, COMPLETED_MARKER, text)
            }
          }
        } catch (err) {
          ctx.log("后台结果注入失败: " + errText(err))
        }
        return out
      },
      { priority: LLM_REQUEST_PRIORITY, mode: "best-effort" },
    )
  }

  ctx.tool(
    {
      name: RUN_TOOL,
      summary: "把命令/脚本放到后台执行,立即返回 job id;完成后结果自动进入会话上下文。必须带 timeoutSeconds 超时(宿主有默认上限并钳制过大值,实际值明示),长任务走这里而不是 run_shell 无限等待;超时后不要原样重试",
      timeoutMs: 30_000,
      input: {
        type: "object",
        required: ["command", "timeoutSeconds"],
        properties: {
          command: { type: "string", description: "要执行的命令/脚本(Windows 默认交给 PowerShell,其他平台交给 sh -c)" },
          label: { type: "string", description: "给人看的一句话说明" },
          cwd: { type: "string", description: "可选工作目录(虚拟路径,如 /workspace/sub)" },
          timeoutSeconds: {
            type: "integer",
            minimum: 1,
            maximum: Math.floor(s.maxTimeoutMs / 1000),
            description: "必填：超时秒数,按预期时长给足但不要贪大(不给走宿主默认 " + String(Math.floor(s.timeoutMs / 1000)) + " 并明示,超过最长 " + String(Math.floor(s.maxTimeoutMs / 1000)) + " 自动钳制并明示实际值)",
          },
        },
      },
    },
    (args: any) => {
      const command = String((args && args.command) || "").trim()
      if (command === "") return fail("command 不能为空")
      const requestedSeconds = Number(args && args.timeoutSeconds)
      let timeoutMs = s.timeoutMs
      let timeoutNote = ""
      if (requestedSeconds > 0) {
        timeoutMs = Math.floor(requestedSeconds) * 1000
        if (timeoutMs > s.maxTimeoutMs) {
          timeoutNote = "(请求 " + Math.floor(requestedSeconds) + "s 超过宿主上限,已钳制)"
          timeoutMs = s.maxTimeoutMs
        }
      } else {
        timeoutNote = "(未给 timeoutSeconds,宿主默认;下次必须显式带超时)"
      }
      let job: Job
      try {
        job = run({
          command,
          label: String((args && args.label) || ""),
          cwd: String((args && args.cwd) || ""),
          timeoutMs,
          program: s.program,
          args: s.args,
          maxConcurrent: s.maxConcurrent,
        }) as Job
      } catch (err) {
        return fail(errText(err))
      }
      let text = "已启动后台任务 " + job.id + "\n命令: " + command +
        "\n超时: " + humanDuration(job.timeoutMs ? Number(job.timeoutMs) : timeoutMs) + timeoutNote +
        "\n它不会阻塞本轮;用 " + STATUS_TOOL + " id=" + job.id + " 查询,完成后结果会自动进入下一轮上下文。" +
        "\n若这是验证命令:结果未回前契约验证只能标未完成,不要以「进行中」收尾汇报;等结果回送后 plan_update 回写 evidence 并补报。"
      if (robotMain()) {
        text += "\n机器人主轮不要用 " + WAIT_TOOL + " 在主轮等它(单次封顶 " + ROBOT_MAIN_WAIT_LIMIT_SECONDS +
          " 秒):先汇报结论并明示验证未完成、结束本轮释放会话,完成结果回送后补报。"
      }
      return ok(text)
    },
  )

  ctx.tool(
    {
      name: STATUS_TOOL,
      summary: "查询后台任务状态与已有输出(不阻塞)",
      readOnly: true,
      timeoutMs: 10_000,
      input: {
        type: "object",
        required: ["id"],
        properties: { id: { type: "string", description: "background_run 返回的 job id" } },
      },
    },
    (args: any) => {
      const id = String((args && args.id) || "").trim()
      if (id === "") return fail("id 不能为空")
      try {
        return ok(render(get(id) as Job))
      } catch (err) {
        return fail(errText(err))
      }
    },
  )

  ctx.tool(
    {
      name: LIST_TOOL,
      summary: "列出当前会话的后台任务",
      readOnly: true,
      timeoutMs: 10_000,
      input: {
        type: "object",
        properties: {
          includeDone: { type: "boolean", description: "是否包含已结束任务;默认只看运行中的" },
        },
      },
    },
    (args: any) => {
      let jobs: Job[]
      try {
        jobs = list(args && args.includeDone === true) as Job[]
      } catch (err) {
        return fail(errText(err))
      }
      if (!Array.isArray(jobs) || jobs.length === 0) return ok("没有后台任务")
      let text = "后台任务(" + String(jobs.length) + " 个):"
      for (const j of jobs) text += "\n- " + renderLine(j)
      return ok(text)
    },
  )

  ctx.tool(
    {
      name: WAIT_TOOL,
      summary: "等待后台任务完成(最多 5 分钟),完成则返回输出",
      readOnly: true,
      timeoutMs: (WAIT_LIMIT_SECONDS + 30) * 1000,
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "string" },
          timeoutSeconds: {
            type: "integer", minimum: 1, maximum: WAIT_LIMIT_SECONDS,
            description: "本次最多等多久,默认 " + String(WAIT_LIMIT_SECONDS) + " 秒",
          },
        },
      },
    },
    async (args: any) => {
      const id = String((args && args.id) || "").trim()
      if (id === "") return fail("id 不能为空")
      let waitSeconds = WAIT_LIMIT_SECONDS
      if (Number(args && args.timeoutSeconds) > 0) waitSeconds = Math.floor(Number(args.timeoutSeconds))
      const robot = robotMain()
      if (robot && waitSeconds > ROBOT_MAIN_WAIT_LIMIT_SECONDS) waitSeconds = ROBOT_MAIN_WAIT_LIMIT_SECONDS
      let job: Job
      try {
        job = await wait(id, waitSeconds * 1000) as Job
      } catch (err) {
        return fail("等待被取消: " + errText(err))
      }
      if (!job || job.status === "running") {
        let text = "后台任务 " + id + " 仍在运行(已等待 " + humanDuration(waitSeconds * 1000) + ");可稍后 status/list 或继续当前工作。"
        if (robot) {
          text += "机器人主轮不要继续在主轮等:先汇报结论并明示验证/任务未完成、结束本轮释放会话,完成结果会自动回送下一轮上下文补报。"
        }
        return ok(text)
      }
      return ok(render(job))
    },
  )

  ctx.tool(
    {
      name: CANCEL_TOOL,
      summary: "取消一个仍在运行的后台任务",
      timeoutMs: 10_000,
      input: {
        type: "object",
        required: ["id"],
        properties: { id: { type: "string" } },
      },
    },
    (args: any) => {
      const id = String((args && args.id) || "").trim()
      if (id === "") return fail("id 不能为空")
      let res: any
      try {
        res = cancel(id)
      } catch (err) {
        return fail(errText(err))
      }
      if (!res || res.running !== true) return ok("后台任务 " + id + " 已结束,无需取消")
      return ok("已请求取消后台任务 " + id)
    },
  )
}
