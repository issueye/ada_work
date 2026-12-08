// host-helper:把宿主反向能力(读文件/写文件)暴露成模型工具。
//
// 术语:模块名仍是 ada:host(ada_jsrt 的宿主接口),背后是 seam/host(ADR 0026);
// terminal/acp_run 已按该 ADR 删除。工具只在宿主声明了对应能力时可用,
// 会话 id 取自当前工具调用,脚本不能指定别的会话。

import { read, write, caps } from "ada:host"

const READ_TOOL = "host_read_file"
const WRITE_TOOL = "host_write_file"

const MAX_OUTPUT_RUNES = 32 << 10

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

type Caps = { readTextFile?: boolean; writeTextFile?: boolean }

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function result(status: string, text: string): any {
  return { status, content: [{ kind: "text", text }] }
}

function ok(text: string): any {
  return result("ok", text)
}

function denied(text: string): any {
  return result("denied", text)
}

function failed(text: string): any {
  return result("error", text)
}

// clip 按字符截断,避免切坏 UTF-8;超限时明确告诉模型输出不完整。
function clip(s: string): string {
  const chars = Array.from(s)
  if (chars.length <= MAX_OUTPUT_RUNES) return s
  return chars.slice(0, MAX_OUTPUT_RUNES).join("") + "\n(输出已截断)"
}

// failFrom 把宿主拒绝(会话/能力缺失)映射成 denied,其余按前缀记错误。
function failFrom(prefix: string, err: any): any {
  const msg = errText(err)
  if (/缺少会话|未声明|不可用/.test(msg)) return denied(msg)
  return failed(prefix + msg)
}

function currentCaps(): { caps: Caps | null; problem: string } {
  try {
    return { caps: caps() as Caps, problem: "" }
  } catch (err) {
    return { caps: null, problem: "宿主反向能力不可用: " + errText(err) }
  }
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: READ_TOOL,
      summary: "通过宿主读取文本文件(宿主视角的绝对路径)",
      readOnly: true,
      timeoutMs: 60_000,
      input: {
        type: "object",
        required: ["path"],
        properties: {
          path: { type: "string", description: "宿主视角的绝对路径" },
          line: { type: "integer", minimum: 1, description: "起始行(可选)" },
          limit: { type: "integer", minimum: 1, description: "最多行数(可选)" },
        },
      },
    },
    (args: any) => {
      const c = currentCaps()
      if (!c.caps) return denied(c.problem)
      if (!c.caps.readTextFile) return denied("宿主未声明 fs.read")
      const path = String((args && args.path) || "").trim()
      if (path === "") return failed("path 不能为空")
      const line = Number(args && args.line) > 0 ? Math.floor(Number(args.line)) : 0
      const limit = Number(args && args.limit) > 0 ? Math.floor(Number(args.limit)) : 0
      try {
        return ok(clip(String(read(path, line, limit))))
      } catch (err) {
        return failFrom("读取失败: ", err)
      }
    },
  )

  ctx.tool(
    {
      name: WRITE_TOOL,
      summary: "通过宿主写入文本文件(宿主视角的绝对路径)",
      timeoutMs: 60_000,
      input: {
        type: "object",
        required: ["path", "content"],
        properties: {
          path: { type: "string", description: "宿主视角的绝对路径" },
          content: { type: "string", description: "完整文件内容" },
        },
      },
    },
    (args: any) => {
      const c = currentCaps()
      if (!c.caps) return denied(c.problem)
      if (!c.caps.writeTextFile) return denied("宿主未声明 fs.write")
      const path = String((args && args.path) || "").trim()
      if (path === "") return failed("path 不能为空")
      const content = String((args && args.content) || "")
      try {
        return ok(String(write(path, content)))
      } catch (err) {
        return failFrom("写入失败: ", err)
      }
    },
  )
}
