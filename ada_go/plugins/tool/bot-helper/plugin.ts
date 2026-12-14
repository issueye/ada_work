// bot-helper:把桌面宿主(ada_chat)的机器人操作暴露给模型。
//
// 它只消费 RPC client 声明的 bot 扩展;没有连接、没有声明扩展或宿主不支持时
// 直接拒绝,不回退到文件/日志等旁路。发送方由 RPC 会话绑定决定,模型只能选
// 目标,不能伪造「我是谁」。
//
// 工具逻辑全部在 TS;宿主扩展调用走 ada:host.invoke,会话 id 由桥自动补。

import { caps, invoke } from "ada:host"

const LIST_TOOL = "bot_list"
const SEND_TOOL = "bot_send"
const READ_TOOL = "bot_read"
const SEARCH_TOOL = "context_find"
const ADD_TOOL = "bot_add"
const UPDATE_TOOL = "bot_update"
const WAKE_TOOL = "bot_wake"
const GUIDE_TOOL = "bot_guide"
const TEMPLATE_TOOL = "bot_template_list"

const EXTENSION = "bot"
// MAX_SEND_RUNES 与宿主 app.MaxBotMessageRunes 同一口径:早先都是 8000,
// 把「转发一份资料汇总」这种正常用法挡在门外(界面上表现为回复被截断)。
// 它是防护,不是语体约束:要挡的是整文件灌入,不是 3 万字的情报。
const MAX_SEND_RUNES = 64 << 10
const MAX_WAKE_RUNES = 4000
const MAX_READ_RUNES = 32000
const MAX_MESSAGE_RUNES = 1500

type Ctx = { log: (msg: string) => void; tool: (spec: any, handler: (args: any) => any) => void }

type Bot = {
  id?: number
  name?: string
  description?: string
  workspace?: string
  permission?: string
  model?: string
  thinking?: string
  state?: string
  self?: boolean
  team?: string
  template?: string
  waitingFor?: string[]
}

// Template 是 bot_template_list 看到的模板摘要(不含提示词正文)。
type Template = {
  key?: string
  name?: string
  description?: string
  permission?: string
  model?: string
}
type SendResult = { to?: Bot; sessionId?: number; queued?: boolean; waiting?: boolean }
type WakeResult = { to?: Bot; sessionId?: number; queued?: boolean }
type ReadResult = {
  to?: Bot
  sessionId?: number
  messages?: { role?: string; text?: string; streaming?: boolean }[]
}
type AddResult = { bot?: Bot }
type UpdateResult = { bot?: Bot }
type ContextHit = {
  botId?: number
  botName?: string
  sessionId?: number
  sessionTitle?: string
  messageId?: number
  role?: string
  kind?: string
  at?: string
  snippet?: string
  teamId?: number
  taskId?: number
}
type ContextResult = {
  query?: string
  total?: number
  scanned?: number
  truncated?: boolean
  hits?: ContextHit[]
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
function clip(s: string, max: number): string {
  const chars = Array.from(s)
  if (chars.length <= max) return s
  return chars.slice(0, max).join("") + "\n(内容已截断)"
}
function str(v: any): string {
  return typeof v === "string" ? v : ""
}
function has(v: any): boolean {
  return typeof v === "string"
}
function permissionLabel(p: string): string {
  switch (p) {
    case "read-only":
      return "仅可查看"
    case "danger-full-access":
      return "完全权限"
    case "workspace-write":
      return "工作区修改"
    default:
      return p
  }
}

// ensureExtension 返回 null 表示可用;否则返回给模型的拒绝原因。
function ensureExtension(): string | null {
  try {
    const c = caps() as any
    if (!c || !Array.isArray(c.extensions) || c.extensions.indexOf(EXTENSION) < 0) {
      return "宿主没有声明 bot 扩展"
    }
    return null
  } catch (err) {
    return "RPC client 不可用: " + errText(err)
  }
}

// invokeError 把「宿主未实现/未声明」映射成 denied,其余失败映射成 error。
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

// BOT_GUIDE 是给模型读的「机器人是什么」。
//
// 它以前不存在,于是模型对机器人的理解全靠工具 summary 拼凑:不知道权限档位的
// 后果、不知道同名会冲突、不知道建之前该先看模板。这里一次讲清,并把
// **「先查模板再建」写成流程的第一步**——那是用户明确要求的顺序。
const BOT_GUIDE = [
  "机器人 = 桌面宿主里一个独立的 agent 进程,有自己的工作区、权限、模型与提示词。",
  "",
  "【字段】",
  "- name:名字,必须与已有机器人不重名(bot_send/bot_read 靠它寻址)。",
  "- instruction:系统提示词,决定它怎么做事。这是机器人之间最大的差别。",
  "- description:一句话说明它擅长什么,给人看,也方便挑目标。",
  "- permission:read-only / workspace-write / danger-full-access。" +
    "read-only 只能读;workspace-write 能改工作区与 /tmp;danger-full-access 不限。" +
    "**新建的机器人权限不能高于你自己**,这是硬门禁。",
  "- workspace:进程工作目录。不填就沿用你的目录;必须是绝对路径。",
  "- model / thinking:可覆盖模型与思考等级,不填跟随全局。",
  "- team:项目组名字。填了就在组里建,工作目录变成组的基准工作区(不能再指定 workspace);只有你是该组的 leader 才行。",
  "",
  "【新建流程(按顺序做)】",
  "1. 先调 bot_template_list,看有没有现成模板。",
  "2. 有合适的 → bot_add 用 template=<key>,只补 name(和需要覆盖的字段)。" +
    "模板已经带了 instruction/权限/模型,不要重复抄一遍,也不要凭记忆改写提示词。",
  "3. 没有模板 → bot_add 自己填 name/instruction/permission 等。",
  "4. 建完可以用 bot_send 给它派活;await=true 时它完成后会唤醒你。",
  "",
  "【模板】",
  "- 模板是宿主里保存的机器人资料(key + 名字 + 提示词 + 权限 + 模型),不含工作区与路径。",
  "- 用户可以在桌面端把某个机器人「存为模板」;模型侧只读:bot_template_list 查、bot_add 用。",
  "- template 只是**默认值**:同一次调用里显式给的字段优先。",
  "- 模板 key 不存在时 bot_add 会报错并列出可用 key,不会悄悄建一个空机器人。",
  "",
  "【常见错误】",
  "- 用重名新建 → 报「已有同名机器人」,换名字。",
  "- 想给比你自己更高的权限 → 报「不能高于发起方」。",
  "- 团队里又指定 workspace → 报「工作目录固定为项目组基准工作区」。",
  "- 把别人的提示词凭印象重写 → 别这么做,有模板就用模板。",
].join("\n")

function listText(bots: Bot[]): string {
  if (bots.length === 0) return "桌面宿主里还没有机器人。"
  const lines: string[] = ["桌面宿主里的机器人:"]
  for (const bot of bots) {
    let line = "- " + String(bot.id) + ". " + String(bot.name || "")
    if (bot.self) line += "(当前)"
    line += " — "
    if (bot.description) line += bot.description + ", "
    line += "状态: " + (bot.state || "")
    if (bot.model) line += ", 模型: " + bot.model
    if (bot.thinking) line += ", 思考: " + bot.thinking
    if (bot.permission) line += ", 权限: " + permissionLabel(bot.permission)
    if (bot.waitingFor && bot.waitingFor.length > 0) {
      line += ", 等待唤醒: " + bot.waitingFor.join("、")
    }
    if (bot.workspace) line += ", 工作目录: " + bot.workspace
    lines.push(line)
  }
  return lines.join("\n")
}

function readText(out: ReadResult): string {
  const name = (out.to && out.to.name) || "目标机器人"
  const messages = out.messages || []
  if (!out.sessionId || messages.length === 0) {
    return name + " 还没有可读取的消息。"
  }
  const lines: string[] = [
    name + " 的会话 #" + String(out.sessionId) + " 最近 " + String(messages.length) + " 条消息:",
  ]
  for (const m of messages) {
    const role = m.role === "assistant" ? name : "用户"
    let text = clip(String(m.text || "").trim(), MAX_MESSAGE_RUNES)
    if (text === "") text = "(无文本)"
    let line = "[" + role + "] " + text
    if (m.streaming) line += "(生成中)"
    lines.push(line)
  }
  return clip(lines.join("\n"), MAX_READ_RUNES)
}

function sendText(out: SendResult): string {
  const name = (out.to && out.to.name) || "目标机器人"
  const sid = Number(out.sessionId || 0)
  if (out.waiting) {
    return "已发送给 " + name + "(会话 #" + String(sid) + "),并登记等待唤醒;它完成这一轮后,结果会送回你的会话并开始一轮。"
  }
  if (out.queued) {
    return "已排入 " + name + " 的会话队列(会话 #" + String(sid) + "),等它当前这一轮结束后发送。"
  }
  return "已发送给 " + name + "(会话 #" + String(sid) + ")。"
}

function addText(bot: Bot): string {
  let desc = "已添加机器人 " + String(bot.name || "") + "(#" + String(bot.id || 0) + "):"
  // 进组时工作目录由项目组基准决定,先说组名,免得调用方以为自定义目录生效了。
  if (bot.team) desc += "项目组 " + bot.team + ", "
  if (bot.template) desc += "模板 " + bot.template + ", "
  desc += "工作目录 " + String(bot.workspace || "")
  if (bot.permission) desc += ", 权限 " + permissionLabel(bot.permission)
  if (bot.state) desc += ", 状态 " + bot.state
  return desc + "。"
}

function updateText(bot: Bot, changed: string[]): string {
  let desc = "已更新机器人 " + String(bot.name || "") + "(#" + String(bot.id || 0) + ")(" + changed.join("、") + ")"
  if (bot.permission) desc += ", 权限 " + permissionLabel(bot.permission)
  if (bot.workspace) desc += ", 工作目录 " + bot.workspace
  if (bot.state) desc += ", 状态 " + bot.state
  return desc + "。"
}

function kindLabel(h: ContextHit): string {
  const kind = String(h.kind || "text")
  if (kind === "reasoning") return "思考"
  if (kind === "tool") return "工具"
  if (kind === "context") return "上下文注入"
  return String(h.role || "") === "assistant" ? "助手" : "用户"
}

function contextText(out: ContextResult): string {
  const query = String(out.query || "")
  const hits = out.hits || []
  if (hits.length === 0) {
    return query === "" ? "这个角色下没有内容。" : "没有找到包含 " + JSON.stringify(query) + " 的会话消息。"
  }
  const total = Number(out.total || hits.length)
  const head = query === ""
    ? "按角色列出 " + String(total) + " 条，按时间倒序显示 " + String(hits.length) + " 条："
    : "「" + query + "」命中 " + String(total) + " 条，按时间倒序显示 " + String(hits.length) + " 条："
  const lines: string[] = [head]
  for (const h of hits) {
    const who = String(h.botName || "") + " · " + kindLabel(h)
    let where = "会话 #" + String(h.sessionId || "")
    if (h.sessionTitle) where += " " + JSON.stringify(clip(String(h.sessionTitle), 40))
    if (h.taskId) where += " · 任务 #" + String(h.taskId)
    if (h.teamId && !h.taskId) where += " · 项目组 #" + String(h.teamId)
    lines.push("- " + who + " @ " + where)
    lines.push("  " + String(h.snippet || ""))
  }
  if (out.truncated) {
    lines.push("（结果已截断；可用 to / targetSessionId / role / limit 收窄范围）")
  }
  return clip(lines.join("\n"), MAX_READ_RUNES)
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: GUIDE_TOOL,
      summary: "机器人是什么、有哪些字段、怎么新建/委派;新建前必读(含模板用法)",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => ok(BOT_GUIDE),
  )

  ctx.tool(
    {
      name: TEMPLATE_TOOL,
      summary: "列出现成的机器人模板(key/名字/说明);bot_add 前先查,有合适的就用 template=key 创建",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () =>
      withHelper("列出机器人模板失败", () => {
        const out = invoke("bot.templates", {}) as { templates?: Template[] }
        const list = out.templates || []
        if (list.length === 0) {
          return ok("当前没有机器人模板。直接 bot_add 逐个填字段即可;" +
            "用户可以在桌面端把某个机器人「存为模板」,之后这里就能选。")
        }
        const lines = ["可用机器人模板(用 bot_add 的 template=key 创建):"]
        for (const t of list) {
          let line = "- " + String(t.key || "") + " · " + String(t.name || "")
          if (t.description) line += " —— " + t.description
          const meta: string[] = []
          if (t.permission) meta.push("权限 " + permissionLabel(String(t.permission)))
          if (t.model) meta.push("模型 " + t.model)
          if (meta.length > 0) line += "(" + meta.join(", ") + ")"
          lines.push(line)
        }
        return ok(lines.join("\n"))
      }),
  )

  ctx.tool(
    {
      name: LIST_TOOL,
      summary: "列出桌面宿主里的机器人:id、名字、工作目录与运行状态",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () =>
      withHelper("列出机器人失败", () => {
        const out = invoke("bot.list", {}) as { bots?: Bot[] }
        return ok(listText(out.bots || []))
      }),
  )

  ctx.tool(
    {
      name: SEND_TOOL,
      summary: "以当前机器人的身份给另一个机器人发一条消息(不等待回复);await=true 时对方完成后唤醒你",
      input: {
        type: "object",
        required: ["to", "text"],
        properties: {
          to: { type: "string", description: "目标机器人 id 或唯一名字;先 bot_list 查询" },
          text: { type: "string", maxLength: MAX_SEND_RUNES, description: "消息正文" },
          newSession: { type: "boolean", description: "true 时新建一条会话,不复用目标机器人最近的会话" },
          await: {
            type: "boolean",
            description:
              "true 时登记「等待唤醒」:目标这一轮完成后,宿主把结果送回你的会话并开始一轮;" +
              "你的这一轮可以先结束。默认 false(纯异步,之后可 bot_read 查看回复)",
          },
          note: { type: "string", description: "等待说明,写进登记与提醒里,便于知道在等什么" },
        },
      },
    },
    (args: any) =>
      withHelper("发送失败", () => {
        const to = str(args && args.to).trim()
        const text = str(args && args.text)
        if (to === "") return failed("to 不能为空")
        if (text.trim() === "") return failed("text 不能为空")
        const out = invoke("bot.send", {
          to,
          text,
          newSession: !!(args && args.newSession),
          await: !!(args && args.await),
          note: str(args && args.note),
        }) as SendResult
        return ok(sendText(out))
      }),
  )

  ctx.tool(
    {
      name: READ_TOOL,
      summary: "读取另一个机器人最近一条会话的末尾消息(用于查看回复)",
      readOnly: true,
      input: {
        type: "object",
        required: ["to"],
        properties: {
          to: { type: "string", description: "目标机器人 id 或唯一名字;先 bot_list 查询" },
          targetSessionId: {
            type: "integer",
            description: "要读取的会话 id,通常用 bot_send 返回的 sessionId;不传则读最近一条会话",
          },
          limit: { type: "integer", minimum: 1, maximum: 50, description: "最多读取多少条,默认 10" },
        },
      },
    },
    (args: any) =>
      withHelper("读取消息失败", () => {
        const to = str(args && args.to).trim()
        if (to === "") return failed("to 不能为空")
        const out = invoke("bot.read", {
          to,
          targetSessionId: Number(args && args.targetSessionId) || 0,
          limit: Number(args && args.limit) || 0,
        }) as ReadResult
        return ok(readText(out))
      }),
  )

  ctx.tool(
    {
      name: SEARCH_TOOL,
      summary: "在桌面宿主的会话历史里检索:可按角色(user/assistant/reasoning/tool/context)只看某一类内容",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          query: { type: "string", maxLength: 200, description: "检索词;大小写不敏感的子串匹配。只给 role 时列出该角色全部内容" },
          to: { type: "string", description: "只搜这个机器人(id 或唯一名字);不传搜全部机器人" },
          targetSessionId: { type: "integer", description: "只搜这一条会话 id;不传搜该机器人所有会话" },
          role: {
            type: "string",
            enum: ["user", "assistant", "reasoning", "tool", "context", "all"],
            description: "只检索这个角色下的内容:user=用户发送的全部内容、assistant=助手正文、reasoning=思考、tool=工具调用/结果、context=上下文注入、all=全部",
          },
          limit: { type: "integer", minimum: 1, maximum: 50, description: "最多返回多少条,默认 20" },
          includeArchived: { type: "boolean", description: "连归档会话一起搜,默认 false" },
        },
      },
    },
    (args: any) =>
      withHelper("检索上下文失败", () => {
        const query = str(args && args.query).trim()
        const role = str(args && args.role).trim()
        if (query === "" && role === "") return failed("query 与 role 至少给一个")
        const out = invoke("bot.search", {
          query,
          to: str(args && args.to).trim(),
          targetSessionId: Number(args && args.targetSessionId) || 0,
          role,
          limit: Number(args && args.limit) || 0,
          includeArchived: !!(args && args.includeArchived),
        }) as ContextResult
        return ok(contextText(out))
      }),
  )

  ctx.tool(
    {
      name: ADD_TOOL,
      summary: "新建一个机器人并启动它(权限不能高于当前机器人);有合适模板时用 template=key,先 bot_template_list 查",
      input: {
        type: "object",
        required: ["name"],
        properties: {
          name: { type: "string", description: "机器人名字,不能与已有机器人重名" },
          workspace: { type: "string", description: "新机器人进程的工作目录(绝对路径);不传时用当前机器人的工作目录" },
          permission: {
            type: "string",
            enum: ["read-only", "workspace-write", "danger-full-access"],
            description: "权限档位,默认 workspace-write;不能高于当前机器人的档位",
          },
          model: { type: "string", description: "模型 id;不传时跟随当前供应商的默认模型" },
          thinking: { type: "string", description: "思考等级标签(如 low/medium/high);不传时跟随模型配置" },
          instruction: { type: "string", description: "系统提示词,描述这个机器人该怎么做事" },
          description: { type: "string", description: "一句话说明这个机器人擅长什么" },
          team: {
            type: "string",
            description:
              "可选:项目组名字(用 team_info 看到的那个名字)。给了就**在组里**建这个机器人," +
              "它会共享该组的基准工作区,工作目录由组决定、不能再指定 workspace;" +
              "**只有该组的 leader 能这样建**(空组没有 leader,第一名成员由用户在界面里创建)。" +
              "不传则是普通机器人。",
          },
          template: {
            type: "string",
            description:
              "可选:机器人模板 key(**先用 bot_template_list 查**)。给了就用模板的资料" +
              "(提示词/权限/模型)做默认值,本次显式传的字段优先。",
          },
        },
      },
    },
    (args: any) =>
      withHelper("添加机器人失败", () => {
        const name = str(args && args.name)
        if (name.trim() === "") return failed("name 不能为空")
        const out = invoke("bot.add", {
          name,
          workspace: str(args && args.workspace),
          permission: str(args && args.permission),
          model: str(args && args.model),
          thinking: str(args && args.thinking),
          instruction: str(args && args.instruction),
          description: str(args && args.description),
          team: str(args && args.team),
          template: str(args && args.template),
        }) as AddResult
        return ok(addText(out.bot || {}))
      }),
  )

  ctx.tool(
    {
      name: UPDATE_TOOL,
      summary: "修改一个机器人的名称、介绍、提示词、工作目录、权限或模型;只改传入的字段",
      input: {
        type: "object",
        required: ["to"],
        properties: {
          to: { type: "string", description: "目标机器人 id 或唯一名字;先 bot_list 查询" },
          name: { type: "string", description: "新名字,不能与其它机器人重名" },
          description: { type: "string", description: "一句话介绍;空串表示清空" },
          instruction: { type: "string", description: "系统提示词;空串表示清空,下一次进程启动生效" },
          workspace: { type: "string", description: "新的工作目录(绝对路径,必须已存在);改它会重启目标机器人的进程" },
          permission: {
            type: "string",
            enum: ["read-only", "workspace-write", "danger-full-access"],
            description: "权限档位;不能高于当前机器人,改它会重启目标机器人的进程",
          },
          model: { type: "string", description: "模型 id;空串表示跟随供应商默认,改它会重启目标机器人的进程" },
          thinking: { type: "string", description: "思考等级标签;空串表示跟随模型配置,改它会重启目标机器人的进程" },
        },
      },
    },
    (args: any) =>
      withHelper("修改机器人失败", () => {
        const to = str(args && args.to).trim()
        if (to === "") return failed("to 不能为空")
        const params: any = { to }
        const changed: string[] = []
        if (has(args && args.name)) {
          params.name = args.name
          changed.push("名称")
        }
        if (has(args && args.description)) {
          params.description = args.description
          changed.push("介绍")
        }
        if (has(args && args.instruction)) {
          params.instruction = args.instruction
          changed.push("系统提示词")
        }
        if (has(args && args.workspace)) {
          params.workspace = args.workspace
          changed.push("工作目录")
        }
        if (has(args && args.permission)) {
          params.permission = args.permission
          changed.push("权限")
        }
        if (has(args && args.model)) {
          params.model = args.model
          changed.push("模型")
        }
        if (has(args && args.thinking)) {
          params.thinking = args.thinking
          changed.push("思考等级")
        }
        if (changed.length === 0) return failed("没有要修改的字段")
        const out = invoke("bot.update", params) as UpdateResult
        return ok(updateText(out.bot || {}, changed))
      }),
  )

  ctx.tool(
    {
      name: WAKE_TOOL,
      summary: "主动唤醒另一个机器人:把一条消息送进它的会话并开始一轮",
      input: {
        type: "object",
        required: ["to"],
        properties: {
          to: { type: "string", description: "目标机器人 id 或唯一名字" },
          text: { type: "string", maxLength: MAX_WAKE_RUNES, description: "唤醒内容;不传时用「请继续处理之前的任务」。" },
          targetSessionId: {
            type: "integer",
            description: "要唤醒的会话 id;不传时用目标最近一条未归档会话,没有就新建",
          },
        },
      },
    },
    (args: any) =>
      withHelper("唤醒失败", () => {
        const to = str(args && args.to).trim()
        if (to === "") return failed("to 不能为空")
        const out = invoke("bot.wake", {
          to,
          text: str(args && args.text),
          targetSessionId: Number(args && args.targetSessionId) || 0,
        }) as WakeResult
        const name = (out.to && out.to.name) || "目标机器人"
        const sid = Number(out.sessionId || 0)
        if (out.queued) {
          return ok("已唤醒 " + name + "(会话 #" + String(sid) + "):它正在生成,这条唤醒进了队列,等这一轮结束再处理。")
        }
        return ok("已唤醒 " + name + "(会话 #" + String(sid) + "),它开始处理你的消息。")
      }),
  )
}
