// team-helper:项目组的创建、只读信息、任务指派与团队共享记忆。
//
// 全部逻辑在 TS;宿主扩展调用走 ada:host.invoke,会话 id 由桥自动补。
// 身份由 RPC 会话绑定决定:模型只能看到/操作自己所在的项目组,不能伪造归属。

import { caps, invoke } from "ada:host"

const CREATE_TOOL = "team_create"
const INFO_TOOL = "team_info"
const ASSIGN_TOOL = "team_assign"
const TASKS_TOOL = "team_tasks"
const RESULT_TOOL = "team_result"
const CANCEL_TOOL = "team_cancel"
const RESOLVE_TOOL = "team_resolve"
const STOP_SESSION_TOOL = "team_stop_session"
const MEMORY_ADD = "team_memory_add"
const MEMORY_SEARCH = "team_memory_search"
const MEMORY_LIST = "team_memory_list"
const MEMORY_FORGET = "team_memory_forget"
const ITEM_ADD = "team_item_add"
const ITEM_LIST = "team_item_list"
const ITEM_UPDATE = "team_item_update"
const PROGRESS_TOOL = "team_progress"
const STEER_TOOL = "team_steer"

const EXTENSION = "team"

type Ctx = { log: (msg: string) => void; tool: (spec: any, handler: (args: any) => any) => void }
type Member = {
  botId?: number
  name?: string
  role?: string
  state?: string
  model?: string
  permission?: string
  workspace?: string
  sessions?: TeamSession[]
}
type TeamSession = {
  id?: number
  title?: string
  preview?: string
  taskId?: number
  taskStatus?: string
}
type TeamInfo = {
  id?: number
  name?: string
  description?: string
  workspace?: string
  leaderId?: number
  isolation?: string
  sharePlugins?: boolean
  self?: Member
  members?: Member[]
  memoryCount?: number
  memoryError?: string
  taskCounts?: Record<string, number>
  itemCounts?: Record<string, number>
}
type MemoryRecord = {
  id?: string
  text?: string
  tags?: string[]
  pinned?: boolean
  botName?: string
  taskId?: number
  updatedAt?: string
}
type MemoryList = { revision?: number; count?: number; records?: MemoryRecord[] }
type Task = {
  id?: number
  botId?: number
  title?: string
  status?: string
  result?: string
  error?: string
  sessionId?: number
  reuseSessionId?: number
  branchFromSessionId?: number
  elapsed?: number
  readOnly?: boolean
  writeSet?: string[]
  conflicts?: string[]
  itemId?: number
  steerCount?: number
  lastSteerAt?: string
}
type TaskList = { tasks?: Task[]; counts?: Record<string, number> }
type StopSessionResult = {
  botId?: number
  botName?: string
  sessionId?: number
  title?: string
  taskId?: number
  taskStatus?: string
}
type TaskResult = { taskId?: number; status?: string; text?: string; nextOffset?: number; done?: boolean }
type TeamItem = {
  id?: number
  kind?: string
  title?: string
  detail?: string
  status?: string
  priority?: string
  createdByName?: string
  taskIds?: number[]
}
type TeamItemList = { items?: TeamItem[]; counts?: Record<string, number> }
type TaskProgress = {
  taskId?: number
  title?: string
  botId?: number
  botName?: string
  status?: string
  elapsed?: number
  idleSeconds?: number
  progress?: string
  tools?: Array<{ name?: string; state?: string; detail?: string }>
  steerCount?: number
  lastSteerAt?: string
  watchCount?: number
  lastWatchAt?: string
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
function str(v: any): string {
  return typeof v === "string" ? v : ""
}
function clip(s: string, max: number): string {
  const chars = Array.from(s)
  return chars.length <= max ? s : chars.slice(0, max).join("") + "…"
}

function ensureExtension(): string | null {
  try {
    const c = caps() as any
    if (!c || !Array.isArray(c.extensions) || c.extensions.indexOf(EXTENSION) < 0) {
      return "宿主没有声明 team 扩展"
    }
    return null
  } catch (err) {
    return "RPC client 不可用: " + errText(err)
  }
}

function invokeError(prefix: string, err: any): any {
  const msg = errText(err)
  if (/缺少会话上下文|未声明|不支持扩展|不可用|未实现|Unimplemented|EUNIMPLEMENTED/i.test(msg)) {
    return denied(prefix + ": " + msg)
  }
  return failed(prefix + ": " + msg)
}

function withHelper(prefix: string, fn: () => any): any {
  const problem = ensureExtension()
  if (problem !== null) return denied(problem)
  try {
    return fn()
  } catch (err) {
    return invokeError(prefix, err)
  }
}

// isolationLabel 把隔离模式翻成给模型看的说明。worktree 还没实现:新组选不了,
// 但存量组里可能有,要让模型知道任务派不出去该怎么办。
function isolationLabel(raw: any): string {
  const v = String(raw || "copy")
  if (v === "copy") return "copy（项目副本：每个任务在副本里跑，结束后应用回基准目录）"
  if (v === "shared") return "shared（共享工作区：任务直接在成员进程里跑，改动当场生效）"
  if (v === "worktree") return "worktree（尚未实现，任务不会派发；请用户在项目组设置里改成 copy 或 shared）"
  return v
}

function infoText(info: TeamInfo): string {
  const name = info.name || "项目组"
  const lines: string[] = []
  lines.push("项目组：" + name)
  if (info.workspace) lines.push("基准工作区：" + info.workspace)
  const leader = (info.members || []).find((m) => m.botId === info.leaderId)
  lines.push("leader：" + (leader && leader.name ? leader.name : String(info.leaderId || "")))
  lines.push("隔离模式：" + isolationLabel(info.isolation) + "；共享插件：" + (info.sharePlugins ? "开启" : "关闭"))
  lines.push("成员：")
  lines.push("（team_assign 的 to 必须填下面每行开头的数字 botId，不能填名字）")
  for (const m of info.members || []) {
    let line = "- " + String(m.botId || "") + ". " + String(m.name || "")
    if (m.botId === info.leaderId) line += "（leader）"
    if (info.self && m.botId === info.self.botId) line += "（你）"
    if (m.state) line += " · " + m.state
    if (m.permission) line += " · 权限 " + m.permission
    lines.push(line)
    const sessions = m.sessions || []
    if (sessions.length > 0) {
      lines.push("  可复用会话（team_assign 传 reuseSessionId 接续，或 branchFromSessionId 分支复制上下文；省略则新开任务会话）：")
      for (const s of sessions) {
        let sl = "  - #" + String(s.id || "") + " " + String(s.title || "（未命名）")
        if (s.taskId) sl += "（历史任务 #" + String(s.taskId) + " " + String(s.taskStatus || "") + "）"
        const preview = clip(String(s.preview || "").replace(/\n/g, " ").trim(), 100)
        if (preview) sl += " · " + preview
        lines.push(sl)
      }
    }
  }
  lines.push("共享记忆：" + String(info.memoryCount || 0) + " 条")
  if (info.memoryError) lines.push("共享记忆读取失败：" + info.memoryError)
  const counts = info.taskCounts || {}
  const taskBits: string[] = []
  for (const key of ["running", "queued", "done", "failed", "canceled", "timeout"]) {
    if (counts[key]) taskBits.push(key + " " + String(counts[key]))
  }
  if (taskBits.length > 0) lines.push("任务：" + taskBits.join(" / "))
  const ic = info.itemCounts || {}
  lines.push("需求登记：" + String(ic.requirement || 0) + " 条 · 问题登记：" + String(ic.issue || 0) + " 条")
  return lines.join("\n")
}

function memoryLine(r: MemoryRecord): string {
  let line = "- "
  if (r.pinned) line += "[固定] "
  line += clip(String(r.text || "").replace(/\n/g, " "), 400)
  if (r.tags && r.tags.length > 0) line += " (" + r.tags.join(", ") + ")"
  if (r.id) line += " [id:" + r.id + "]"
  return line
}

function memoryText(info: MemoryList, query: string): string {
  const records = info.records || []
  if (records.length === 0) {
    return query ? "没有找到匹配的团队记忆。" : "团队记忆还是空的。"
  }
  const lines: string[] = []
  lines.push(query ? "团队记忆中匹配 " + JSON.stringify(query) + " 的记录：" : "团队共享记忆（最近 " + String(records.length) + " 条，共 " + String(info.count || records.length) + " 条）：")
  for (const r of records) lines.push(memoryLine(r))
  return lines.join("\n")
}

function taskLine(t: Task): string {
  let line = "- #" + String(t.id || "") + " " + String(t.title || "") + " · " + String(t.status || "")
  if (t.botId) line += " · bot " + String(t.botId)
  if (t.itemId) line += " · 登记项 #" + String(t.itemId)
  if (t.elapsed && t.elapsed > 0) line += " · " + Math.round(t.elapsed / 1e9) + "s"
  if (t.readOnly) line += " · 只读"
  if (t.steerCount) line += " · 已纠偏 " + String(t.steerCount) + " 次"
  if (t.error) line += " · " + t.error
  return line
}

// createdText 是 team_create 的返回:一眼能看到「我是谁、组在哪、还有什么成员」,
// 并给出下一步该用哪个工具。
function createdText(info: TeamInfo): string {
  const id = String(info.id || "")
  const lines: string[] = []
  lines.push("已创建项目组「" + String(info.name || "") + "」(#" + id + ")")
  if (info.description) lines.push("说明：" + info.description)
  lines.push("基准工作区：" + String(info.workspace || ""))
  lines.push("隔离方式：" + isolationLabel(info.isolation) + " · 共享插件：" + (info.sharePlugins ? "是" : "否"))
  const members = info.members || []
  if (members.length > 0) {
    const names: string[] = []
    for (const m of members) {
      names.push(String(m.name || "") + "(" + String(m.role || "") + ")")
    }
    lines.push("成员：" + names.join("、"))
  }
  if (info.self && info.self.botId) {
    lines.push("你是 leader（#" + String(info.self.botId) + "）；新机器人用 bot_add 建好后按 team_assign 分工。")
  }
  lines.push("下一步：先用 team_item_add 登记需求/问题，再用 team_assign（带 itemId）指派任务；team_memory_add 记长期约定。")
  return lines.join("\n")
}

function itemKindLabel(kind: any): string {
  return kind === "issue" ? "问题" : "需求"
}
function itemStatusLabel(status: any): string {
  if (status === "in_progress") return "处理中"
  if (status === "done") return "已完成"
  if (status === "closed") return "已关闭"
  return "待处理"
}
function itemPriorityLabel(priority: any): string {
  if (priority === "urgent") return "紧急"
  if (priority === "high") return "高"
  if (priority === "low") return "低"
  return "普通"
}
function itemLine(it: TeamItem): string {
  let line = "- #" + String(it.id || "") + " [" + itemKindLabel(it.kind) + "] " + String(it.title || "") +
    " · " + itemStatusLabel(it.status) + " · 优先级 " + itemPriorityLabel(it.priority)
  if (it.createdByName) line += " · 登记人 " + it.createdByName
  if (it.taskIds && it.taskIds.length > 0) line += " · 任务 " + it.taskIds.map((id: number) => "#" + String(id)).join(" ")
  const detail = clip(String(it.detail || "").replace(/\n/g, " "), 260)
  if (detail) line += "\n  " + detail
  return line
}

function invokeTask(args: any, timeoutSeconds: number): Task {
  const params: any = {
    to: typeof args?.to === "number" ? args.to : 0,
    title: str(args && args.title),
    brief: str(args && args.brief),
    // 默认异步：先返回任务 id，完成后宿主把结果送回 leader 会话。
    // 阻塞等待会占住 TS 运行时，让同一轮里的 bot_send 等工具无法执行。
    wait: args && typeof args.wait === "boolean" ? args.wait : false,
    key: str(args && args.key),
    readOnly: !!(args && args.readOnly),
    writeSet: Array.isArray(args && args.writeSet) ? args.writeSet.map((x: any) => String(x)) : [],
    itemId: Number(args && args.itemId) || 0,
  }
  const reuseSessionId = Number(args && args.reuseSessionId) || 0
  if (reuseSessionId > 0) params.reuseSessionId = reuseSessionId
  const branchFromSessionId = Number(args && args.branchFromSessionId) || 0
  if (branchFromSessionId > 0) params.branchFromSessionId = branchFromSessionId
  if (timeoutSeconds > 0) params.timeoutSeconds = timeoutSeconds
  const progress = "指派成员 #" + String(params.to) + "…"
  return invoke("team.assign", params, { progress }) as Task
}

function assignText(t: Task): string {
  const id = String(t.id || "")
  let text = "已指派任务 #" + id + " 给 bot " + String(t.botId || "") + "：" + String(t.title || "") + "\n"
  text += "状态：" + String(t.status || "")
  if (t.itemId) text += " · 登记项 #" + String(t.itemId)
  if (t.sessionId) text += " · 任务会话 #" + String(t.sessionId)
  if (t.branchFromSessionId) {
    text += " · 分支自会话 #" + String(t.branchFromSessionId)
    if (!t.sessionId && t.reuseSessionId) text += "（新分支 #" + String(t.reuseSessionId) + "）"
  } else if (t.reuseSessionId && !t.sessionId) {
    text += " · 复用已有会话 #" + String(t.reuseSessionId)
  }
  if (t.status === "done" && t.result) {
    text += "\n\n结果：\n" + clip(t.result, 6000)
  } else if (t.status === "failed" && t.error) {
    text += "\n\n失败：" + t.error
  } else if (t.status === "timeout") {
    text += "\n\n等待超时，成员可能仍在执行；用 team_tasks / team_result 查看。"
  } else {
    text += "\n\n任务已开始，完成后宿主会把结果送回你的会话；也可以 team_tasks / team_result 查看。"
  }
  return text
}

function itemListText(out: TeamItemList, kind: string, status: string, query: string): string {
  const items = out.items || []
  if (items.length === 0) {
    return query || kind || status ? "没有符合条件的需求/问题登记项。" : "项目组还没有需求/问题登记项；leader 分析后用 team_item_add 登记。"
  }
  const counts = out.counts || {}
  const lines: string[] = []
  lines.push("需求/问题登记（当前 " + String(items.length) + " 条；全部：需求 " +
    String(counts.requirement || 0) + " / 问题 " + String(counts.issue || 0) + "）：")
  for (const it of items) lines.push(itemLine(it))
  return lines.join("\n")
}

function taskProgressText(p: TaskProgress): string {
  const lines: string[] = []
  let head = "任务 #" + String(p.taskId || "") + "「" + String(p.title || "") + "」 · " + String(p.status || "")
  if (p.botName) head += " · 执行者 " + p.botName
  lines.push(head)
  if (p.elapsed && p.elapsed > 0) lines.push("已运行约 " + String(Math.round(p.elapsed / 1e9)) + " 秒")
  if (p.idleSeconds && p.idleSeconds >= 60) {
    lines.push("距最近活动 " + String(p.idleSeconds) + " 秒：长时间没有新进展时要留意是否卡住或跑偏。")
  }
  if (p.progress) {
    lines.push((p.status === "running" ? "最新正文（可能仍在生成，不代表完成）：\n" : "最终正文（以 team_result 为准）：\n") +
      clip(p.progress, 3000))
  } else if (p.status === "running") {
    lines.push("最新正文：尚无正文（可能还在准备或调用工具）。")
  }
  const tools = p.tools || []
  if (tools.length > 0) {
    lines.push("最近工具：")
    for (const t of tools) {
      let line = "- " + String(t.name || "工具")
      if (t.state) line += " [" + t.state + "]"
      if (t.detail) line += " " + clip(String(t.detail), 240)
      lines.push(line)
    }
  }
  if (p.steerCount) {
    lines.push("leader 已提示/警告 " + String(p.steerCount) + " 次" +
      (p.lastSteerAt ? "（最近 " + String(p.lastSteerAt) + "）" : ""))
  }
  if (p.watchCount) {
    lines.push("宿主后台监听已推送 " + String(p.watchCount) + " 次" +
      (p.lastWatchAt ? "（最近 " + String(p.lastWatchAt) + "）" : "") +
      "：说明任务此前出现过停滞/纠偏无效，先按提醒核对。")
  }
  if (p.status === "running") {
    lines.push("对照原任务说明与验收标准判断是否跑偏。确实偏离时立刻 team_steer(taskId=" +
      String(p.taskId || "") + ", level=\"hint\" 或 \"warning\", message=...) 注入纠正。")
  } else {
    lines.push("任务已结束：用 team_result 读取最终结果并完成验收。")
  }
  return lines.join("\n")
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: CREATE_TOOL,
      summary: "创建一个项目组并自任 leader;组目录不存在时会先建出来",
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", maxLength: 48, description: "项目组名字,不能与已有组重名" },
          workspace: {
            type: "string",
            description: "基准工作区:绝对路径;省略时沿用当前机器人自己的工作区",
          },
          description: { type: "string", maxLength: 200, description: "一句话说明这个组做什么" },
          isolation: {
            type: "string",
            enum: ["copy", "shared"],
            description:
              "任务隔离方式。copy(默认):每个任务在项目副本里跑,结束后按基线应用回基准目录;" +
              "shared:任务直接在成员进程里跑,改动当场生效、没有合并这一步",
          },
          createWorkspace: {
            type: "boolean",
            description: "目标目录不存在时是否自动创建(默认 false,目录不存在会报错)",
          },
        },
      },
    },
    (args: any) =>
      withHelper("创建项目组失败", () => {
        const name = str(args && args.name).trim()
        if (name === "") return failed("name 不能为空")
        const info = invoke("team.create", {
          name,
          workspace: str(args && args.workspace).trim(),
          description: str(args && args.description).trim(),
          isolation: str(args && args.isolation).trim(),
          createWorkspace: args && args.createWorkspace === true,
        }) as TeamInfo
        return ok(createdText(info))
      }),
  )

  ctx.tool(
    {
      name: INFO_TOOL,
      summary: "查看当前项目组：成员、leader、基准工作区、共享记忆与任务统计",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () =>
      withHelper("读取项目组失败", () => {
        const info = invoke("team.info", {}) as TeamInfo
        return ok(infoText(info))
      }),
  )

  ctx.tool(
    {
      name: ITEM_ADD,
      summary: "登记项目组的一条需求或问题；leader 分析后先登记，再用返回的 id 作为 team_assign 的 itemId 指派",
      input: {
        type: "object",
        required: ["kind", "title", "detail"],
        properties: {
          kind: { type: "string", enum: ["requirement", "issue"], description: "requirement=需求，issue=问题" },
          title: { type: "string", maxLength: 120, description: "一句话标题" },
          detail: {
            type: "string",
            maxLength: 8000,
            description: "登记说明：需求写背景、范围与验收标准；问题写现象、复现、期望与实际结果",
          },
          priority: {
            type: "string",
            enum: ["low", "normal", "high", "urgent"],
            description: "优先级，默认 normal",
          },
        },
      },
    },
    (args: any) =>
      withHelper("登记需求/问题失败", () => {
        const kind = str(args && args.kind).trim()
        const title = str(args && args.title).trim()
        const detail = str(args && args.detail).trim()
        if (kind !== "requirement" && kind !== "issue") return failed("kind 只能是 requirement（需求）或 issue（问题）")
        if (title === "") return failed("title 不能为空")
        if (detail === "") return failed("detail 不能为空：请写清范围与验收标准，或复现与期望结果")
        const it = invoke("team.item.add", {
          kind,
          title,
          detail,
          priority: str(args && args.priority).trim(),
        }) as TeamItem
        const id = String(it.id || "")
        return ok("已登记" + itemKindLabel(it.kind || kind) + " #" + id + "：" + String(it.title || title) +
          "\n状态：" + itemStatusLabel(it.status) + " · 优先级：" + itemPriorityLabel(it.priority) +
          "\n下一步：用 team_assign 指派任务时带上 itemId=" + id + "；完成后用 team_item_update 更新状态。")
      }),
  )

  ctx.tool(
    {
      name: ITEM_LIST,
      summary: "查看项目组的需求/问题登记簿；可按类型、状态与关键词过滤",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          kind: { type: "string", enum: ["requirement", "issue"], description: "只列需求或只列问题" },
          status: {
            type: "string",
            enum: ["open", "in_progress", "done", "closed"],
            description: "只列这个状态",
          },
          query: { type: "string", description: "在标题/说明/登记人里搜关键词" },
          limit: { type: "integer", minimum: 1, maximum: 200, description: "最多返回多少条，默认 100" },
        },
      },
    },
    (args: any) =>
      withHelper("读取需求/问题登记失败", () => {
        const kind = str(args && args.kind).trim()
        const status = str(args && args.status).trim()
        const query = str(args && args.query).trim()
        const out = invoke("team.item.list", {
          kind,
          status,
          query,
          limit: Number(args && args.limit) || 100,
        }) as TeamItemList
        return ok(itemListText(out, kind, status, query))
      }),
  )

  ctx.tool(
    {
      name: ITEM_UPDATE,
      summary: "更新需求/问题的状态、优先级、标题或说明（例如开始处理/完成/关闭）",
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "integer", minimum: 1, description: "team_item_add 返回的登记项 id" },
          title: { type: "string", maxLength: 120, description: "新标题（可选）" },
          detail: { type: "string", maxLength: 8000, description: "新的说明（可选）" },
          status: {
            type: "string",
            enum: ["open", "in_progress", "done", "closed"],
            description: "open=待处理，in_progress=处理中，done=已完成，closed=已关闭/不做",
          },
          priority: { type: "string", enum: ["low", "normal", "high", "urgent"], description: "新优先级（可选）" },
        },
      },
    },
    (args: any) =>
      withHelper("更新需求/问题登记失败", () => {
        const id = Number(args && args.id) || 0
        if (id <= 0) return failed("id 不能为空")
        const patch: any = { itemId: id }
        let fields = 0
        for (const key of ["title", "detail", "status", "priority"]) {
          const value = str(args && args[key]).trim()
          if (value !== "") {
            patch[key] = value
            fields++
          }
        }
        if (fields === 0) return failed("至少提供 title/detail/status/priority 之一")
        const it = invoke("team.item.update", patch) as TeamItem
        return ok("已更新" + itemKindLabel(it.kind) + " #" + String(it.id || id) + "：" + String(it.title || "") +
          "\n状态：" + itemStatusLabel(it.status) + " · 优先级：" + itemPriorityLabel(it.priority))
      }),
  )

  ctx.tool(
    {
      name: ASSIGN_TOOL,
      summary: "按已登记的 itemId 把一件可独立完成的工作指派给项目组成员；同一机器人可用不同会话并行多个任务；默认立即返回，完成后结果回到 leader 会话",
      timeoutMs: 25 * 60 * 1000,
      input: {
        type: "object",
      required: ["itemId", "to", "title", "brief"],
      properties: {
        itemId: { type: "integer", minimum: 1, description: "已登记的需求/问题 id（先用 team_item_add 登记）" },
        to: {
          type: "integer",
          minimum: 1,
          description: "目标成员的数字 botId（从 team_info 的成员列表读取）；只能指派给其他成员，不能使用名字",
        },
          title: { type: "string", maxLength: 80, description: "任务标题" },
          brief: { type: "string", maxLength: 8000, description: "任务说明：目标、范围、验收方式" },
          wait: {
            type: "boolean",
            description: "默认 false：立即返回，完成后宿主通知 leader。true 会阻塞本工具（并行工具会被卡住），只在确实需要同步结果时用",
          },
          timeoutSeconds: { type: "integer", minimum: 1, maximum: 1500, description: "等待上限，默认 600 秒" },
          key: { type: "string", description: "幂等键；同 key 重试返回已有任务" },
          writeSet: { type: "array", items: { type: "string" }, description: "预计改动的路径（可选，用于调度/提示）" },
          readOnly: { type: "boolean", description: "只读任务：不允许修改文件" },
          reuseSessionId: {
            type: "integer",
            minimum: 1,
            description: "复用目标成员已有会话的 id（从 team_info 的「可复用会话」选）；适合有连续上下文的跟进/接续任务。不填则新开任务会话；独立任务不要复用",
          },
          branchFromSessionId: {
            type: "integer",
            minimum: 1,
            description: "从目标成员的已有会话分支一条新会话来跑这个任务：复制来源历史保留已分析的上下文，来源会话不动、可再次分支；不能与 reuseSessionId 同时填。同机器人多任务时用它给每个任务各自的分支会话",
          },
        },
      },
    },
    (args: any) =>
      withHelper("指派任务失败", () => {
        const to = typeof args?.to === "number" ? args.to : 0
        const itemId = Number(args && args.itemId) || 0
        const title = str(args && args.title).trim()
        const brief = str(args && args.brief).trim()
        if (!Number.isInteger(to) || to <= 0) {
          return failed("to 必须是 team_info 中的成员数字 botId（正整数）；不接受名字")
        }
        if (itemId <= 0) return failed("itemId 不能为空：先用 team_item_add 登记需求或问题，再用登记项 id 指派任务")
        if (title === "") return failed("title 不能为空")
        if (brief === "") return failed("brief 不能为空")
        if ((Number(args && args.reuseSessionId) || 0) > 0 && (Number(args && args.branchFromSessionId) || 0) > 0) {
          return failed("reuseSessionId 和 branchFromSessionId 只能选一个：接续原会话，或从原会话分支新开会话")
        }
        const timeout = Number(args && args.timeoutSeconds) || 0
        return ok(assignText(invokeTask(args, timeout)))
      }),
  )

  ctx.tool(
    {
      name: TASKS_TOOL,
      summary: "列出项目组任务；可按状态/成员过滤",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          status: {
            type: "string",
            enum: ["queued", "running", "done", "failed", "canceled", "timeout"],
            description: "只列这个状态",
          },
          bot: { type: "string", description: "只列这个成员的任务（id 或名字）" },
          limit: { type: "integer", minimum: 1, maximum: 100, description: "最多返回多少条，默认 50" },
        },
      },
    },
    (args: any) =>
      withHelper("读取任务失败", () => {
        const out = invoke("team.tasks", {
          status: str(args && args.status),
          bot: str(args && args.bot),
          limit: Number(args && args.limit) || 50,
        }) as TaskList
        const tasks = out.tasks || []
        if (tasks.length === 0) return ok("没有符合条件的项目组任务。")
        const lines: string[] = ["项目组任务："]
        for (const t of tasks) lines.push(taskLine(t))
        const counts = out.counts || {}
        const bits: string[] = []
        for (const key of Object.keys(counts)) bits.push(key + " " + String(counts[key]))
        if (bits.length > 0) lines.push("统计：" + bits.join(" / "))
        if (tasks.some((t: Task) => t.status === "running")) {
          lines.push("运行中的任务用 team_progress 看最新正文/工具；发现跑偏立刻 team_steer 注入提示或警告。")
        }
        return ok(lines.join("\n"))
      }),
  )

  ctx.tool(
    {
      name: PROGRESS_TOOL,
      summary: "查看运行中任务的最新执行片段、最近工具与空闲时长，用来判断是否跑偏/卡住（只读）",
      readOnly: true,
      timeoutMs: 30_000,
      input: {
        type: "object",
        required: ["taskId"],
        properties: { taskId: { type: "integer", minimum: 1, description: "任务 id（team_tasks 里看到的编号）" } },
      },
    },
    (args: any) =>
      withHelper("读取任务进度失败", () => {
        const id = Number(args && args.taskId) || 0
        if (id <= 0) return failed("taskId 不能为空")
        const out = invoke("team.progress", { taskId: id }) as TaskProgress
        return ok(taskProgressText(out))
      }),
  )

  ctx.tool(
    {
      name: STEER_TOOL,
      summary: "leader 向运行中的任务注入提示或警告，让它立即纠正偏离；走上下文注入，不新开任务",
      input: {
        type: "object",
        required: ["taskId", "message"],
        properties: {
          taskId: { type: "integer", minimum: 1, description: "运行中的任务 id" },
          level: {
            type: "string",
            enum: ["hint", "warning"],
            description: "hint=提示；warning=正式警告（要求立即停止偏离并纠正）",
          },
          message: {
            type: "string",
            maxLength: 2000,
            description: "具体指出偏离了什么、必须恢复的边界/验收标准、下一步要求",
          },
        },
      },
    },
    (args: any) =>
      withHelper("注入任务提示失败", () => {
        const id = Number(args && args.taskId) || 0
        if (id <= 0) return failed("taskId 不能为空")
        const level = str(args && args.level).trim() || "hint"
        if (level !== "hint" && level !== "warning") return failed("level 只能是 hint 或 warning")
        const message = str(args && args.message).trim()
        if (message === "") return failed("message 不能为空：请写清偏离事实和必须纠正的边界")
        const out = invoke("team.steer", { taskId: id, level, message }) as any
        const label = out && out.level === "warning" ? "警告" : "提示"
        return ok("已向任务 #" + String(id) + " 注入 leader " + label +
          "（任务下一次模型步骤会看到）。\n用 team_progress 确认是否纠正；仍偏离可再次 team_steer，必要时 team_cancel。")
      }),
  )

  ctx.tool(
    {
      name: RESULT_TOOL,
      summary: "读取任务结果（可分段读取）",
      readOnly: true,
      input: {
        type: "object",
        required: ["taskId"],
        properties: {
          taskId: { type: "integer", description: "任务 id" },
          offset: { type: "integer", minimum: 0, description: "从第几个字符开始，默认 0" },
          maxChars: { type: "integer", minimum: 1, maximum: 16000, description: "本次最多读多少字符，默认 6000" },
        },
      },
    },
    (args: any) =>
      withHelper("读取任务结果失败", () => {
        const id = Number(args && args.taskId) || 0
        if (id <= 0) return failed("taskId 不能为空")
        const out = invoke("team.result", {
          taskId: id,
          offset: Number(args && args.offset) || 0,
          maxChars: Number(args && args.maxChars) || 6000,
        }) as TaskResult
        let text = "任务 #" + String(id) + " · " + String(out.status || "") + "\n"
        text += out.text || "(空结果)"
        if (!out.done && out.nextOffset) text += "\n\n还有更多内容；下次用 offset=" + String(out.nextOffset)
        return ok(text)
      }),
  )

  ctx.tool(
    {
      name: CANCEL_TOOL,
      summary: "取消一个任务（leader 或任务执行者）",
      input: {
        type: "object",
        required: ["taskId"],
        properties: { taskId: { type: "integer", description: "任务 id" } },
      },
    },
    (args: any) =>
      withHelper("取消任务失败", () => {
        const id = Number(args && args.taskId) || 0
        if (id <= 0) return failed("taskId 不能为空")
        const out = invoke("team.cancel", { taskId: id }) as Task
        return ok("已取消任务 #" + String(out.id || id) + "（" + String(out.status || "") + "）")
      }),
  )

  ctx.tool(
    {
      name: RESOLVE_TOOL,
      summary: "逐文件裁决任务副本的冲突/写集外文件：copy 取副本写回基准工作区（绕过写集）、source 取源丢弃副本改动、skip 暂不处理",
      input: {
        type: "object",
        required: ["taskId", "decisions"],
        properties: {
          taskId: { type: "integer", minimum: 1, description: "已结束且有冲突/写集外文件的任务 id" },
          decisions: {
            type: "object",
            description: "路径 -> copy/source/skip；路径必须是任务当前冲突/写集外清单里的，整批先校验再执行",
            additionalProperties: { type: "string", enum: ["copy", "source", "skip"] },
          },
        },
      },
    },
    (args: any) =>
      withHelper("逐文件裁决失败", () => {
        const id = Number(args && args.taskId) || 0
        if (id <= 0) return failed("taskId 不能为空")
        const decisions = args && args.decisions
        if (!decisions || typeof decisions !== "object" || Object.keys(decisions).length === 0) {
          return failed("decisions 不能为空：路径 -> copy/source/skip")
        }
        const out = invoke("team.resolve", { taskId: id, decisions }) as any
        const r = out && out.result ? out.result : out
        const lines = ["任务 #" + String(id) + " 裁决后状态：" + String(r.mergeStatus || "")]
        if (out && out.error) lines.push("部分文件失败：" + String(out.error))
        if (r.conflicts && r.conflicts.length) lines.push("剩余冲突：" + r.conflicts.join(", "))
        if (r.outOfScope && r.outOfScope.length) lines.push("剩余写集外：" + r.outOfScope.join(", "))
        if (!lines[1]) lines.push("冲突与写集外已全部裁决。")
        return ok(lines.join("\n"))
      }),
  )

  ctx.tool(
    {
      name: STOP_SESSION_TOOL,
      summary: "leader 立即停止一个成员机器人当前正在生成的会话（保留上下文，终止当前回合；若正在执行团队任务，任务同时按取消收尾）",
      input: {
        type: "object",
        required: ["botId"],
        properties: {
          botId: {
            type: "integer",
            minimum: 1,
            description: "目标成员的数字 botId（从 team_info 的成员列表读取）；只能停其他成员，不能填名字",
          },
          targetSessionId: {
            type: "integer",
            minimum: 1,
            description: "可选：要停止的成员会话 id；省略时停该成员最近更新的、正在生成的会话",
          },
          reason: {
            type: "string",
            maxLength: 500,
            description: "可选：为什么停止；写入任务取消原因并随通知回传",
          },
        },
      },
    },
    (args: any) =>
      withHelper("停止成员会话失败", () => {
        const botId = typeof args?.botId === "number" ? args.botId : 0
        if (!Number.isInteger(botId) || botId <= 0) {
          return failed("botId 必须是 team_info 中的成员数字 botId（正整数）；不接受名字")
        }
        const params: any = { botId }
        const rawSession = args?.targetSessionId
        if (rawSession !== undefined && rawSession !== null) {
          if (typeof rawSession !== "number" || !Number.isInteger(rawSession) || rawSession <= 0) {
            return failed("targetSessionId 必须是正整数")
          }
          params.targetSessionId = rawSession
        }
        const reason = str(args?.reason).trim()
        if (reason !== "") params.reason = reason
        const out = invoke("team.stopSession", params) as StopSessionResult
        const who = out.botName || ("bot " + String(out.botId || botId))
        let text = "已停止 " + who + " 的会话 #" + String(out.sessionId || params.targetSessionId || "") +
          (out.title ? "「" + out.title + "」" : "") + "：当前回合已终止。"
        if (out.taskId) {
          text += "\n关联任务 #" + String(out.taskId) + " 已按取消收尾；用 team_tasks / team_progress 确认后续。"
        }
        return ok(text)
      }),
  )

  ctx.tool(
    {
      name: MEMORY_ADD,
      summary: "写一条团队共享记忆（所有成员可见）；个人偏好请用 memory_write",
      input: {
        type: "object",
        required: ["text"],
        properties: {
          text: { type: "string", maxLength: 2000, description: "要记住的内容" },
          tags: { type: "array", maxItems: 8, items: { type: "string" }, description: "可选标签" },
          pinned: { type: "boolean", description: "固定记录：摘要优先、不会被淘汰" },
          key: { type: "string", description: "幂等键；同 key 重复写入返回已有记录" },
        },
      },
    },
    (args: any) =>
      withHelper("写团队记忆失败", () => {
        const text = str(args && args.text)
        if (text.trim() === "") return failed("text 不能为空")
        const rec = invoke("team.memory.add", {
          text,
          tags: Array.isArray(args && args.tags) ? args.tags.map((x: any) => String(x)) : [],
          pinned: !!(args && args.pinned),
          key: str(args && args.key),
        }) as MemoryRecord
        return ok("已写入团队记忆：" + String(rec.id || "") + "\n" + memoryLine(rec))
      }),
  )

  ctx.tool(
    {
      name: MEMORY_SEARCH,
      summary: "搜索团队共享记忆（大小写不敏感的正文/标签子串）",
      readOnly: true,
      input: {
        type: "object",
        required: ["query"],
        properties: {
          query: { type: "string", description: "搜索词" },
          limit: { type: "integer", minimum: 1, maximum: 100, description: "最多返回多少条，默认 20" },
        },
      },
    },
    (args: any) =>
      withHelper("搜索团队记忆失败", () => {
        const query = str(args && args.query).trim()
        if (query === "") return failed("query 不能为空")
        const info = invoke("team.memory.search", {
          query,
          limit: Number(args && args.limit) || 20,
        }) as MemoryList
        return ok(memoryText(info, query))
      }),
  )

  ctx.tool(
    {
      name: MEMORY_LIST,
      summary: "列出团队共享记忆（固定/最近优先）",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          limit: { type: "integer", minimum: 1, maximum: 100, description: "最多返回多少条，默认 20" },
        },
      },
    },
    (args: any) =>
      withHelper("读取团队记忆失败", () => {
        const info = invoke("team.memory.list", { limit: Number(args && args.limit) || 20 }) as MemoryList
        return ok(memoryText(info, ""))
      }),
  )

  ctx.tool(
    {
      name: MEMORY_FORGET,
      summary: "删除一条团队记忆（作者本人或 leader）",
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "string", description: "记录 id，例如 m-12" },
        },
      },
    },
    (args: any) =>
      withHelper("删除团队记忆失败", () => {
        const id = str(args && args.id).trim()
        if (id === "") return failed("id 不能为空")
        invoke("team.memory.forget", { id })
        return ok("已删除团队记忆 " + id)
      }),
  )
}
