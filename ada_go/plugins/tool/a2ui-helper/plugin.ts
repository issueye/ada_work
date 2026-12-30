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
  // Chart 是宿主扩展组件(A2UI Basic catalog 无图表):bar/line/pie/donut。
  "Chart",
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


// 模型产出形态归一:真机实测模型常把 options 写成字符串数组、label
// 写成 {text}/{name} 对象、CheckBox 用 text/checked 别名,渲染器按
// 规范 {label,value} 取值就会显示 undefined/[object Object]。下发前
// 在此归一成规范形态;归一不了的给可操作错误让模型修正,不下发坏界面。
const COMPONENT_ALIASES: Record<string, string> = {
  Checkbox: "CheckBox", checkbox: "CheckBox",
  TextInput: "TextField", Input: "TextField", Textarea: "TextField",
  Select: "ChoicePicker", Dropdown: "ChoicePicker", RadioGroup: "ChoicePicker",
  Radio: "ChoicePicker", MultiSelect: "ChoicePicker",
  BarChart: "Chart", ColumnChart: "Chart", LineChart: "Chart",
  AreaChart: "Chart", PieChart: "Chart", DonutChart: "Chart",
  DoughnutChart: "Chart", RingChart: "Chart",
}
const CHART_ALIAS_VARIANT: Record<string, string> = {
  BarChart: "bar", ColumnChart: "bar", LineChart: "line",
  AreaChart: "line", PieChart: "pie", DonutChart: "donut",
  DoughnutChart: "donut", RingChart: "donut",
}
function isDynamic(v: any): boolean { return isObj(v) && ("@path" in v || "@call" in v) }
// scalarText 把标量/包装对象({label|text|name|title|value: 标量})解成
// 字符串;动态绑定原样返回;解不出返回 undefined。
function scalarText(v: any): any {
  if (typeof v === "string") return v
  if (typeof v === "number" || typeof v === "boolean") return String(v)
  if (isDynamic(v)) return v
  if (isObj(v)) {
    for (const k of ["label", "text", "name", "title", "value"]) {
      if (k in v) { const got = scalarText(v[k]); if (got !== undefined && got !== "") return got }
    }
  }
  return undefined
}
function normalizeOption(o: any, where: string): any {
  if (typeof o === "string" || typeof o === "number" || typeof o === "boolean") {
    return { label: String(o), value: o }
  }
  if (!isObj(o) || isDynamic(o)) {
    throw new Error(where + " 形态无法识别,请用字符串或 {\"label\":\"显示名\",\"value\":\"值\"}")
  }
  let value = o.value !== undefined ? o.value : (o.id !== undefined ? o.id : o.key)
  let label = scalarText(o.label !== undefined ? o.label : (o.text !== undefined ? o.text : (o.name !== undefined ? o.name : o.title)))
  if (label === undefined && (typeof value === "string" || typeof value === "number" || typeof value === "boolean")) label = String(value)
  if (value === undefined && typeof label === "string") value = label
  if (label === undefined || label === "" || value === undefined ||
      !(typeof value === "string" || typeof value === "number" || typeof value === "boolean")) {
    throw new Error(where + " 缺少可显示的 label 或标量 value,请用 {\"label\":\"显示名\",\"value\":\"值\"} 或字符串")
  }
  const out: any = { label, value }
  const desc = scalarText(o.description)
  if (typeof desc === "string" && desc !== "") out.description = desc
  return out
}

// Chart 数据归一:模型常见形态五花八门(数字数组/{label,value} 数组/
// {labels,datasets}/对象映射/series),下发前统一成规范形态
// {labels: string[], series: [{name, values: number[]}]};data 是
// @path/@call 动态绑定时原样保留,渲染期按同一口径归一。
const MAX_CHART_POINTS = 60
const MAX_CHART_SERIES = 6
function chartNumber(v: any, where: string): number {
  const n = typeof v === "string" && v.trim() !== "" ? Number(v) : v
  if (typeof n !== "number" || !Number.isFinite(n)) {
    throw new Error(where + " 必须是有限数字,实际: " + clip(JSON.stringify(v), 60))
  }
  return n
}
function chartLabel(v: any, fallback: string): string {
  const got = scalarText(v)
  return typeof got === "string" && got !== "" ? got : fallback
}
// normalizeChartData 把字面量数据归一;空数据返回空规范形态(渲染期
// 明示空态),形态无法识别/超限/饼图负数抛可操作错误。
function normalizeChartData(raw: any, variant: string, where: string): any {
  const empty = { labels: [], series: [] }
  if (raw === undefined || raw === null) return empty
  let labels: string[] = []
  let series: any[] = []
  const fromPoints = (points: any[], name: string): any => {
    const vals: number[] = []
    points.forEach((pt, i) => {
      if (typeof pt === "number" || typeof pt === "string") {
        vals.push(chartNumber(pt, where + "[" + i + "]"))
        if (labels.length <= i) labels.push(String(i + 1))
      } else if (isObj(pt)) {
        const v = pt.value !== undefined ? pt.value : (pt.y !== undefined ? pt.y :
          (pt.amount !== undefined ? pt.amount : pt.count))
        vals.push(chartNumber(v, where + "[" + i + "].value"))
        const lab = chartLabel(pt.label !== undefined ? pt.label :
          (pt.name !== undefined ? pt.name : (pt.x !== undefined ? pt.x : pt.category)), String(i + 1))
        if (labels.length <= i) labels.push(lab)
      } else {
        throw new Error(where + "[" + i + "] 形态无法识别,请用数字或 {\"label\":\"甲\",\"value\":10}")
      }
    })
    return { name, values: vals }
  }
  if (Array.isArray(raw)) {
    if (raw.length === 0) return empty
    // [{name, data:[...]}] 多系列形态与 [{label,value}] 点形态靠
    // 首项有没有 data/values 数组区分。
    const first = raw[0]
    if (isObj(first) && (Array.isArray(first.data) || Array.isArray(first.values))) {
      series = raw.map((sr, i) => {
        if (!isObj(sr)) throw new Error(where + " 的 series[" + i + "] 必须是对象")
        return fromPoints(sr.data !== undefined ? sr.data : sr.values,
          chartLabel(sr.name !== undefined ? sr.name : sr.label, "系列 " + (i + 1)))
      })
    } else {
      series = [fromPoints(raw, "数值")]
    }
  } else if (isObj(raw)) {
    const rawLabels = raw.labels !== undefined ? raw.labels : raw.categories
    if (Array.isArray(rawLabels)) labels = rawLabels.map((x, i) => chartLabel(x, String(i + 1)))
    const rawSeries = raw.series !== undefined ? raw.series : raw.datasets
    if (Array.isArray(rawSeries)) {
      series = rawSeries.map((sr, i) => {
        if (!isObj(sr)) throw new Error(where + " 的 series[" + i + "] 必须是对象")
        const pts = sr.data !== undefined ? sr.data : sr.values
        if (!Array.isArray(pts)) throw new Error(where + " 的 series[" + i + "] 缺少 data/values 数组")
        return fromPoints(pts, chartLabel(sr.name !== undefined ? sr.name : sr.label, "系列 " + (i + 1)))
      })
    } else if (Array.isArray(raw.values) || Array.isArray(raw.data)) {
      series = [fromPoints(raw.values !== undefined ? raw.values : raw.data, "数值")]
    } else {
      // 对象映射 {甲: 10, 乙: 20}。
      const keys = Object.keys(raw)
      if (keys.length === 0) return empty
      labels = keys
      series = [{ name: "数值", values: keys.map((k) => chartNumber(raw[k], where + "." + k)) }]
    }
  } else {
    throw new Error(where + " 形态无法识别,请用 [{label,value}]、{labels,series:[{name,data}]} 或 {\"@path\":\"/stats\"}")
  }
  if (series.length > MAX_CHART_SERIES) {
    throw new Error(where + " 系列数超限: " + series.length + " > " + MAX_CHART_SERIES)
  }
  const points = Math.max(labels.length, ...series.map((sr) => sr.values.length), 0)
  if (points > MAX_CHART_POINTS) {
    throw new Error(where + " 数据点超限: " + points + " > " + MAX_CHART_POINTS + ",请先聚合")
  }
  while (labels.length < points) labels.push(String(labels.length + 1))
  labels = labels.slice(0, points)
  for (const sr of series) {
    while (sr.values.length < points) sr.values.push(0)
    sr.values = sr.values.slice(0, points)
  }
  if ((variant === "pie" || variant === "donut")) {
    // 饼/环只取第一系列;负数与全零无法成图,明示拒绝让模型修正。
    series = series.slice(0, 1)
    if (series.length > 0 && series[0].values.some((v: number) => v < 0)) {
      throw new Error(where + " 饼/环图数值不能为负,请改用 bar 或修正数据")
    }
    if (series.length > 0 && series[0].values.every((v: number) => v === 0)) {
      throw new Error(where + " 饼/环图数值全为 0 无法成图,请给真实数据或改用 bar")
    }
  }
  return { labels, series }
}
function normalizeChart(c: any): void {
  const rawVariant = String(c.variant !== undefined ? c.variant :
    (c.chartType !== undefined ? c.chartType : (c.type !== undefined ? c.type : "bar"))).toLowerCase()
  const variantMap: Record<string, string> = {
    bar: "bar", column: "bar", line: "line", area: "line",
    pie: "pie", donut: "donut", doughnut: "donut", ring: "donut",
  }
  const variant = variantMap[rawVariant]
  if (!variant) {
    throw new Error("Chart " + c.id + " 的 variant 不支持: " + clip(rawVariant, 40) +
      ",请用 bar/line/pie/donut")
  }
  c.variant = variant
  const raw = c.data !== undefined ? c.data :
    (c.series !== undefined ? c.series :
      (c.items !== undefined ? c.items :
        (c.values !== undefined ? c.values : c.points)))
  if (raw === undefined) {
    throw new Error("Chart " + c.id + " 缺少 data,请给 [{label,value}]、{labels,series} 或 {\"@path\":\"/stats\"}")
  }
  if (!isDynamic(raw)) c.data = normalizeChartData(raw, variant, "Chart " + c.id + " 的 data")
  else c.data = raw
  delete c.series; delete c.items; delete c.values; delete c.points
  delete c.chartType; delete c.type
  const h = Number(c.height)
  c.height = Number.isFinite(h) && h > 0 ? Math.max(140, Math.min(360, Math.round(h))) : 220
  c.showLegend = c.showLegend !== false && c.legend !== false
  c.showValues = c.showValues !== undefined ? !!c.showValues : variant !== "line"
  delete c.legend
}

function normalizeComponent(c: any): void {
  if (!isObj(c)) return
  if (typeof c.component === "string" && COMPONENT_ALIASES[c.component]) {
    if (CHART_ALIAS_VARIANT[c.component] && c.variant === undefined) c.variant = CHART_ALIAS_VARIANT[c.component]
    c.component = COMPONENT_ALIASES[c.component]
  }
  if (c.component === "Chart") normalizeChart(c)
  // label 别名与包装对象统一:label 缺失时认 text/title/name(CheckBox/
  // TextField/ChoicePicker/Slider 常见),label 是对象时解包。
  if (c.component !== "Text" && c.component !== "Button") {
    if (c.label === undefined) c.label = c.text !== undefined ? c.text : (c.title !== undefined ? c.title : c.name)
    if (c.label !== undefined) {
      const got = scalarText(c.label)
      if (got === undefined) throw new Error("组件 " + c.id + " 的 label 形态无法识别,请用字符串")
      c.label = got
    }
  }
  if (c.component === "Text" && c.text !== undefined) {
    const got = scalarText(c.text)
    if (got === undefined) throw new Error("组件 " + c.id + " 的 text 形态无法识别,请用字符串")
    c.text = got
  }
  if (c.component === "Button") {
    const raw = c.text !== undefined ? c.text : (c.label !== undefined ? c.label : c.title)
    if (raw !== undefined) {
      const got = scalarText(raw)
      if (got === undefined) throw new Error("Button " + c.id + " 的 text 形态无法识别,请用字符串")
      c.text = got
    }
    if (c.variant === "primary" || c.variant === "contained") c.primary = true
  }
  if (c.component === "TextField" && c.placeholder !== undefined) {
    const got = scalarText(c.placeholder)
    if (got !== undefined) c.placeholder = got
  }
  // value 别名:CheckBox 的 checked、通用 selected/model/bind。
  if (c.value === undefined) {
    for (const k of ["checked", "selected", "model", "bind", "modelValue"]) {
      if (c[k] !== undefined) { c.value = c[k]; break }
    }
  }
  if (c.component === "ChoicePicker") {
    let options = c.options !== undefined ? c.options : (c.choices !== undefined ? c.choices : c.items)
    if (typeof options === "string") options = options.split(/[,，\n]/).map((x: string) => x.trim()).filter((x: string) => x !== "")
    if (isObj(options)) options = Object.keys(options).map((k) => ({ label: options[k], value: k }))
    if (!Array.isArray(options) || options.length === 0) {
      throw new Error("ChoicePicker " + c.id + " 缺少 options,请给非空数组,如 [\"上午\",\"下午\"] 或 [{\"label\":\"上午\",\"value\":\"am\"}]")
    }
    c.options = options.map((o: any, i: number) => normalizeOption(o, "ChoicePicker " + c.id + " 的 options[" + i + "]"))
    const seen = new Set<string>()
    for (const o of c.options) {
      const k = typeof o.value + ":" + String(o.value)
      if (seen.has(k)) throw new Error("ChoicePicker " + c.id + " 的 options value 重复: " + String(o.value) + ",请给每个选项唯一 value")
      seen.add(k)
    }
    if (c.multiple === undefined) {
      c.multiple = c.multiSelect === true || c.multi === true ||
        c.selectionMode === "multiple" || c.variant === "checkbox" || c.variant === "multi"
    }
  }
  if (c.component === "Tabs" && Array.isArray(c.tabs)) {
    for (const t of c.tabs) {
      if (isObj(t)) { const got = scalarText(t.title !== undefined ? t.title : t.label); if (got !== undefined) t.title = got }
    }
  }
}
// dedupeTitle 处理标题重复:弹窗标题已展示时,正文里同文案的标题
// Text 不再渲染(真机截图标题出现两遍);title 缺失时把首个标题 Text
// 提升为弹窗标题并同样去掉正文那份。只动第一个命中的标题组件。
function dedupeTitle(title: string, components: any[]): string {
  for (const c of components) {
    if (!isObj(c) || c.component !== "Text" || c.id === "root") continue
    const text = typeof c.text === "string" ? c.text.trim() : ""
    if (text === "") continue
    const heading = typeof c.variant === "string" && /^h[1-4]$/.test(c.variant)
    if (title !== "" && text !== title) continue
    if (title === "" && !heading) continue
    if (title === "") title = text
    for (const p of components) {
      if (isObj(p) && Array.isArray(p.children)) p.children = p.children.filter((id: any) => id !== c.id)
    }
    components.splice(components.indexOf(c), 1)
    break
  }
  return title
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
  // 深拷贝后归一,不改模型原始入参对象。
  const normalized = JSON.parse(JSON.stringify(components))
  for (const c of normalized) normalizeComponent(c)
  const finalTitle = dedupeTitle(title, normalized)
  const dataModel = isObj(args && args.dataModel) ? args.dataModel : {}
  const payload = JSON.stringify({ components: normalized, dataModel })
  if (payload.length > MAX_PAYLOAD_BYTES) throw new Error("载荷超限: " + payload.length + " > " + MAX_PAYLOAD_BYTES + " 字节")
  checkDynamic(dataModel, "dataModel", 0)

  const byId = new Map<string, any>()
  for (const c of normalized) {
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
  for (const c of normalized) {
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
  return { surfaceId, title: finalTitle, components: normalized, dataModel }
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
    summary: "渲染一个 A2UI v1.0 声明式界面(表单/卡片/列表/图表)给用户并等待其动作:扁平 id 组件 + dataModel 两向绑定,用户点 Button 后回送 action 与 dataModel 快照。简单提问优先 ask_user",
    timeoutMs: MAX_TIMEOUT_MS + 30_000,
    input: {
      type: "object", required: ["surfaceId", "components"],
      properties: {
        surfaceId: { type: "string", minLength: 1, description: "界面 id(本次调用内唯一即可)" },
        title: { type: "string", description: "弹窗标题" },
        components: {
          type: "array", minItems: 1, maxItems: MAX_COMPONENTS,
          description: "扁平组件列表,每项 {id, component, ...props},必须含 id=root;component 限 Text/Image/Icon/Row/Column/List/Card/Tabs/Divider/Button/CheckBox/TextField/ChoicePicker/Slider/Chart(宿主扩展:variant bar/line/pie/donut,data 为 [{label,value}]、{labels,series:[{name,data}]} 或 {\"@path\":\"/stats\"});children 为 id 数组或模板 {path, componentId};动态值 {\"@path\":\"/form/name\"} 或 {\"@call\":\"required\",\"args\":{...}};ChoicePicker options 用 [{label,value}] 或字符串数组;校验 @checks:[{condition,message}]",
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
