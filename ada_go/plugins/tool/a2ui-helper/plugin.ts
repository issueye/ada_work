// a2ui-helper:A2UI v1.0 声明式界面工具(TS 后端,渲染由同插件
// ui/A2uiSurface.tsx 在桌面 dialog.layer 承担)。
//
// 模型产出按不可信输入处理:下发前在本文件做 catalog/函数白名单、
// id 唯一与引用存在、限额、@path/@call 形态校验,任一不过明示拒绝
// 不下发。通道走 ada:host invoke("a2ui.render"),会话归属由桥自动
// 补 sessionId、宿主按会话绑定定机器人与轮次,模型不能伪造。
// 协议映射与未覆盖面见 docs/a2ui.md;只读规范自研,不搬上游实现。

import { caps, invoke } from "ada:host"
import { errText, ok, fail, denied, clip } from "ada:tool"

const TOOL = "a2ui_render"
const EXTENSION = "a2ui"
const DEFAULT_TIMEOUT_MS = 300_000
const MAX_TIMEOUT_MS = 900_000
const MAX_COMPONENTS = 200
const MAX_DEPTH = 12
const MAX_PAYLOAD_BYTES = 256 * 1024
const MAX_DATA_DEPTH = 8
const MAX_PATH_LEN = 200
const MAX_REGEX_LEN = 200

// MVP 支持的 Basic catalog 子集;规范其余 4 个明示不支持,不静默丢弃。
const SUPPORTED = new Set([
  "Text", "Image", "Icon", "Row", "Column", "List", "Card", "Tabs",
  "Divider", "Button", "CheckBox", "TextField", "ChoicePicker", "Slider",
])
const UNSUPPORTED = new Set(["Video", "AudioPlayer", "Modal", "DateTimeInput"])
// @call 白名单纯函数;规范其余函数(length/numeric/formatNumber/
// formatCurrency/formatDate/pluralize/openUrl)未覆盖,校验期拒绝。
const FUNCTIONS = new Set(["required", "email", "regex", "formatString", "and", "or", "not", "@index"])

type Ctx = { log: (m: string) => void; tool: (spec: any, h: (a: any) => any) => void }

function isObj(v: any): boolean { return v !== null && typeof v === "object" && !Array.isArray(v) }

// checkPath 校验 @path 形态:绝对路径 /a/b/0 或模板内相对路径 a/b;
// 只认安全字符集,拒绝 .. 与空段,防路径穿越式写法混进数据模型。
function checkPath(p: any, where: string): void {
  if (typeof p !== "string" || p === "" || p.length > MAX_PATH_LEN) {
    throw new Error(where + " 的 @path 必须是非空字符串(≤" + MAX_PATH_LEN + " 字符)")
  }
  if (!/^\/?[A-Za-z0-9_][A-Za-z0-9_./-]*$/.test(p) || p.indexOf("..") >= 0 || p.indexOf("//") >= 0) {
    throw new Error(where + " 的 @path 形态非法: " + clip(p, 80))
  }
}

// checkRegex 是 regex 函数的安全子集:限长、拒反向引用与嵌套量词
// ((a+)+ 形态),防模型给的模式在渲染器里 ReDoS 卡死 UI 线程。
function checkRegex(pat: any, where: string): void {
  if (typeof pat !== "string" || pat === "" || pat.length > MAX_REGEX_LEN) {
    throw new Error(where + " 的 regex 模式必须是非空字符串(≤" + MAX_REGEX_LEN + " 字符)")
  }
  if (/\\[1-9]/.test(pat) || /\([^)]*[+*]\)[+*]/.test(pat)) {
    throw new Error(where + " 的 regex 超出安全子集(反向引用/嵌套量词不接受)")
  }
  try { new RegExp(pat) } catch (e) { throw new Error(where + " 的 regex 无法编译: " + errText(e)) }
}

// checkDynamic 递归校验一个 prop 值里的 @path/@call 绑定形态。
function checkDynamic(v: any, where: string, depth: number): void {
  if (depth > MAX_DATA_DEPTH) throw new Error(where + " 嵌套过深(>" + MAX_DATA_DEPTH + ")")
  if (Array.isArray(v)) { for (const x of v) checkDynamic(x, where, depth + 1); return }
  if (!isObj(v)) return
  if ("@path" in v) { checkPath(v["@path"], where); return }
  if ("@call" in v) {
    const fn = v["@call"]
    if (typeof fn !== "string" || !FUNCTIONS.has(fn)) {
      throw new Error(where + " 的 @call 函数不在白名单: " + clip(String(fn), 60) +
        "(支持 required/email/regex/formatString/and/or/not/@index)")
    }
    const args = isObj(v.args) ? v.args : {}
    if (fn === "regex") checkRegex(args.pattern, where)
    if (fn === "formatString" && typeof args.template !== "string") {
      throw new Error(where + " 的 formatString 需要 args.template 字符串")
    }
    checkDynamic(args, where, depth + 1)
    return
  }
  for (const k of Object.keys(v)) checkDynamic(v[k], where, depth + 1)
}

// childRefs 收集一个组件引用的子组件 id(children 静态列表/模板、
// child、Tabs 的 tabs[].child),供引用存在与深度/环校验。
function childRefs(c: any): string[] {
  const out: string[] = []
  const pushList = (v: any) => {
    if (Array.isArray(v)) { for (const x of v) if (typeof x === "string") out.push(x) }
    else if (isObj(v) && typeof v.componentId === "string") out.push(v.componentId)
  }
  pushList(c.children)
  if (typeof c.child === "string") out.push(c.child)
  if (Array.isArray(c.tabs)) for (const t of c.tabs) if (isObj(t) && typeof t.child === "string") out.push(t.child)
  return out
}

// validateSurface 做下发前全量校验;通过返回归一后的入参,不过抛错
// 带可操作原因(模型可据此修正后重试)。
function validateSurface(args: any): any {
  const surfaceId = String((args && args.surfaceId) || "").trim()
  if (surfaceId === "" || surfaceId.length > 80) throw new Error("surfaceId 必须是非空字符串(≤80 字符)")
  const title = String((args && args.title) || "").trim()
  const components = args && args.components
  if (!Array.isArray(components) || components.length === 0) throw new Error("components 必须是非空数组(扁平 id 组件列表)")
  if (components.length > MAX_COMPONENTS) throw new Error("组件数超限: " + components.length + " > " + MAX_COMPONENTS)
  const dataModel = isObj(args && args.dataModel) ? args.dataModel : {}
  const payload = JSON.stringify({ components, dataModel })
  if (payload.length > MAX_PAYLOAD_BYTES) throw new Error("载荷超限: " + payload.length + " > " + MAX_PAYLOAD_BYTES + " 字节")
  checkDynamic(dataModel, "dataModel", 0)

  const byId = new Map<string, any>()
  for (const c of components) {
    if (!isObj(c) || typeof c.id !== "string" || c.id === "") throw new Error("每个组件必须有非空字符串 id")
    if (byId.has(c.id)) throw new Error("组件 id 重复: " + c.id)
    if (typeof c.component !== "string" || c.component === "") throw new Error("组件 " + c.id + " 缺少 component 类型")
    if (UNSUPPORTED.has(c.component)) {
      throw new Error("组件 " + c.id + " 的类型 " + c.component + " 在 MVP 未支持(Video/AudioPlayer/Modal/DateTimeInput 未覆盖,见 docs/a2ui.md)")
    }
    if (!SUPPORTED.has(c.component)) throw new Error("组件 " + c.id + " 的类型不在 Basic catalog 白名单: " + clip(c.component, 60))
    byId.set(c.id, c)
  }
  if (!byId.has("root")) throw new Error("缺少根组件: 必须有一个 id 为 root 的组件")
  for (const c of components) {
    for (const ref of childRefs(c)) {
      if (!byId.has(ref)) throw new Error("组件 " + c.id + " 引用的子组件不存在: " + ref)
    }
    // ChildList 模板的 path 同样过 @path 形态校验。
    if (isObj(c.children) && "path" in c.children) checkPath(c.children.path, "组件 " + c.id + " 的模板")
    // @checks 必须是 [{condition, message}],condition 过动态校验。
    if ("@checks" in c) {
      if (!Array.isArray(c["@checks"])) throw new Error("组件 " + c.id + " 的 @checks 必须是数组")
      for (const chk of c["@checks"]) {
        if (!isObj(chk) || !("condition" in chk)) throw new Error("组件 " + c.id + " 的 @checks 每项需要 condition")
        checkDynamic(chk.condition, "组件 " + c.id + " 的 @checks", 0)
      }
    }
    if (c.component === "Button" && c.action !== undefined) {
      if (!isObj(c.action) || typeof c.action.name !== "string" || !/^[A-Za-z0-9_.-]{1,80}$/.test(c.action.name)) {
        throw new Error("Button " + c.id + " 的 action.name 必须是 [A-Za-z0-9_.-] 形态(≤80 字符)")
      }
    }
    checkDynamic(c, "组件 " + c.id, 0)
  }
  // 深度与环:从 root DFS,模板引用按一层计(运行时逐项展开不加深)。
  const visiting = new Set<string>()
  const walk = (id: string, depth: number): void => {
    if (depth > MAX_DEPTH) throw new Error("组件树过深(>" + MAX_DEPTH + " 层),在 " + id + " 处超限")
    if (visiting.has(id)) throw new Error("组件引用成环: " + id)
    visiting.add(id)
    for (const ref of childRefs(byId.get(id))) walk(ref, depth + 1)
    visiting.delete(id)
  }
  walk("root", 1)
  return { surfaceId, title, components, dataModel }
}

function timeoutOf(sec: any): number {
  const n = Number(sec)
  if (!Number.isFinite(n) || n <= 0) return DEFAULT_TIMEOUT_MS
  return Math.min(Math.floor(n) * 1000, MAX_TIMEOUT_MS)
}

// ensureExtension 返回 null 表示宿主声明了 a2ui 扩展;否则给拒绝原因。
function ensureExtension(): string | null {
  try {
    const c = caps() as any
    if (!c || !Array.isArray(c.extensions) || c.extensions.indexOf(EXTENSION) < 0) {
      return "宿主没有声明 a2ui 扩展(需要桌面宿主渲染,headless/网关未覆盖)"
    }
    return null
  } catch (err) {
    return "RPC client 不可用: " + errText(err)
  }
}

export function apply(ctx: Ctx): void {
  ctx.tool({
    name: TOOL,
    summary: "渲染一个 A2UI v1.0 声明式界面(表单/卡片/列表)给用户并等待其动作:扁平 id 组件 + dataModel 两向绑定,用户点 Button 后回送 action 与 dataModel 快照。简单提问优先 ask_user",
    timeoutMs: MAX_TIMEOUT_MS + 30_000,
    input: {
      type: "object", required: ["surfaceId", "components"],
      properties: {
        surfaceId: { type: "string", minLength: 1, description: "界面 id(本次调用内唯一即可)" },
        title: { type: "string", description: "弹窗标题" },
        components: {
          type: "array", minItems: 1, maxItems: MAX_COMPONENTS,
          description: "扁平组件列表,每项 {id, component, ...props},必须含 id=root;component 限 Text/Image/Icon/Row/Column/List/Card/Tabs/Divider/Button/CheckBox/TextField/ChoicePicker/Slider;children 为 id 数组或模板 {path, componentId};动态值 {\"@path\":\"/form/name\"} 或 {\"@call\":\"required\",\"args\":{...}};校验 @checks:[{condition,message}]",
          items: { type: "object", required: ["id", "component"] },
        },
        dataModel: { type: "object", description: "初始数据模型;输入组件 value 用 @path 两向绑定到这里" },
        timeoutSeconds: { type: "integer", minimum: 1, maximum: 900 },
      },
    },
  }, (args: any) => {
    let surface: any
    try { surface = validateSurface(args) } catch (e) { return fail(errText(e)) }
    const problem = ensureExtension()
    if (problem !== null) return denied(problem)
    try {
      const out = invoke("a2ui.render", {
        surfaceId: surface.surfaceId, title: surface.title,
        components: surface.components, dataModel: surface.dataModel,
        timeoutMs: timeoutOf(args && args.timeoutSeconds),
      }) as any
      if (!out || out.outcome === "cancelled") return denied("用户取消了界面(未发出动作)")
      if (out.outcome === "timeout") return { status: "timeout", content: "等待用户操作界面超时,界面已关闭" }
      if (out.outcome !== "action") return fail("宿主返回了未知结果: " + clip(JSON.stringify(out), 200))
      const action = isObj(out.action) ? out.action : {}
      return ok("用户动作: " + String(action.name || "") +
        (action.sourceComponentId ? "(来源组件 " + String(action.sourceComponentId) + ")" : "") +
        "\ncontext: " + clip(JSON.stringify(action.context || {}), 2000) +
        "\ndataModel: " + clip(JSON.stringify(out.dataModel || {}), 8000))
    } catch (e) {
      const m = errText(e)
      if (/超时/.test(m)) return { status: "timeout", content: m }
      if (/取消|未声明|不支持扩展|不可用|未实现|EUNIMPLEMENTED|EDENIED/i.test(m)) return denied(m)
      return fail(m)
    }
  })
}
