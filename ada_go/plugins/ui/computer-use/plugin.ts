// computer-use 的 agent 工具：只经桌面 reverse RPC host.computer.* 调用
// 独立 computer_use 进程。接口名来自进程 hello.methods，ada_chat 不在此写死后端。

import { caps, invoke } from "ada:host"

const EXTENSION = "host.computer"
const UIA_OUTPUT_LIMIT = 16000

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

function errText(err: any): string {
  return String(err).replace(/^Error:\s*/, "")
}

function call(method: string, args: any): any {
  return invoke("host.computer." + method, args || {})
}

function withComputer(prefix: string, fn: () => any): any {
  try {
    const c: any = caps()
    if (!c || !Array.isArray(c.extensions) || c.extensions.indexOf(EXTENSION) < 0) {
      return { status: "denied", content: "当前宿主没有声明 host.computer 扩展；computer_use 独立进程不可用" }
    }
    return fn()
  } catch (err) {
    return { status: "error", content: prefix + ": " + errText(err) }
  }
}

function okText(text: string): any {
  return { status: "ok", content: text }
}

function uiaText(out: any): string {
  const text = JSON.stringify(out)
  if (text.length <= UIA_OUTPUT_LIMIT) return text
  const all: any[] = Array.isArray(out?.elements) ? out.elements : []
  let kept = all.length
  let clipped = text
  while (clipped.length > UIA_OUTPUT_LIMIT && kept > 0) {
    kept--
    clipped = JSON.stringify({
      elements: all.slice(0, kept),
      totalElements: all.length,
      truncated: true,
      note: "元素过多，仅保留前 " + kept + " 项；请减小 maxElements，或改用 computer_screenshot / 定向输入",
    })
  }
  return clipped
}

function scriptResult(out: any): any {
  const text = JSON.stringify(out)
  if (out && out.ok === false) return { status: "error", content: text }
  return okText(text)
}

export function apply(ctx: Ctx): void {
  ctx.tool(
    {
      name: "computer_displays",
      summary: "列出可用显示器、物理像素坐标与缩放比例",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => withComputer("读取显示器失败", () => okText(JSON.stringify(call("displays", {})))),
  )

  ctx.tool(
    {
      name: "computer_screenshot",
      summary: "截取显示器/区域，把图像作为图片返回给模型看；computer_use 独立进程",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          monitor: { oneOf: [{ type: "string" }, { type: "integer" }], description: "active/primary/索引，默认 active" },
          region: { type: "object", description: "相对所选显示器左上角的物理像素 {x,y,width,height}" },
          maxEdge: { type: "integer", minimum: 320, maximum: 4096, description: "长边上限，默认 1200" },
          format: { type: "string", enum: ["png", "jpeg"] },
        },
      },
    },
    (args) =>
      withComputer("截屏失败", () => {
        const a: any = args || {}
        const out = call("screenshot", {
          monitor: a.monitor ?? "active",
          region: a.region,
          maxEdge: a.maxEdge || 1200,
          format: a.format || "png",
        })
        const text =
          "截图成功：显示器 #" + String(out.monitor?.index ?? "") +
          "，原图 " + String(out.sourceWidth) + "×" + String(out.sourceHeight) +
          "，返回图片 " + String(out.imageWidth) + "×" + String(out.imageHeight) +
          "（缩放 " + String(out.scale) + "）。"
        return {
          status: "ok",
          content: [
            { kind: "text", text: text },
            { kind: "image", mimeType: out.mimeType, resource: out.imageBase64 },
          ],
          details: {
            display: out.monitor,
            sourceWidth: out.sourceWidth,
            sourceHeight: out.sourceHeight,
            scale: out.scale,
            imageWidth: out.imageWidth,
            imageHeight: out.imageHeight,
            bytes: String(out.imageBase64 || "").length,
          },
        }
      }),
  )

  ctx.tool(
    {
      name: "computer_mouse_move",
      summary: "把真实鼠标移到屏幕坐标 x,y（物理像素，虚拟桌面坐标）",
      readOnly: false,
      input: { type: "object", required: ["x", "y"], properties: { x: { type: "integer" }, y: { type: "integer" } } },
    },
    (args) => withComputer("移动鼠标失败", () => okText(JSON.stringify(call("mouse.move", args)))),
  )

  ctx.tool(
    {
      name: "computer_mouse_click",
      summary: "点击鼠标左/右/中键，可先移动坐标，可设置次数",
      readOnly: false,
      input: {
        type: "object",
        properties: {
          x: { type: "integer" }, y: { type: "integer" },
          button: { type: "string", enum: ["left", "right", "middle"] },
          count: { type: "integer", minimum: 1, maximum: 10 },
        },
      },
    },
    (args) => withComputer("点击鼠标失败", () => okText(JSON.stringify(call("mouse.click", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_mouse_scroll",
      summary: "滚动鼠标滚轮，delta 正值向上、负值向下（默认 120）",
      readOnly: false,
      input: { type: "object", properties: { delta: { type: "integer" } } },
    },
    (args) => withComputer("滚轮失败", () => okText(JSON.stringify(call("mouse.scroll", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_keyboard_type",
      summary: "向当前前台输入目标输入文本（Unicode）",
      readOnly: false,
      input: { type: "object", required: ["text"], properties: { text: { type: "string" } } },
    },
    (args) => withComputer("键盘输入失败", () => okText(JSON.stringify(call("keyboard.type", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_keyboard_key",
      summary: "按一个键或组合键，例如 enter、tab、ctrl+c、ctrl+shift+s",
      readOnly: false,
      input: { type: "object", required: ["key"], properties: { key: { type: "string" } } },
    },
    (args) => withComputer("按键失败", () => okText(JSON.stringify(call("keyboard.key", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_uia_list",
      summary: "用 Windows UI Automation 读取可访问元素（名称/类型/坐标/路径）；输出最多约 16K 字符，先从小 maxElements 开始，确认窗口内容优先用缩小的 computer_screenshot",
      readOnly: true,
      input: { type: "object", properties: { maxElements: { type: "integer", minimum: 1, maximum: 300 } } },
    },
    (args) =>
      withComputer("读取无障碍树失败", () => {
        return okText(uiaText(call("uia.list", args || {})))
      }),
  )

  ctx.tool(
    {
      name: "computer_window_list",
      summary: "列出可见顶层窗口（hwnd/title/class/pid/屏幕矩形），用于后台窗口模式",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => withComputer("枚举窗口失败", () => okText(JSON.stringify(call("window.list", {})).slice(0, 30000))),
  )

  ctx.tool(
    {
      name: "computer_window_click",
      summary: "通过 PostMessage 向指定窗口客户区后台点击，不移动用户鼠标/不抢焦点",
      readOnly: false,
      input: {
        type: "object",
        required: ["hwnd", "x", "y"],
        properties: { hwnd: { type: "integer" }, x: { type: "integer" }, y: { type: "integer" }, button: { type: "string" } },
      },
    },
    (args) => withComputer("后台点击失败", () => okText(JSON.stringify(call("window.click", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_window_type",
      summary: "通过 PostMessage WM_CHAR 向指定窗口后台输入文本，不抢用户焦点",
      readOnly: false,
      input: {
        type: "object",
        required: ["hwnd", "text"],
        properties: { hwnd: { type: "integer" }, text: { type: "string" } },
      },
    },
    (args) => withComputer("后台输入失败", () => okText(JSON.stringify(call("window.type", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_script_run",
      summary: "顺序执行一组 computer_use 操作步骤（最多 100）并写入操作记录；method 用端点名而非工具名：displays、screenshot、mouse.move、mouse.click、keyboard.type、window.list、window.type、uia.list 等，可直接写带点名称或省略开头的 mouse./window. 等，禁止把工具名 computer_screenshot 或 computer_displays 当作 method",
      readOnly: false,
      input: {
        type: "object",
        required: ["steps"],
        properties: {
          name: { type: "string" },
          steps: {
            type: "array",
            items: {
              type: "object",
              required: ["method"],
              properties: {
                method: { type: "string", description: "端点名，如 displays、screenshot、mouse.move、keyboard.type、window.list、window.click、window.type、uia.list；不要写 computer_ 前缀的工具名或下划线" },
                params: { type: "object" },
              },
            },
          },
        },
      },
    },
    (args) => withComputer("脚本执行失败", () => scriptResult(call("script.run", args || {}))),
  )

  ctx.tool(
    {
      name: "computer_history_list",
      summary: "查看 computer_use 当前操作记录",
      readOnly: true,
      input: { type: "object", properties: { limit: { type: "integer", minimum: 1, maximum: 300 } } },
    },
    (args) => withComputer("读取操作记录失败", () => okText(JSON.stringify(call("history.list", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_script_list",
      summary: "查看 computer_use 已执行的脚本记录",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => withComputer("读取脚本失败", () => okText(JSON.stringify(call("script.list", {})))),
  )
}
