// 检查面板示例:检查类工具产出结果列表,经 bus 发到右侧面板
//
// 全栈插件的 agent 侧:工具产出检查结果列表,经消息总线发给右侧面板
// (ui/FullstackCheckPanel.tsx)渲染。通道约定:
//   - 主题 topic/fullstack-check/result(topic/<插件 id>/* 是自定义公共主题);
//   - 正文是 JSON:{title, items:[{label, status, detail}]},
//     status 取 ok/warn/error,面板按它上色与计数;
//   - 清单里 host:["host"] + hostMethods:["bus.publish"] 是这条通道的
//     授权声明,少写任何一个 invoke 都会被拒。
import { invoke } from "ada:host"

const TOPIC = "topic/fullstack-check/result"

type Item = { label: string; status: "ok" | "warn" | "error"; detail: string }
type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

// runChecks 是检查本体。改这里:换成真正的检查规则,逐项给出结论;
// 不要在这里碰面板——产出列表就是全部职责,发布由工具处理器统一做。
function runChecks(target: string): Item[] {
  return [
    { label: "示例规则一", status: "ok", detail: target === "" ? "未指定目标,按默认范围检查" : "目标 " + target + " 正常" },
    { label: "示例规则二", status: "warn", detail: "这是一条示例警告,改 runChecks 后消失" },
  ]
}

export function apply(ctx: Ctx): void {
  ctx.log("fullstack-check 装配完成")
  ctx.tool(
    {
      name: "fullstack_check",
      summary: "检查类工具产出结果列表,经 bus 发到右侧面板;结果同时发到右侧面板",
      input: {
        type: "object",
        properties: {
          // 改这里:换成检查真正需要的参数。
          target: { type: "string", description: "检查目标;留空按默认范围" },
        },
      },
    },
    (args: any) => {
      const target = typeof args?.target === "string" ? args.target.trim() : ""
      const items = runChecks(target)
      const lines = items.map((i) => "- [" + i.status + "] " + i.label + ": " + i.detail)
      let note = "已发到右侧面板(" + TOPIC + ")。"
      try {
        invoke("bus.publish", {
          topic: TOPIC,
          text: JSON.stringify({ title: "检查面板示例", items }),
          attrs: { plugin: "fullstack-check" },
        })
      } catch (err) {
        // 宿主没有 bus 扩展或面板未装载时走到这里:结论照常返回给模型。
        note = "面板发布失败(不影响检查结论): " + (err instanceof Error ? err.message : String(err))
      }
      return { status: "ok", content: lines.join("\n") + "\n" + note, details: { items } }
    },
  )
}
