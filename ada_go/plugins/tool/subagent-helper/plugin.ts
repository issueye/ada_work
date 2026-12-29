// subagent-helper:把子代理委派暴露成模型工具 `subagent`。
//
// 档案(agents)是 preset 数据:prompt、模型、工具范围、超时都由配置决定,
// 模型只能选档案名与任务文本,不能改范围/上限。子代理只回摘要,完整 transcript
// 留在子会话;默认不允许再嵌套子代理。
//
// 委派与实时进度由宿主 `ada:subagent.run` 完成(父会话/轮次、工具范围求交、
// 进度上报都在宿主);脚本负责档案选择、提示词与结果格式化。

import { run as runSubagent } from "ada:subagent"
import { current as currentSession } from "ada:session"
import { section as registerSection } from "ada:prompt"
import { errText, fail } from "ada:tool"
import { expand as expandEnv } from "ada:env"

const SUBAGENT_TOOL = "subagent"
const DEFAULT_RESULT_CHARS = 8192
const DEFAULT_TOOL_TIMEOUT_MS = 1860 * 1000 // 子代理默认 1800s,工具面留 60s 余量
const MAX_TOOL_TIMEOUT_MS = 31 * 60 * 1000

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

type Profile = {
  description?: string
  prompt?: string
  model?: string
  timeoutSeconds?: number
  maxSteps?: number
  tools?: { allow?: string[]; deny?: string[] }
}

type Config = {
  defaultAgent?: string
  resultMaxChars?: number
  maxTimeoutSeconds?: number
  backend?: string
  agents?: Record<string, Profile>
  injectPrompt?: boolean
  prompt?: string
}

type Settings = {
  defaultAgent: string
  names: string[]
  agents: Record<string, Profile>
  resultMaxChars: number
  toolTimeoutMs: number
  injectPrompt: boolean
  prompt: string
}

type TranscriptEntry = {
  kind: string
  name?: string
  text?: string
  args?: string
  status?: string
}

type SubagentResult = {
  childSessionId?: string
  status?: string
  summary?: string
  // 结构化阶段结论(批 4):到限收尾时后端填写,原样透传进 details,
  // 宿主汇报优先读它,不靠【阶段结论】文本标记清洗。
  stageConclusion?: string
  limited?: boolean
  // 异步派发(批3):status=running 表示已登记后台运行、立即
  // 返回句柄,尚无结论;完成经宿主收件箱/回送汇报。
  async?: boolean
  handleId?: string
  note?: string
  model?: string
  steps?: number
  toolCalls?: number
  usage?: any
  truncated?: boolean
  transcript?: TranscriptEntry[]
  // 子会话最新计划投影(检查器批6):后端从子会话 plan
  // 事件折算,原样透传进 details;没建计划为空数组。
  planSteps?: Array<{ id?: string; content: string; status?: string }>
  started?: string
  ended?: string
  error?: string
}

function runeLen(s: string): number {
  return Array.from(s).length
}

// clip 按字符数截断并补省略号(与 Go 版 clip 一致)。
function clip(s: string, max: number): { text: string; truncated: boolean } {
  if (max <= 0 || runeLen(s) <= max) return { text: s, truncated: false }
  return { text: Array.from(s).slice(0, max).join("") + "…", truncated: true }
}

function normalizeSettings(config?: Config): Settings {
  const c = config || {}
  const agents = c.agents && typeof c.agents === "object" ? c.agents : {}
  const names = Object.keys(agents).sort()
  if (names.length === 0) throw new Error("agents 不能为空")
  let defaultAgent = String(c.defaultAgent || "").trim()
  if (!agents[defaultAgent]) defaultAgent = names[0]
  let resultMaxChars = Number(c.resultMaxChars)
  if (!Number.isFinite(resultMaxChars) || resultMaxChars <= 0) resultMaxChars = DEFAULT_RESULT_CHARS
  let toolTimeoutMs = DEFAULT_TOOL_TIMEOUT_MS
  const maxSeconds = Number(c.maxTimeoutSeconds)
  if (Number.isFinite(maxSeconds) && maxSeconds > 0) toolTimeoutMs = Math.floor(maxSeconds) * 1000
  if (toolTimeoutMs > MAX_TOOL_TIMEOUT_MS) toolTimeoutMs = MAX_TOOL_TIMEOUT_MS
  return {
    defaultAgent,
    names,
    agents,
    resultMaxChars: Math.floor(resultMaxChars),
    toolTimeoutMs,
    injectPrompt: c.injectPrompt !== false,
    prompt: typeof c.prompt === "string" ? c.prompt.trim() : "",
  }
}

// defaultPrompt 与 Go 版文案一致:什么时候用、怎么用、有哪些档案。
function defaultPrompt(s: Settings): string {
  let out = "独立、可并行的子任务用 subagent 委派;不要在父上下文里一边做一边把所有中间过程塞进来。\n"
  out += "- 什么时候用:只读探索/独立审查、多个互不依赖的调查、任务会产生大量日志或中间结果、需要隔离上下文时。\n"
  out += "- 什么时候不用:答案只差一步、必须用到父对话里未写进 prompt 的上下文、需要连续多轮追问同一件事时。\n"
  out += "- 怎么用:description 写一句话任务名;prompt 必须自包含(子代理看不到父对话),写清目标、范围、约束与验收标准;"
  out += "有任务契约时带 briefRefs(相关条目 id,如 A1/D1)与 expectedOutput(预期产出:回什么、什么形态),子代理按预期产出收尾;"
  out += "可用 context 补充文件片段、报错或约束。\n"
  out += "- 可用档案:"
  for (let i = 0; i < s.names.length; i++) {
    if (i > 0) out += "、"
    const name = s.names[i]
    out += "`" + name + "`"
    const desc = String((s.agents[name] && s.agents[name].description) || "").trim()
    if (desc !== "") out += "(" + desc + ")"
  }
  out += ";不填 agent 用 `" + s.defaultAgent + "`。\n"
  out += "- 异步派发(批3):机器人模式默认 async=true——立即返回句柄、子代理后台跑,你先回复用户已派发并结束本轮释放会话,不要原地等计划或完成;计划与完成结果经收件箱/回送异步汇报到主会话,下一轮 preamble 也会带已完成结论,不编造计划。派发失败不要自己下场补位执行长任务:修正参数重试派发、换档案重派,或明示派发失败与原因后结束本轮。需要当轮拿到结果才能继续(强依赖)时显式 async=false 同步等待;AGENT 模式默认同步。并行派多个时写集必须不重叠,重叠的串行派;只读探索可放心并行。\n"
  out += "- 子代理只回摘要与用量;完整过程在子会话里。需要更多信息时,重新委派并把新线索放进 prompt/context。\n"
  out += "- 子代理只做交办的那一段,不会继承父会话的对话或计划;不要让它\"继续刚才的对话\"。\n"
  out += "- 续派同一子代理:结果里有子会话 id,需要追问/补充/让它基于已收集上下文继续时,传 childSessionId 续派同一子会话(上下文保留),不要新建一个从头调研。"
  return out
}

// transcriptFallback 在子代理没有返回摘要时,从回放里取最后一段可用进展。
function transcriptFallback(entries: TranscriptEntry[]): string {
  for (let i = entries.length - 1; i >= 0; i--) {
    const e = entries[i]
    if (e.kind === "assistant" && String(e.text || "").trim() !== "") {
      return clip(String(e.text).trim(), 2000).text
    }
  }
  for (let i = entries.length - 1; i >= 0; i--) {
    const e = entries[i]
    if (e.kind === "tool" && String(e.text || "").trim() !== "") {
      return "最后工具结果:\n" + clip(String(e.text).trim(), 1200).text
    }
  }
  return ""
}

function statusFromError(text: string): string {
  if (/拒绝|denied/i.test(text)) return "denied"
  if (/超时|timeout|deadline/i.test(text)) return "timeout"
  return "error"
}

export function apply(ctx: Ctx, config?: Config): void {
  let s: Settings
  try {
    s = normalizeSettings(config)
  } catch (err) {
    ctx.log("subagent-helper 配置无效: " + errText(err))
    return
  }

  // 说明注入:注册成 prompts 引擎的一个 section(优先级 30),而不是
  // llm/request waterfall——子代理运行期间同一运行时正忙,waterfall 会超时。
  const promptText = s.prompt !== "" ? s.prompt : defaultPrompt(s)
  if (s.injectPrompt) {
    try {
      registerSection("Subagent", promptText, 30)
    } catch (err) {
      ctx.log("subagent 提示注册失败: " + errText(err))
    }
  }

  ctx.tool(
    {
      name: SUBAGENT_TOOL,
      tags: ["subagent"],
      summary: "委派一个子代理完成独立任务;子代理有独立会话与工具范围,只返回摘要",
      timeoutMs: s.toolTimeoutMs,
      input: {
        type: "object",
        required: ["description", "prompt"],
        properties: {
          description: { type: "string", description: "一句话任务名,用于 UI 与日志" },
          // 不设 enum:schema 层拒绝会让 executor 这类角色名填错
          // 位置时只报枚举错误、任务图还记一个失败节点;handler
          // 做别名映射与写意图校验,未知档案明示可用清单。
          agent: { type: "string", description: "档案名(" + s.names.join("/") + ");缺省 " + s.defaultAgent + "。executor 是 role 不是档案,写任务用 execute 档案" },
          prompt: { type: "string", description: "完整任务说明;子代理看不到父对话" },
          context: { type: "string", description: "可选补充数据(片段、约束、验收标准)" },
          childSessionId: { type: "string", description: "可选:续派既有子会话的 id(上次结果里的子会话),带上下文继续,不新建" },
          briefRefs: {
            type: "array",
            items: { type: "string" },
            description: "可选:本子任务关联的任务契约条目 id,如 [\"A1\",\"D1\"]",
          },
          taskId: { type: "string", description: "可选:任务图节点 id,如 T1,会话内唯一;有依赖/汇合关系时必填。跨轮重声明同一 taskId 视为更新/重试同一节点" },
          dependsOn: {
            type: "array",
            items: { type: "string" },
            description: "可选:依赖的子任务 taskId 列表,可直接引用上轮声明的 taskId,不必重声明上游;依赖未完成不要派下游",
          },
          joinCondition: { type: "string", description: "可选:汇合条件——依赖都回什么才算可继续" },
          role: {
            type: "string",
            // 不设 enum:schema 层会先于 handler 拒绝 "Planner" 这类
            // 大小写变体,handler 的归一就成死代码;非法值由 handler
            // 明示报错。
            description: "可选:模型分工角色 planner 或 executor(大小写不敏感)。planner=规划/审查(用机器人设定的规划模型),executor=批量执行(用执行模型);未配置分工模型时跟随档案/主模型并明示降级",
          },
          expectedOutput: {
            type: "string",
            description: "可选:预期产出——子代理应回什么、什么形态(如结论+文件:行证据/改动文件清单/验证命令结果)",
          },
          async: {
            type: "boolean",
            description: "可选:异步派发——立即返回句柄、子代理后台运行、完成经收件箱汇报,不阻塞本轮。机器人模式默认 true,AGENT 默认 false;当轮强依赖结果时显式 false 同步等待",
          },
        },
      },
    },
    async (args: any) => {
      // 机器人主轮判定(与异步默认同源):派发失败文案只在
      // 机器人模式加不下场口径,AGENT 模式不变。
      let robotMode = false
      try {
        const cur: any = currentSession()
        robotMode = !!cur && String(cur.execMode || "") === "robot"
      } catch (e) { /* 读不到模式不加口径,不假装机器人模式 */ }
      const failRobot = (msg: string): any => robotMode
        ? fail(msg + "。派发失败不要自己下场补位执行长任务:修正参数重试派发、换档案重派,或明示派发失败与原因后结束本轮。")
        : fail(msg)
      let name = String((args && args.agent) || "").trim().toLowerCase() || s.defaultAgent
      // 角色名误填 agent 的别名映射:executor→execute(可写执行),
      // planner→review(规划/审查只读);目标档案不存在时落到
      // 未知档案明示,不静默换成默认只读档案空跑。
      const alias: Record<string, string> = { executor: "execute", planner: "review" }
      let aliasNote = ""
      if (!s.agents[name] && alias[name] && s.agents[alias[name]]) {
        aliasNote = "agent=" + name + " 是模型分工角色不是档案,已映射到 " + alias[name] + " 档案。"
        name = alias[name]
      }
      // 批 W 派单前校验:explore 无 shell 查不了 module cache/依赖
      // 源码,任务需要时自动改 investigate;无该档案则拒绝说明,
      // 不让 explore 注定超时 600 秒无结论。
      const taskText = String((args && args.description) || "") + "\n" + String((args && args.prompt) || "") + "\n" + String((args && args.context) || "")
      const needsDeps = /module cache|go\/pkg\/mod|GOMODCACHE|依赖源码|框架源码|工作区外|pkg\/mod/i.test(taskText)
      let rerouted = ""
      if (name === "explore" && needsDeps) {
        if (s.agents["investigate"]) {
          rerouted = "explore 查不了 module cache/依赖源码,已自动改派 investigate。"
          name = "investigate"
        } else {
          return failRobot("explore 档案无 shell,查不了 module cache/依赖源码;请改派 investigate 档案(当前 preset 未配置)或缩小到工作区内范围")
        }
      }
      // 写意图 + 只读档案拦截:克隆/改文件/生成产物等任务派给
      // 只读档案注定干不了、还会逼主轮接管重复工作。有 execute
      // 档案自动改派并明示;没有则派发前拒绝,不后台空跑。
      // role=executor 同样视为写意图(批量执行)。
      const roleEarly = String((args && args.role) || "").trim().toLowerCase()
      const writeIntent = roleEarly === "executor" ||
        /克隆|git\s+clone|拉取项目|下载仓库|修改文件|编辑文件|写入文件|创建文件|生成文件|生成文档|修复代码|实现功能|提交代码|删除文件|移动文件|重命名|安装依赖|构建并|打包发布/i.test(taskText)
      const allowOf = (n: string): string[] => {
        const a = s.agents[n] && s.agents[n].tools && s.agents[n].tools!.allow
        return Array.isArray(a) ? a : []
      }
      const WRITE_TOOLS = ["write_file", "edit_file", "run_shell", "background_run", "image_edit", "plugin_scaffold"]
      const isReadonly = (n: string): boolean => {
        const allow = allowOf(n)
        // investigate 有 run_shell 但受 shell-guard 只读白名单约束。
        if (n === "investigate") return true
        if (n === "execute") return false
        return allow.length > 0 && !allow.some((t) => WRITE_TOOLS.includes(t))
      }
      if (writeIntent && s.agents[name] && isReadonly(name)) {
        if (s.agents["execute"] && !isReadonly("execute")) {
          rerouted = (rerouted ? rerouted + " " : "") + name + " 是只读档案,干不了写任务,已自动改派 execute(可写执行)。"
          name = "execute"
        } else {
          return failRobot(name + " 是只读档案,无法执行写任务(克隆/改文件/生成产物);当前 preset 没有可写 execute 档案,请先补 execute 档案再派,不要派只读档案空跑")
        }
      }
      if (aliasNote !== "") rerouted = (rerouted ? rerouted + " " : "") + aliasNote
      const prof = s.agents[name]
      if (!prof) return failRobot("未知子代理档案: " + name + ";可用档案: " + s.names.map((n) => n + "(" + String((s.agents[n] && s.agents[n].description) || "") + ")").join("、") + "。executor/planner 是 role(模型分工)不是档案名")
      const prompt = String((args && args.prompt) || "")
      if (prompt.trim() === "") return failRobot("prompt 不能为空")
      let fullPrompt = prompt
      const extra = String((args && args.context) || "").trim()
      if (extra !== "") fullPrompt += "\n\n补充上下文:\n" + extra
      // briefRefs 归一口径与宿主 classifyBriefRefs、seam/plan 一致:
      // 大写、去前导零(A01→A1)、A0/D0 不合法、去重、最多 8 个;
      // 形态不对的原文仍留在工具参数里由宿主任务图进风险明示。
      const briefRefs: string[] = []
      for (const raw of (Array.isArray(args && args.briefRefs) ? args.briefRefs : [])) {
        const m = /^([AD])([0-9]+)$/.exec(String(raw || "").trim().toUpperCase())
        if (!m || m[0].length > 4) continue
        const n = Number(m[2])
        if (!(n > 0)) continue
        const canon = m[1] + String(n)
        if (!briefRefs.includes(canon) && briefRefs.length < 8) briefRefs.push(canon)
      }
      const expectedOutput = String((args && args.expectedOutput) || "").trim()
      if (briefRefs.length > 0) fullPrompt += "\n\n【契约条目】本子任务对应任务契约 " + briefRefs.join("、") + ",结论要能逐项核对这些条目。"
      if (expectedOutput !== "") fullPrompt += "\n\n【预期产出】" + expectedOutput + "\n按预期产出组织最终回复;做不到的部分明示未完成与原因,不要用过程流水账代替产出。"

      // 模型分工:role 决定用机器人设定的规划/执行模型(环境注入,
      // 白名单只含 ADA_BOT_* 身份变量);未配置则档案模型不变。
      // role 归一大小写/空白;非法值明示报错让模型改对,不静默
      // 当未指定降级到档案模型。
      const role = String((args && args.role) || "").trim().toLowerCase()
      if (role !== "" && role !== "planner" && role !== "executor") {
        return failRobot("role 不合法: " + role + "(只能是 planner 或 executor;不填表示跟随档案/主模型)")
      }
      let roleModel = ""
      if (role === "planner" || role === "executor") {
        try {
          roleModel = String(expandEnv(role === "planner" ? "${ADA_BOT_PLANNER_MODEL}" : "${ADA_BOT_EXECUTOR_MODEL}") || "").trim()
        } catch (e) { roleModel = "" }
      }
      // role 已指定但该分工模型未配置:明示降级到档案/主模型,
      // 不让汇报看起来像用了分工模型。
      const roleNote = role !== "" && roleModel === ""
        ? "role=" + role + " 的分工模型未配置,本子任务已降级跟随档案/主模型。"
        : ""
      // 异步口径(批3):显式 async 优先;未显式时机器人模式
      // 默认异步(编排者先回复释放会话),AGENT/读不到模式
      // 保守同步——不确定时不擅自后台化。
      let asyncDispatch = args && typeof args.async === "boolean" ? args.async : undefined
      if (asyncDispatch === undefined) {
        asyncDispatch = false
        try {
          const cur: any = currentSession()
          if (cur && String(cur.execMode || "") === "robot") asyncDispatch = true
        } catch (e) { /* 读不到模式按同步,不假装异步 */ }
      }
      let res: SubagentResult
      try {
        res = await runSubagent({
          async: asyncDispatch,
          agent: name,
          childSessionId: String((args && args.childSessionId) || "").trim(),
          description: String((args && args.description) || ""),
          prompt: fullPrompt,
          model: roleModel || String(prof.model || ""),
          promptSuffix: String(prof.prompt || ""),
          toolsAllow: Array.isArray(prof.tools && prof.tools.allow) ? prof.tools!.allow : [],
          toolsDeny: Array.isArray(prof.tools && prof.tools.deny) ? prof.tools!.deny : [],
          timeoutMs: Number(prof.timeoutSeconds) > 0 ? Math.floor(Number(prof.timeoutSeconds)) * 1000 : 1800 * 1000,
          // 派发对接字段随 spec 进宿主快照/完成回送:只写工具
          // 结果 details 会被首个进度快照冲掉,契约关联断裂。
          briefRefs,
          expectedOutput,
          taskId: String((args && args.taskId) || ""),
          role,
          dependsOn: Array.isArray(args && args.dependsOn) ? args.dependsOn : [],
          joinCondition: String((args && args.joinCondition) || ""),
          // 步数上限只作防失控兜底:分析类长任务默认 120 步,档案负数不限。
          maxSteps: Number.isFinite(Number(prof.maxSteps)) && Number(prof.maxSteps) !== 0 ? Math.floor(Number(prof.maxSteps)) : 120,
        }) as SubagentResult
      } catch (err) {
        const msg = errText(err)
        return {
          status: statusFromError(msg),
          content: robotMode
            ? msg + "\n派发失败不要自己下场补位执行长任务:修正参数重试派发、换档案重派,或明示派发失败与原因后结束本轮。"
            : msg,
        }
      }

      // 异步立即返回(批3):只有句柄没有结论。明示不要等待、
      // 先回复收尾;details 标 async+running,宿主卡片据此在
      // 父轮结束后继续跟踪进度与完成回送。用量此刻为 0 不
      // 计入本轮,完成时归子代理卡片/收件箱(成本口径)。
      if (res.async && res.status === "running") {
        let text = "已异步派发子代理「" + String((args && args.description) || name) + "」后台运行(句柄 " + String(res.handleId || "") + ")。"
        text += "不要等待它、也不要等它的计划:先向用户回复已分发(任务与预期产出)并结束本轮释放会话,不编造计划;计划与完成结果经收件箱异步汇报到主会话,下一轮也能看到。用户补充/纠正可由宿主 steer 送达运行中的它。"
        if (rerouted !== "") text = rerouted + "\n" + text
        if (roleNote !== "") text = roleNote + "\n" + text
        if (res.note) text += "\n" + String(res.note)
        return {
          // 工具状态 ok=派发成功;running 只在 details 里表示
          // 子代理后台运行中,免得被当成工具失败计连败。
          status: "ok",
          content: [{ kind: "text", text: "[running] " + name + " · 异步派发\n" + text }],
          details: {
            subagent: {
              childSessionId: res.childSessionId || "",
              agent: name,
              description: String((args && args.description) || ""),
              briefRefs,
              expectedOutput,
              role,
              taskId: String((args && args.taskId) || ""),
              dependsOn: Array.isArray(args && args.dependsOn) ? args.dependsOn : [],
              joinCondition: String((args && args.joinCondition) || ""),
              model: "",
              stageConclusion: "",
              limited: false,
              status: "running",
              async: true,
              handle: String(res.handleId || ""),
              steps: 0,
              toolCalls: 0,
              usage: {},
              truncated: false,
              transcript: [],
              planSteps: [],
              error: "",
              startedAt: res.started || "",
              endedAt: "",
            },
          },
          usage: {},
        }
      }

      const transcript = Array.isArray(res.transcript) ? res.transcript : []
      let summary = String(res.summary || "").trim()
      if (summary === "") summary = transcriptFallback(transcript)
      if (res.error) {
        let reason = String(res.error)
        if (res.status === "timeout") reason = "超过运行时限"
        else if (res.status === "denied") reason = "被策略拒绝"
        if (summary === "") summary = reason
        else summary += "\n(" + reason + ")"
      }
      if (summary === "") summary = "（子代理运行结束，但没有产出文本摘要）"
      // 步数/超时到限回的是阶段结论,不是失败:明示父代理基于已收集
      // 内容收敛汇报,不要原样重派同一任务。
      if (res.status === "timeout" || /ELIMIT/.test(String(res.error || ""))) {
        summary += "\n（子代理已达防失控上限并回阶段结论:请基于已收集内容收敛汇报,未完成部分明示;不要原样重派同一任务,确需继续时缩小范围再派。）"
      }
      if (robotMode && (res.status === "error" || res.status === "denied" || res.status === "failed")) {
        summary += "\n（子任务失败:不要自己下场补位执行长任务;可缩小范围续派同一子会话、换档案重派,或明示失败与未完成项汇报。）"
      }
      const clipped = clip(summary, s.resultMaxChars)
      let text = clipped.text
      if (clipped.truncated) {
        text += "\n…(已截断,子会话: " + String(res.childSessionId || "") + ")"
      }

      let status = String(res.status || "")
      if (status === "") status = res.error ? "error" : "ok"
      if (rerouted !== "") text = rerouted + "\n" + text
      if (roleNote !== "") text = roleNote + "\n" + text
      let prefix = "[" + status + "] " + name + " · " + String(res.steps || 0) + " 步 / " + String(res.toolCalls || 0) + " 次工具"
      if (res.childSessionId) prefix += " · 子会话 " + res.childSessionId

      const details = {
        subagent: {
          childSessionId: res.childSessionId || "",
          agent: name,
          description: String((args && args.description) || ""),
          briefRefs,
          expectedOutput,
          role,
          taskId: String((args && args.taskId) || ""),
          dependsOn: Array.isArray(args && args.dependsOn) ? args.dependsOn : [],
          joinCondition: String((args && args.joinCondition) || ""),
          model: res.model || "",
          stageConclusion: String(res.stageConclusion || ""),
          limited: res.limited === true,
          status,
          handle: String(res.handleId || ""),
          steps: Number(res.steps) || 0,
          toolCalls: Number(res.toolCalls) || 0,
          usage: res.usage || {},
          truncated: clipped.truncated,
          transcript,
          planSteps: Array.isArray(res.planSteps) ? res.planSteps : [],
          error: res.error || "",
          startedAt: res.started || "",
          endedAt: res.ended || "",
        },
      }
      return {
        status,
        content: [{ kind: "text", text: prefix + "\n" + text }],
        details,
        // 子代理用量计入父轮(与旧 Go 版一致)。
        usage: res.usage || {},
      }
    },
  )
}
