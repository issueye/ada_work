// computer-use 的 agent 工具：只经桌面 reverse RPC host.computer.* 调用
// 独立 computer_use 进程。接口名来自进程 hello.methods，ada_chat 不在此写死后端。

import { caps, invoke } from "ada:host"
import { errText, ok as okText } from "ada:tool"

const EXTENSION = "host.computer"
const UIA_OUTPUT_LIMIT = 16000

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

function call(method: string, args: any): any {
  // manual 是操作界面手动接管的标记：机器人工具参数里混入 manual:true
  // 会绕过接管锁，这里统一剥掉，工具调用永远算机器人操作。
  const clean: any = args && typeof args === "object" ? { ...args } : {}
  delete clean.manual
  return invoke("host.computer." + method, clean)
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
      summary: "列出可用显示器、物理像素坐标与缩放比例（虚拟/交互后端共用显示器布局）",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => withComputer("读取显示器失败", () => okText(JSON.stringify(call("displays", {})))),
  )

  ctx.tool(
    {
      name: "computer_desktop_status",
      summary: "查看 computer_use 当前桌面后端：默认 virtual 私有 Desktop（private-desktop）或 interactive 用户桌面；返回桌面名、运行中的应用/窗口、活动窗口与虚拟指针位置；takeover:true 表示用户正在手动接管，此时写操作会被拒绝，先等用户退出接管",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => withComputer("读取桌面后端状态失败", () => okText(JSON.stringify(call("desktop.status", {})))),
  )

  ctx.tool(
    {
      name: "computer_app_launch",
      summary: "在私有虚拟桌面中启动 GUI 应用并等待窗口出现：默认 virtual 后端把应用放进独立 Desktop + Job Object，只在虚拟桌面显示/抢焦点，不操作用户真实桌面；返回 pid、hwnd、标题与 desktopName。之后用 computer_screenshot / computer_uia_list / keyboard / mouse 操作。仅 virtual 模式可用，interactive 模式会报错",
      readOnly: false,
      input: {
        type: "object",
        required: ["path"],
        properties: {
          path: { type: "string", description: "可执行文件路径或 PATH 中的名称，如 notepad.exe" },
          args: { type: "array", items: { type: "string" }, description: "命令行参数数组，不含可执行文件本身" },
          cwd: { type: "string", description: "工作目录，默认继承 computer_use" },
          waitMs: { type: "integer", minimum: 0, maximum: 30000, description: "等待第一个可见窗口的毫秒数，默认 4000；0 表示不等待" },
          maximize: { type: "boolean", description: "窗口出现后最大化" },
        },
      },
    },
    (args) =>
      withComputer("启动虚拟桌面应用失败", () => {
        const a: any = args || {}
        const out = call("app.launch", {
          path: a.path,
          args: a.args || [],
          cwd: a.cwd || "",
          waitMs: a.waitMs ?? 4000,
          maximize: a.maximize === true,
        })
        return okText(JSON.stringify(out))
      }),
  )

  ctx.tool(
    {
      name: "computer_desktop_reset",
      summary: "终止私有虚拟桌面 Job 中的全部应用，清空虚拟指针/活动窗口/会话记录并解绑旧 Job；Desktop 对象可复用，下一次 computer_app_launch 会重新启动干净会话。只影响私有桌面，不影响用户真实桌面上的程序",
      readOnly: false,
      input: { type: "object", properties: {} },
    },
    () => withComputer("重置虚拟桌面失败", () => okText(JSON.stringify(call("desktop.reset", {})))),
  )

  ctx.tool(
    {
      name: "computer_screenshot",
      summary: "截取当前后端屏幕/区域并返回图片：默认 virtual 用 PrintWindow 合成私有 Desktop 中的应用窗口，不截取用户真实屏幕；interactive 才是用户真实桌面。亮度和空白区域取决于应用是否响应 PrintWindow",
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
      summary: "移动指针到屏幕坐标 x,y：默认 virtual 只更新虚拟指针并向私有桌面命中窗口投递 WM_MOUSEMOVE，不移动用户真实光标；interactive 才移动真实鼠标",
      readOnly: false,
      input: { type: "object", required: ["x", "y"], properties: { x: { type: "integer" }, y: { type: "integer" } } },
    },
    (args) => withComputer("移动鼠标失败", () => okText(JSON.stringify(call("mouse.move", args)))),
  )

  ctx.tool(
    {
      name: "computer_mouse_click",
      summary: "点击鼠标左/右/中键，可带屏幕坐标 x/y，可设置次数；virtual 只向私有桌面中命中测试到的窗口/子控件定向 PostMessage，不移动真实光标、不抢用户焦点；不带坐标时使用虚拟指针位置",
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
      summary: "滚动鼠标滚轮，delta 正值向上、负值向下（默认 120）；virtual 在虚拟指针处向私有桌面控件投递 WM_MOUSEWHEEL，不移动真实光标",
      readOnly: false,
      input: { type: "object", properties: { delta: { type: "integer" } } },
    },
    (args) => withComputer("滚轮失败", () => okText(JSON.stringify(call("mouse.scroll", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_keyboard_type",
      summary: "输入 Unicode 文本：默认 virtual 用 WM_CHAR 定向发给私有 Desktop 活动窗口的输入控件（先 computer_app_launch 启动应用；可用 mouse_click 指定输入控件），不注入用户键盘；interactive 才向真实前台 SendInput",
      readOnly: false,
      input: { type: "object", required: ["text"], properties: { text: { type: "string" } } },
    },
    (args) => withComputer("键盘输入失败", () => okText(JSON.stringify(call("keyboard.type", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_keyboard_key",
      summary: "按一个键：enter/tab/backspace/delete/esc/方向键/home/end/pageup/pagedown/f1–f12 或单个字符。默认 virtual 轻量后端不支持 ctrl+c 等带修饰键的组合（会明确报错，不会假成功）；interactive 支持 ctrl+c、ctrl+shift+s 等组合键",
      readOnly: false,
      input: { type: "object", required: ["key"], properties: { key: { type: "string" } } },
    },
    (args) => withComputer("按键失败", () => okText(JSON.stringify(call("keyboard.key", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_uia_list",
      summary: "用 Windows UI Automation 读取可访问元素（名称/类型/坐标/路径）；默认 virtual 只读取私有 Desktop（助手也运行在该桌面），不枚举用户桌面；输出最多约 16K 字符，先从小 maxElements 开始，确认窗口内容优先用缩小的 computer_screenshot",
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
      summary: "列出可见顶层应用窗口（hwnd/title/class/pid/屏幕矩形）；默认 virtual 只返回私有 Desktop 中由 computer_app_launch 启动的应用窗口，interactive 才返回用户真实桌面窗口",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    () => withComputer("枚举窗口失败", () => okText(JSON.stringify(call("window.list", {})).slice(0, 30000))),
  )

  ctx.tool(
    {
      name: "computer_window_click",
      summary: "向指定窗口客户区后台点击，不移动真实鼠标/不抢焦点：virtual 仅接受私有 Desktop 应用的 hwnd，顶层坐标会换算成屏幕坐标并命中实际子控件；interactive 用 PostMessage 到真实桌面窗口",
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
      summary: "通过 WM_CHAR 后台输入文本：virtual 仅接受私有 Desktop 应用的 hwnd，顶层 HWND 会自动路由到输入子控件（如记事本的 RichEdit），不抢用户焦点；interactive 直接发给真实桌面窗口",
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
      name: "computer_window_focus",
      summary: "把私有虚拟桌面的活动窗口切到指定 hwnd：后续 keyboard 输入与预览聚焦跟随它；只改定向输入目标，不抢用户真实焦点。仅 virtual 模式可用",
      readOnly: false,
      input: { type: "object", required: ["hwnd"], properties: { hwnd: { type: "integer" } } },
    },
    (args) => withComputer("切换活动窗口失败", () => okText(JSON.stringify(call("window.focus", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_window_close",
      summary: "关闭私有虚拟桌面中的指定窗口（WM_CLOSE，应用可能弹保存确认对话框，也只出现在私有桌面里）。仅 virtual 模式可用",
      readOnly: false,
      input: { type: "object", required: ["hwnd"], properties: { hwnd: { type: "integer" } } },
    },
    (args) => withComputer("关闭窗口失败", () => okText(JSON.stringify(call("window.close", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_app_stop",
      summary: "停止私有虚拟桌面中由 computer_app_launch 启动的应用（按 pid 强杀，只接受已登记应用）；想让应用自己走关闭流程用 computer_window_close。仅 virtual 模式可用",
      readOnly: false,
      input: { type: "object", required: ["pid"], properties: { pid: { type: "integer" } } },
    },
    (args) => withComputer("停止应用失败", () => okText(JSON.stringify(call("app.stop", args || {})))),
  )

  ctx.tool(
    {
      name: "computer_script_run",
      summary: "顺序执行一组 computer_use 操作步骤（最多 100）并写入操作记录；method 用端点名而非工具名：desktop.status、desktop.reset、app.launch、app.stop、displays、screenshot、mouse.move、mouse.click、mouse.down、mouse.up、keyboard.type、window.list、window.type、window.focus、window.close、uia.list 等，可直接写带点名称，禁止把工具名 computer_screenshot 或 computer_displays 当作 method；virtual 模式沿用同一后端",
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
                method: { type: "string", description: "端点名，如 desktop.status、desktop.reset、app.launch、displays、screenshot、mouse.move、keyboard.type、window.list、window.click、window.type、uia.list；不要写 computer_ 前缀的工具名或下划线" },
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
