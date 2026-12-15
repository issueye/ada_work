// @ada/sdk 的最小用法示例;同时参与 tsc --noEmit,保证类型声明与映射可用。
// 这不是需要被装配的插件(不在 plugins/ 目录),只作为 SDK 的编译期夹具。
import type { PluginContext, ToolSpec } from "@ada/sdk"

const echo: ToolSpec = {
  name: "echo",
  summary: "原样返回输入文本",
  input: { type: "object", properties: { text: { type: "string" } } },
}

export function apply(ctx: PluginContext, config: { prefix?: string } = {}): void {
  ctx.tool(echo, (args) => String(config.prefix || "") + String(args?.text ?? ""))
  ctx.waterfall("llm/request", (req, next) => next(req), {
    priority: 1,
    timeoutMs: 500,
    mode: "mandatory",
  })
  ctx.on("turn/end", (payload) => {
    ctx.log("turn end", payload?.sessionId)
  })
  ctx.provide("example.echo", { echo: (s: string) => String(config.prefix || "") + s })
}
