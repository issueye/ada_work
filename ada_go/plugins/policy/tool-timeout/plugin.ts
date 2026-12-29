// tool-timeout:在 tools/execute 上收紧/放宽单次工具超时。
//
// 它只改 Execution.Timeout,不替换 handler;实际终止仍由 tools seam 负责。
// 走 waterfall 而不是装饰器:超时是改写策略,不是安全门禁。
//
// 入参是 tools.Execution 的 JSON 形状(Go 结构体没有 json 标签,字段名保持导出名):
//   { Call: { name, ... }, Result, Done, Timeout } —— Timeout 单位是纳秒。

const PRIORITY = 250
const NS_PER_MS = 1_000_000

type Ctx = {
  log: (msg: string) => void
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}

type Settings = {
  defaultMs: number
  tools: Record<string, number>
}

// intOf 对齐 Go 的 json.Unmarshal 到 int:只接受整数,字符串/小数都让装配失败。
function intOf(v: any, field: string): number {
  if (typeof v !== "number" || !Number.isFinite(v) || !Number.isInteger(v)) {
    throw new Error("tool-timeout: " + field + " 必须是整数")
  }
  return v
}

function normalizeConfig(config?: any): Settings {
  const c = config !== null && typeof config === "object" ? config : {}
  const defaultMs = c.defaultMs === undefined || c.defaultMs === null ? 0 : intOf(c.defaultMs, "defaultMs")
  const tools: Record<string, number> = {}
  if (c.tools !== undefined && c.tools !== null) {
    if (typeof c.tools !== "object" || Array.isArray(c.tools)) {
      throw new Error("tool-timeout: tools 必须是对象")
    }
    for (const name of Object.keys(c.tools)) {
      tools[name] = intOf(c.tools[name], "tools." + name)
    }
  }
  return { defaultMs, tools }
}

export function apply(ctx: Ctx, config?: any): void {
  const s = normalizeConfig(config)
  ctx.log("tool-timeout(ts) 装配完成(defaultMs=" + String(s.defaultMs) + ")")
  ctx.waterfall(
    "tools/execute",
    (input: any, next: (v: any) => any) => {
      if (input === null || typeof input !== "object" ||
          input.Call === null || typeof input.Call !== "object") {
        return next(input)
      }
      const name = typeof input.Call.name === "string" ? input.Call.name : ""
      let ms = 0
      if (Object.prototype.hasOwnProperty.call(s.tools, name)) ms = s.tools[name]
      // 按工具名显式覆盖可收紧/放宽;全局 defaultMs 只兜底未声明
      // 预算的工具,不压过 run_shell/subagent 等自报长预算——
      // 无差别收紧会把长命令中途截断且误标工具超时阻断后续。
      if (!(ms > 0) && !(Number(input.DeclaredTimeout) > 0)) ms = s.defaultMs
      if (ms > 0) input.Timeout = ms * NS_PER_MS
      return next(input)
    },
    PRIORITY,
  )
}
