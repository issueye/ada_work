// system-prompt:把 identity/rules/tools 说明注册为 prompts seam 的 Section。
//
// 它不拼接整个系统提示——排序、预算与 waterfall 属于 seam/prompts 的引擎。
// 机器人 instruction 由桌面宿主以 ADA_BOT_INSTRUCTION 注入,这里必须消费它,
// 否则 bot 的自定义提示词只存在宿主状态里、模型永远看不到(进程重启后也不会出现)。
// bridge 只向 TS 插件暴露 ADA_BOT_* 这组机器人身份环境变量(不含密钥)。

import { section as registerSection } from "ada:prompt"
import process from "node:process"

const ENV_INSTRUCTION = "ADA_BOT_INSTRUCTION"

type Ctx = {
  log: (msg: string) => void
}

type Config = {
  identity?: string | null
  rules?: string[] | null
  tools?: string | null
}

// str 对齐 Go 的 json.Unmarshal 到 string:null/缺省为空串,其它非字符串算配置错误。
function str(v: any, field: string): string {
  if (v === undefined || v === null) return ""
  if (typeof v !== "string") throw new Error("system-prompt: " + field + " 必须是字符串")
  return v
}

// joinRules 对齐 Go 的 joinRules:每条非空规则一行 "- <rule>\n"。
function joinRules(rules: any): string {
  if (rules === undefined || rules === null) return ""
  if (!Array.isArray(rules)) throw new Error("system-prompt: rules 必须是字符串数组")
  let out = ""
  for (const r of rules) {
    if (typeof r !== "string") throw new Error("system-prompt: rules 必须是字符串数组")
    if (r === "") continue
    out += "- " + r + "\n"
  }
  return out
}

export function apply(ctx: Ctx, config?: Config): void {
  const c = config || {}
  const identity = str(c.identity, "identity")
  const tools = str(c.tools, "tools")
  const rules = joinRules(c.rules)
  // 机器人的 instruction 跟在 Identity 之后、Rules 之前:它是「这个机器人是谁、
  // 怎么做事」的补充,而不是覆盖 preset 的通用规则。
  const instruction = String(process.env[ENV_INSTRUCTION] || "").trim()

  // 顺序与 Go 版一致:identity(0) → bot-instruction(5) → rules(10) → tools(20)。
  // 显式沿用 Go 版的稳定键(identity/rules/tools/bot-instruction):
  // section key 是 prompts 契约的一部分,不以标题派生。
  if (identity !== "") registerSection("Identity", identity, 0, "identity")
  if (instruction !== "") registerSection("Bot Instruction", instruction, 5, "bot-instruction")
  if (rules !== "") registerSection("Rules", rules, 10, "rules")
  if (tools !== "") registerSection("Tools", tools, 20, "tools")
  ctx.log("system-prompt(ts) 装配完成(instruction=" + (instruction !== "" ? "on" : "off") + ")")
}
