// @ada/sdk 的最小用法示例;同时参与 tsc --noEmit,保证类型声明与映射可用。
// 这不是需要被装配的插件(不在 plugins/ 目录),只作为 SDK 的编译期夹具。
import type {
  HostGrant,
  ManifestPermissionDeclaration,
  PluginContext,
  ServiceVersionDeclaration,
  ToolSpec,
} from "@ada/sdk"

const echo: ToolSpec = {
  name: "echo",
  summary: "原样返回输入文本",
  input: { type: "object", properties: { text: { type: "string" } } },
}

// 生成类型(词表来自 Go 侧 platform/caps 与 ada_plugin 清单形状):
// host/caps 拼错、provideVersions 形态写错,都会在 tsc 阶段报错,
// 而不是等清单校验或装配期才发现。真实插件把这些写进 plugin.json,
// 这里用同形状常量演示类型如何对齐清单字段。
const host: HostGrant[] = ["fs", "llm"]
const permissions: ManifestPermissionDeclaration = {
  caps: ["fs.read", "secrets.EXAMPLE_TOKEN"],
  host,
  trust: "verified",
}
const serviceVersions: ServiceVersionDeclaration = {
  provide: ["example.echo"],
  provideVersions: { "example.echo": "1.2.0" },
  inject: {
    required: ["fs"],
    optional: ["llm"],
    versions: { fs: ">=1.0.0", llm: "<3.0.0" },
  },
}
void permissions
void serviceVersions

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
  // 注册主版本取自清单 provideVersions["example.echo"] 的主版本(此处为 1)。
  ctx.provide("example.echo", { echo: (s: string) => String(config.prefix || "") + s })
}
