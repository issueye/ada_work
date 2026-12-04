// workspace-helper:把工作区查询暴露成只读模型工具。
//
// 它不提供切换工具:工作区根属于宿主选择,模型只能查询自己所在的工作区。
// 输出只含 seam/workspace.Info,绝不包含 Target.Host(与 Go 版边界一致)。

import { info, list } from "ada:workspace"

const INFO_TOOL = "workspace_info"
const LIST_TOOL = "workspace_list"

type Ctx = {
  tool: (spec: any, handler: (args: any) => any) => void
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function fail(err: any): any {
  return { status: "error", content: errText(err) }
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: INFO_TOOL,
      summary: "查询当前工作区与会话绑定的工作区(只读)",
      readOnly: true,
      input: { type: "object" },
    },
    () => {
      try {
        // 与旧 Go 版一致:两空格缩进的 JSON 文本。
        return JSON.stringify(info(), null, 2)
      } catch (err) {
        return fail(err)
      }
    },
  )

  ctx.tool(
    {
      name: LIST_TOOL,
      summary: "列出已配置的工作区(只读)",
      readOnly: true,
      input: { type: "object" },
    },
    () => {
      try {
        return JSON.stringify(list(), null, 2)
      } catch (err) {
        return fail(err)
      }
    },
  )
}
