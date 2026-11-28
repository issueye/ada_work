// 全栈插件示例的后端:只注册一个工具;界面在 ui/HelloCard.aui。
type ToolSpec = {
  name: string
  summary?: string
  input?: Record<string, unknown>
  readOnly?: boolean
}
type Ctx = {
  log: (msg: string) => void
  tool: (spec: ToolSpec, handler: (args: any) => any) => void
}

export function apply(ctx: Ctx): void {
  ctx.log("ui-demo 装配完成")
  ctx.tool(
    {
      name: "ui_demo_greet",
      summary: "返回一句问候(ui-demo 示例工具)",
      input: {
        type: "object",
        properties: { name: { type: "string", description: "名字" } },
        required: [],
      },
      readOnly: true,
    },
    (args: any) => {
      const name = typeof args?.name === "string" && args.name.trim() !== "" ? args.name.trim() : "世界"
      return { status: "ok", content: `你好,${name}` }
    },
  )
}
