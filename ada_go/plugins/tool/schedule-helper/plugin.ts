// schedule-helper:把定时任务(创建/查看/删除/启停)暴露成模型工具。
//
// 边界(与 Go 版一致):
//   - 只管理任务清单,不负责到点执行:清单在**机器人家目录**的 schedules.json,
//     桌面宿主(ada_chat)的调度循环到点后把 prompt 发回工作区会话跑一轮;
//   - 清单跨宿主共享,两边都整文件原子写,同时修改以后写者为准;
//   - cron 是 5 段表达式,校验与下次触发由 `ada:sched`(宿主 platform/sched)计算,
//     不在脚本里重写 cron 语义,避免与桌面宿主漂移。

import { read, write } from "ada:fs"
import { next as nextCron } from "ada:sched"
import { randomUUID } from "node:crypto"

const CREATE_TOOL = "schedule_create"
const LIST_TOOL = "schedule_list"
const DELETE_TOOL = "schedule_delete"
const TOGGLE_TOOL = "schedule_toggle"

const DEFAULT_STORE_PATH = "/workspace/.ada/schedules.json"
const STORE_VERSION = 1
const STORE_READ_LIMIT = 1 << 20
const MAX_TASKS = 200
const MAX_TITLE_RUNES = 120
const MAX_PROMPT_RUNES = 4000
const DEFAULT_LIST_SIZE = 50
const TOOL_TIMEOUT_MS = 30_000

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

// Config 由宿主按进程注入(ADA_RPC_SCHEDULES_FILE):家目录里的 schedules.json。
type Config = { file?: string }

type Task = {
  id: string
  title?: string
  cron: string
  prompt: string
  enabled: boolean
  botId?: number
  sessionId?: number
  createdAt?: string
  lastRunAt?: string
  lastStatus?: string
  lastError?: string
}

type Store = {
  version: number
  tasks: Task[]
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function ok(v: any): any {
  return { status: "ok", content: JSON.stringify(v) }
}

function fail(text: string): any {
  return { status: "error", content: text }
}

function runeLen(s: string): number {
  return Array.from(s).length
}

// clipRunes 按字符数截断,避免把长 prompt 原样塞回给模型。
function clipRunes(s: string, n: number): string {
  const chars = Array.from(s)
  if (chars.length <= n) return s
  return chars.slice(0, n).join("") + "…"
}

function pad2(n: number): string {
  return String(n).padStart(2, "0")
}

// rfc3339Local 与 Go 的 time.Now().Format(time.RFC3339) 对齐(本地时间 + 偏移)。
function rfc3339Local(d: Date): string {
  const offset = -d.getTimezoneOffset()
  const sign = offset >= 0 ? "+" : "-"
  const abs = Math.abs(offset)
  const date = d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate())
  const time = pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds())
  return date + "T" + time + sign + pad2(Math.floor(abs / 60)) + ":" + pad2(abs % 60)
}

function isNotFound(err: any): boolean {
  const msg = errText(err)
  return /ENOENT|not found|不存在/i.test(msg)
}

// nextText 计算下一次触发;cron 非法或 5 年无解时返回空串。
function nextText(cron: string): string {
  try {
    return String(nextCron(cron) || "")
  } catch (_err) {
    return ""
  }
}

function loadStore(path: string): Store {
  let body = ""
  try {
    body = String(read(path))
  } catch (err) {
    if (isNotFound(err)) return { version: STORE_VERSION, tasks: [] }
    throw new Error("读取 " + path + " 失败: " + errText(err))
  }
  if (body.length > STORE_READ_LIMIT) {
    throw new Error(path + " 超过读取上限")
  }
  if (body.trim() === "") return { version: STORE_VERSION, tasks: [] }
  let doc: any
  try {
    doc = JSON.parse(body)
  } catch (err) {
    throw new Error(path + " 不是合法 JSON: " + errText(err))
  }
  if (!doc || typeof doc !== "object" || !Array.isArray(doc.tasks)) {
    throw new Error(path + " 结构不认识(缺少 tasks 数组)")
  }
  const version = Number(doc.version) || 0
  if (version === 0) doc.version = STORE_VERSION
  if (doc.version !== STORE_VERSION) {
    throw new Error(path + " 版本 " + String(doc.version) + " 不认识(当前 " + String(STORE_VERSION) + ")")
  }
  return doc as Store
}

function saveStore(path: string, st: Store): void {
  st.version = STORE_VERSION
  write(path, JSON.stringify(st, null, 2) + "\n", true)
}

// newID 生成不重复的 task id;随机后缀避免多实例同时创建时撞车。
function newID(st: Store): string {
  for (let i = 0; i < 8; i++) {
    const id = "sch-" + randomUUID().replace(/-/g, "").slice(0, 8)
    let ours = true
    for (const task of st.tasks || []) {
      if (task && task.id === id) {
        ours = false
        break
      }
    }
    if (ours) return id
  }
  throw new Error("连续生成 8 个 id 都重复")
}

export function apply(ctx: Ctx, config?: Config): void {
  const storePath = typeof config?.file === "string" && config.file.trim() !== "" ? config.file.trim() : DEFAULT_STORE_PATH
  ctx.log("schedule-helper 装配完成(store=" + storePath + ")")
  ctx.tool(
    {
      name: CREATE_TOOL,
      summary: "创建定时任务(5 段 cron);到点由桌面宿主在「定时·标题」会话里跑一轮",
      timeoutMs: TOOL_TIMEOUT_MS,
      input: {
        type: "object",
        required: ["cron", "prompt"],
        properties: {
          cron: {
            type: "string",
            minLength: 1,
            description: "5 段 cron:分 时 日 月 周。例:0 9 * * * 每天 9:00;*/30 * * * * 每 30 分钟",
          },
          prompt: {
            type: "string",
            minLength: 1,
            maxLength: MAX_PROMPT_RUNES,
            description: "到点要执行的指令(原样作为用户消息发给 agent)",
          },
          title: {
            type: "string",
            maxLength: MAX_TITLE_RUNES,
            description: "任务名;留空时从 prompt 截取",
          },
          enabled: { type: "boolean", description: "是否立即启用,缺省 true" },
        },
      },
    },
    (args: any) => {
      const cron = String((args && args.cron) || "").trim()
      try {
        // 校验与「下次触发」共用同一份宿主 cron 语义。
        nextCron(cron)
      } catch (err) {
        return fail("cron 非法: " + errText(err))
      }
      const prompt = String((args && args.prompt) || "").trim()
      if (prompt === "") return fail("prompt 不能为空")
      if (runeLen(prompt) > MAX_PROMPT_RUNES) {
        return fail("prompt 太长(上限 " + String(MAX_PROMPT_RUNES) + " 字符)")
      }
      let title = clipRunes(String((args && args.title) || "").trim(), MAX_TITLE_RUNES)
      if (title === "") title = clipRunes(prompt, 40)
      const enabled = args && typeof args.enabled === "boolean" ? args.enabled : true

      let st: Store
      try {
        st = loadStore(storePath)
      } catch (err) {
        return fail(errText(err))
      }
      if (st.tasks.length >= MAX_TASKS) {
        return fail("任务数已达上限 " + String(MAX_TASKS) + ",先删掉不用的")
      }
      let id = ""
      try {
        id = newID(st)
      } catch (err) {
        return fail("生成任务 id 失败: " + errText(err))
      }
      const now = new Date()
      st.tasks.push({
        id, title, cron, prompt, enabled,
        createdAt: rfc3339Local(now),
      })
      try {
        saveStore(storePath, st)
      } catch (err) {
        return fail("保存定时任务失败: " + errText(err))
      }
      return ok({
        id, title, cron, enabled,
        next: nextText(cron),
        count: st.tasks.length,
        rev: "到点由桌面宿主发回会话;没有宿主进程时任务不会触发",
      })
    },
  )

  ctx.tool(
    {
      name: LIST_TOOL,
      summary: "查看当前的定时任务:cron、启用状态、下次触发与上次运行",
      readOnly: true,
      timeoutMs: TOOL_TIMEOUT_MS,
      input: {
        type: "object",
        properties: {
          limit: {
            type: "integer",
            minimum: 1,
            maximum: MAX_TASKS,
            description: "返回条数上限,缺省 " + String(DEFAULT_LIST_SIZE),
          },
        },
      },
    },
    (args: any) => {
      let limit = Number(args && args.limit)
      if (!Number.isFinite(limit) || limit <= 0) limit = DEFAULT_LIST_SIZE
      limit = Math.min(Math.floor(limit), MAX_TASKS)
      let st: Store
      try {
        st = loadStore(storePath)
      } catch (err) {
        return fail(errText(err))
      }
      const rows: any[] = []
      for (const t of st.tasks) {
        if (!t) continue
        if (rows.length >= limit) break
        const row: any = {
          id: t.id, title: t.title || "", cron: t.cron,
          prompt: clipRunes(String(t.prompt || ""), 200),
          enabled: !!t.enabled,
        }
        if (t.lastRunAt) row.lastRunAt = t.lastRunAt
        if (t.lastStatus) row.lastStatus = t.lastStatus
        if (t.lastError) row.lastError = t.lastError
        if (t.enabled) row.next = nextText(t.cron)
        rows.push(row)
      }
      return ok({ count: st.tasks.length, tasks: rows })
    },
  )

  ctx.tool(
    {
      name: DELETE_TOOL,
      summary: "删除一条定时任务",
      timeoutMs: TOOL_TIMEOUT_MS,
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "string", minLength: 1, description: "任务 id,先用 schedule_list 查" },
        },
      },
    },
    (args: any) => {
      const id = String((args && args.id) || "").trim()
      if (id === "") return fail("id 不能为空")
      let st: Store
      try {
        st = loadStore(storePath)
      } catch (err) {
        return fail(errText(err))
      }
      const kept: Task[] = []
      let deleted = false
      for (const t of st.tasks) {
        if (t && t.id === id) {
          deleted = true
          continue
        }
        if (t) kept.push(t)
      }
      if (!deleted) return fail("没有这条任务: " + id)
      st.tasks = kept
      try {
        saveStore(storePath, st)
      } catch (err) {
        return fail("保存定时任务失败: " + errText(err))
      }
      return ok({ deleted: id, count: st.tasks.length })
    },
  )

  ctx.tool(
    {
      name: TOGGLE_TOOL,
      summary: "启用/停用一条定时任务;enabled 省略时切换当前状态",
      timeoutMs: TOOL_TIMEOUT_MS,
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "string", minLength: 1, description: "任务 id" },
          enabled: { type: "boolean", description: "目标状态;省略时取反" },
        },
      },
    },
    (args: any) => {
      const id = String((args && args.id) || "").trim()
      if (id === "") return fail("id 不能为空")
      let st: Store
      try {
        st = loadStore(storePath)
      } catch (err) {
        return fail(errText(err))
      }
      let found: Task | null = null
      for (const t of st.tasks) {
        if (t && t.id === id) {
          found = t
          break
        }
      }
      if (!found) return fail("没有这条任务: " + id)
      found.enabled = !found.enabled
      if (args && typeof args.enabled === "boolean") found.enabled = args.enabled
      try {
        saveStore(storePath, st)
      } catch (err) {
        return fail("保存定时任务失败: " + errText(err))
      }
      const out: any = { id: found.id, enabled: found.enabled }
      if (found.enabled) out.next = nextText(found.cron)
      return ok(out)
    },
  )
}
