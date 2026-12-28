// plugin-helper 的 TS 实现:给模型一组「看插件、生成插件、改 preset」的工具。
//
// 归属与边界:
//   - 它是 tool 插件,只把文件操作与 JSON 编辑包成工具,不实现装载/校验机制;
//   - 文件读写全部走 `ada:fs`(fs seam 的装饰器链),因此 fs-sandbox / workspace-guard
//     仍然决定「能不能写、写到哪」;
//   - **只生成运行期可装载形态**:tool/fullstack/ui/assets 四种骨架在 scaffold.ts+templates.ts,生成即装配;
//     Go 插件要注册进 builtins 并重新编译,不在本工具范围(只读体检仍可看它的清单)。
import { read, write, list } from "ada:fs"
import { registerActivateTool } from "./activate.ts"
import { dirsOf, planScaffold } from "./scaffold.ts"
import {
  classifyTarget,
  levelLabel,
  misplacedPlugins,
  misplacedText,
  resolvePresetDir,
} from "./placement.ts"

type ToolSpec = {
  name: string
  summary?: string
  input?: Record<string, unknown>
  readOnly?: boolean
  timeoutMs?: number
}

type ToolResult = {
  status?: "ok" | "denied" | "error" | "timeout"
  content?: string
  details?: unknown
}

type Ctx = {
  log: (msg: string) => void
  tool: (spec: ToolSpec, handler: (args: any) => ToolResult) => void
}

type Entry = { Path: string; Name: string; Kind: string; Size: number }
type Manifest = {
  id?: string
  name?: string
  version?: string
  kind?: string
  entry?: string
  artifact?: string
  inject?: { required?: string[]; optional?: string[] }
  provide?: string[]
  config?: Record<string, unknown>
  disabled?: boolean
  [key: string]: unknown
}

// PLUGIN_GUIDE 是给模型的插件规范(plugin_guide 原样返回,scaffold 的 README 也引用)。
// 用「行数组 + join」而不是模板字符串:正文里要写 Markdown 代码围栏(反引号)。
const PLUGIN_GUIDE = [
  "# ada 插件编写规范 v3",
  "",
  "新建插件第一步必须调 plugin_scaffold(选 shape 形态与 level 等级落点)生成骨架,只改生成物;",
  "禁止手写目录/plugin.json/源码新建,尤其禁止工作区根 plugins/<id>/ 等非扫描层(重启也看不到)。",
  "若旧会话里的技能与本规范或工具摘要不一致,以工具为准,并建议用户新开会话再创作。",
  "",
  "## 三种插件(按运行侧选择)",
  "",
  "| kind | 形态 | 能否运行期新建 |",
  "|---|---|---|",
  "| ui | 纯界面插件: `kind:\"ui\"`、`caps:[\"ui\"]` + `ui/<Entry>.tsx` 真 TSX(ada_tsx,apiVersion 2) | 能:plugin_scaffold shape=ui 按等级落点生成,plugin_activate 登记后桌面收到通知自动重扫出现 |",
  "| ts | plugin.ts 源码,装配时用内置 esbuild 现场编译 | 能:plugin_scaffold 按等级落点生成后调 plugin_activate 动态装配,工具下一轮可见,不用重启 |",
  "| go | 编译进宿主的实现,靠 builtins 注册表 | 不能:要改 Go 代码、注册 builtins、重新编译宿主 |",
  "",
  "## 直接交付(常规插件别先翻宿主源码)",
  "",
  "- 先读技能「写一个插件」与对应的一份参考,再 plugin_scaffold 生成、改生成物;UI 插件按 `references/ui-plugin.md` 选最近槽位、shape=ui/fullstack 生成后改 TSX(源码装载即可出现;发布打包用 `ada pack <目录> [-types] [-key 私钥 -key-id 名]` 产 format 3 产物并签名,再 `ada verify`);清单/依赖问题查 `references/manifest.md`。",
  "- 工作区内找定义/相关实现先用 search_code(只覆盖会话工作区,不含宿主源码);确切文本或工作区外用 search_files;读文件/列目录用 read_file/list_dir;run_shell 只跑构建、校验、测试,不要用 PowerShell 扫整仓或读宿主实现。",
  "- 编译校验通过就交付第一版。`ada check` 是静态校验不挂桌面宿主,`host.*` 调用只查 ui.capabilities 声明对齐,不要据此改代码或逆查宿主。",
  "- 生成/改完插件调 plugin_activate 动态装配(新插件挂载、已装配热重载);返回 pending_consent 时把权限面告诉用户、等桌面插件列表同意后再调一次,不要自己批准、不要反复重试。不要杀掉承载当前会话的宿主。",
  "",
  "## 目录与清单",
  "",
  "每个插件一个目录,目录名 = 插件 id(kebab-case),只能由 plugin_scaffold 按等级落点生成:",
  "",
  "```",
  "<等级落点>/<id>/   (项目级即 <工作区>/.ada/plugins/<id>;工作区根 plugins/<id>/ 是非扫描层,禁止)",
  "  plugin.json   清单",
  "  plugin.ts     入口(kind=ts)",
  "  README.md     可选",
  "```",
  "",
  "plugin.json 字段:",
  "",
  "```json",
  '{ "id": "my-plugin", "name": "my plugin", "version": "0.1.0", "kind": "ts",',
  '  "entry": "plugin.ts", "inject": { "required": ["tools"], "optional": ["fs"] } }',
  "```",
  "",
  "- id 与目录同名;清单校验会拒绝不一致的名字与版本。",
  "- kind 为 ts/go/ui;ts 必须有 entry(或预编译 artifact);ui 插件声明 `ui.dir`、`ui.entry`、`ui.components`、`ui.slots` 与 `ui.capabilities`。",
  "- inject:依赖的服务名。required 缺失时插件停在 pending(不是静默跳过);optional 缺失时照常装配。",
  "- caps:声明调用点能力(fs.read/write/exec...),由安装信任等级决定是否放行;描述代码需要什么,不是授权本身。",
  "- host:用到的宿主命名空间白名单(如 [\"fs\"]);未声明=零命名空间。hostMethods:经宿主 invoke 可调的反向方法(如 [\"bus.publish\"]);未声明=零反向方法,漏声明报 EDENIED。",
  "- assets:大文件声明 [{name,url,sha256,size,path}],安装后按声明下载;细节见技能 references/manifest.md。",
  "",
  "## 代码形状(kind=ts)",
  "",
  "```ts",
  "export function apply(ctx, config) {",
  '  ctx.log("装配完成")',
  '  ctx.tool({ name: "my_tool", summary: "一句话", input: { type: "object" } }, (args) => {',
  '    return { status: "ok", content: "结果" }',
  "  })",
  "}",
  "```",
  "",
  "- ESM only;apply 必须可重入、无模块级状态(状态放 ctx.store)。",
  "- 允许 async;调用边界内的事件循环会等待它(不要靠遗留定时器做后台工作)。",
  "- ctx 能力:log / tool / provide / emit / on / effect(label, cleanup) / store / sessionStore / waterfall。没有 ctx.inject:取服务靠清单 inject 声明 + ada:* import。",
  "- 可用模块:ada:fs(read/write/edit/search/list)、ada:shell(run/exec)、ada:secrets(get)、",
  "  ada:plan(get/set/update)、ada:session(current/append/history)、ada:store、node:*(宿主内置的 Node 兼容模块)。",
  "- 工具的 input 是 JSON Schema;返回值可以是字符串,或 {status, content, details}。",
  "",
  "## 注入上下文(以及怎么让用户看见)",
  "",
  "上下文注入 = 在模型调用前把一段内容并入请求(policy 插件监听 llm/request,",
  "按稳定性选位置:稳定内容插在首条 system 之后,每轮易变的内容追加到请求末尾),",
  "不是发一条用户消息。它默认隐形:只改请求、不写会话,",
  "界面上没有任何痕迹,用户无法确认注入了什么。所以注入类插件应当上报。",
  "",
  "两种上报方式,按插件跑在哪一侧选:",
  "",
  "| 插件形态 | 上报方式 | 效果 |",
  "|---|---|---|",
  "| 桌面 UI 插件(ada_chat 侧) | await host.dispatch('host.context.insert',{sessionId,text,source})(host 从 mygo/go 导入),清单 ui.capabilities 声明 host.context.insert | 真的把正文插进当前回合,并留一行注入记录 |",
  "| agent 侧插件(ada_go 侧) | ctx.emit('control/update',{sessionId,turnId,kind:'context/injected',data:{source,text}}) | 控制层→自研 RPC ev:'update'(control.Update 零映射)→宿主只记录展示,不再二次注入 |",
  "",
  "两者都显示成 `上下文注入 · <source>` 过程行:与工具/思考行同缩进、可折叠、默认收起,",
  "点开看到 text 正文。约定:source 为空则忽略;text 的宿主侧上限只是防护(当前 128 KiB),",
  "正常长度必须完整可回看,限高交给界面滚动区;",
  "同一轮同一 source 只保留一行(多步循环重复上报只更新正文);",
  "宿主侧上报不会再 session/inject(正文已在请求里,重复注入模型会看到两份)。",
  "",
  "```ts",
  "// agent 侧:注入完再上报(只上报、不阻断)",
  "ctx.waterfall('llm/request', (req, next) => {",
  "  if (req && Array.isArray(req.messages)) {",
  "    req.messages = mergeSystem(req.messages, body)",
  "    if (typeof req.sessionId === 'string' && req.sessionId !== '') {",
  "      try {",
  "        ctx.emit('control/update', { sessionId: req.sessionId, turnId: req.turnId ?? '',",
  "          kind: 'context/injected', data: { source: title, text: body } })",
  "      } catch (_err) { /* 上报是展示能力,失败不影响注入 */ }",
  "    }",
  "  }",
  "  return next(req)",
  "}, 50)",
  "```",
  "",
  "现状:memory-helper、tool-helper 等已上报;policy/context-inject 仍只注入不上报。",
  "",
  "## 界面组件(kind=ui 或 ui 段,ada_tsx 真 TSX)",
  "",
  "- 组件是 ui/<组件名>.tsx,default export 函数组件,直接 return JSX;元素/原语从 mygo/ui 导入(Column/Row/Text/Button/TextInput/Show/For/reactive/createSignal 等),宿主面从 mygo/go 导入。",
  "- 调宿主服务:await host.dispatch('host.<服务>.<方法>', {...}),方法名即 ui.capabilities 声明的能力名,未声明被宿主拒绝;dispatch 异步,初始状态为空、数据到了再填。",
  "- 事件:onEvent('plugin.<插件 id>.<事件>', handler);向宿主发:hostEvents.emit('事件', payload)。主题:useSignal('theme') 给令牌 JSON 字符串,解析后用 theme().fg/panel/muted 等,样式写 style={{...}}。",
  "- 状态:reactive({...}) 对象属性自动跟踪(数组须整体重赋值);或 createSignal。条件用 <Show when={...}>,列表用 <For each={...} key={...}>;输入两向绑定 value + onChange 写回。",
  "- 裸 import 只许 mygo/ui、mygo/go、mygo/app 与相对路径;旧 ada_t 模板语法(ada:surface、export const template、a-if/a-bind、ctx.api)已失效,ada check 会报错并给迁移口径。",
  "- 类型:ui/ada-plugin.d.ts 是作者面声明(dispatch 方法联合类型来自 ui.capabilities),能力变化后 ada pack -types 重新生成。",
  "",
  "## 接入并生效",
  "",
  "1. 第一步必须用 plugin_scaffold 生成骨架(shape=tool/fullstack/ui/assets,level 默认 private 机器人家目录),只改生成物,不手写新建;",
  "2. 落点四层(global/shared/workspace/private)由宿主注入,生成即可装配,不用改 preset;",
  "   某层在本会话不可用时工具会明示并列出可选落点,不要猜路径手写;",
  "3. 调 plugin_activate(dir=scaffold 返回的目录)动态装配:工具下一轮对话可见(tool_find/tool_exec);权限面扩大时先等用户在桌面插件列表同意再调一次;带面板的面板在右侧信息栏,桌面收到激活通知自动重扫后出现;",
  "4. 验证:ada check <目录> 单目录自动拼最小 preset 校验;激活后下一轮用 tool_find/tool_exec 调它的工具验证。",
  "",
  "## 硬约束",
  "",
  "- 一个插件只做一件事:seam(契约)/ provider(实现)/ policy(门禁)/ tool(给模型的工具);",
  "- 插件之间不 import 彼此的包,协作走服务或事件;",
  "- secret 不进 config、日志、事件、工具结果;按名从 ada:secrets 取;",
  "- 不在 kernel/host 加业务特判;产品差异写进 preset;",
  "- 注释用中文、标识符用英文;禁止 eval、运行时 node_modules、.node;第三方纯 JS 依赖在 package.json 声明后构建期打包进 artifact。",
  "",
  "## 更细的文档(按需读,别全读)",
  "",
  "上面是速览。真动手时读技能「写一个插件」:`skill_show name=写一个插件`,再按缺口取一份:",
  "",
  "| 你要写的 | 读哪一份 |",
  "|---|---|",
  "| 给模型加工具 | references/ts-api.md(ctx API、可用模块、事件、注入上报) |",
  "| 往桌面界面放一块 | references/ui-plugin.md(槽位、page/drawer 开合、能力白名单、宿主服务表) |",
  "| 写 .tsx 组件本身 | references/tsx.md(真 TSX 作者面、响应式、元素、样式、主题) |",
  "| 清单字段 / 种类 / 生成与校验 | references/manifest.md |",
  "| 找一份能跑的完整例子 | references/examples.md |",
  "| 工具结果展示到右侧面板 | references/fullstack.md(bus 通道配方) |",
  "| 报错对不上号 | references/pitfalls.md |",
].join("\n")
const MAX_FOUND = 500

function errorText(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err)
}

function fail(msg: string): never {
  throw new Error(msg)
}

// hostAbsRe 认两种宿主绝对路径:POSIX 的 /x 与 Windows 的 C:/x。
//
// 只认前导 / 会把 Windows 绝对路径当成相对路径,拼出
// /workspace/C:/Users/... 这种不可能存在的路径——报错信息会变成
// 「CreateFile ... C:Users\... 文件名语法不正确」,看不出真正发生了什么。
const hostAbsRe = /^(?:\/|[A-Za-z]:\/)/

// asPath 只做词法归一:绝对路径原样,相对路径挂到 /workspace。
// 真实的越界/只读/沙箱判定由 fs 实现与策略负责。
function asPath(value: unknown, fallback: string): string {
  if (value === undefined || value === null || value === "") return fallback
  if (typeof value !== "string") fail("path 必须是字符串")
  const p = value.trim().replace(/\\/g, "/")
  if (p === "") return fallback
  if (p.indexOf("\u0000") >= 0) fail("path 非法")
  return hostAbsRe.test(p) ? p : "/workspace/" + p.replace(/^\.\//, "")
}

// outsideWorkspace 报告一个宿主绝对路径是否落在 /workspace 或 /tmp 之外。
//
// 宿主绝对路径能表达,但 ada:fs 只放行工作区与两处技能目录;先自己判出来,
// 好给一句「改不到,复制到工作区再改」,而不是把 fs 的「不支持的虚拟根」抛给模型。
function outsideWorkspace(p: string): boolean {
  if (!hostAbsRe.test(p)) return false
  return !(p === "/workspace" || p.startsWith("/workspace/") ||
    p === "/tmp" || p.startsWith("/tmp/"))
}

// outsideWorkspaceError 在工作区外时给出统一的说明;不在工作区外返回 null。
// what 是「preset」「插件目录」这类给人看的名词。
function outsideWorkspaceError(p: string, what: string): ToolResult | null {
  if (!outsideWorkspace(p)) return null
  return {
    status: "error",
    content: what + " 必须在工作区内:" + p + " 在宿主目录下,宿主不会把工作区外的路径交给插件读写。\n" +
      "把它复制到 /workspace 下再操作,或让用户在宿主设置里改。",
  }
}

function parentOf(p: string): string {
  const at = p.lastIndexOf("/")
  if (at <= 0) return "/workspace"
  return p.slice(0, at)
}

function baseName(p: string): string {
  const at = p.lastIndexOf("/")
  return at < 0 ? p : p.slice(at + 1)
}

function joinPath(a: string, b: string): string {
  if (b.startsWith("/")) return b
  return a.replace(/\/+$/, "") + "/" + b
}

// listNames 列出目录一层的名字;目录不存在时返回空数组而不是抛错。
function listNames(dir: string): Entry[] {
  try {
    return list(dir, false, MAX_FOUND) as Entry[]
  } catch (err) {
    return []
  }
}

function readText(path: string): string {
  return read(path)
}

// parseManifest 读清单;JSON 坏了直接报错,不猜。
function parseManifest(path: string): Manifest {
  const raw = readText(path)
  let obj: any
  try {
    obj = JSON.parse(raw)
  } catch (err) {
    fail(path + " 不是合法 JSON: " + errorText(err))
  }
  if (obj === null || typeof obj !== "object" || Array.isArray(obj)) {
    fail(path + " 的顶层必须是对象")
  }
  return obj as Manifest
}

function manifestText(m: Manifest): string {
  return JSON.stringify(m, null, 2)
}

function injectText(m: Manifest): string {
  const req = m.inject?.required ?? []
  const opt = m.inject?.optional ?? []
  const parts: string[] = []
  if (req.length > 0) parts.push(req.join(","))
  if (opt.length > 0) parts.push("?" + opt.join(","))
  return parts.join(" | ")
}

// scanPlugins 从 root 往下找 plugin.json。只扫两层目录:
// 插件目录通常在 <root>/<id>/plugin.json 或 <root>/<group>/<id>/plugin.json。
function scanPlugins(root: string): Array<{ dir: string; manifest: Manifest }> {
  const found: Array<{ dir: string; manifest: Manifest }> = []
  // 根目录不存在时按「没有插件」处理:首次使用不该是一个错误。
  let first: Entry[]
  try {
    first = list(root, false, MAX_FOUND) as Entry[]
  } catch (err) {
    return found
  }
  for (const e of first) {
    if (e.Kind !== "dir") continue
    if (e.Name === "node_modules" || e.Name.startsWith(".")) continue
    const direct = joinPath(e.Path, "plugin.json")
    if (hasFile(e.Path, "plugin.json")) {
      found.push({ dir: e.Path, manifest: parseManifest(direct) })
      continue
    }
    for (const sub of listNames(e.Path)) {
      if (sub.Kind !== "dir") continue
      if (sub.Name === "node_modules" || sub.Name.startsWith(".")) continue
      if (!hasFile(sub.Path, "plugin.json")) continue
      found.push({ dir: sub.Path, manifest: parseManifest(joinPath(sub.Path, "plugin.json")) })
    }
  }
  return found
}

// hasFile 判断目录里有没有同名条目。
// fs seam 的 Kind 是 text/binary/image/dir/other(不是 "file"),所以「不是目录」即文件。
function hasFile(dir: string, name: string): boolean {
  return listNames(dir).some((e) => e.Kind !== "dir" && e.Name === name)
}

// checkManifest 做静态体检:清单形状、目录名、入口文件、依赖声明。
// 不做编译校验——那属于 `ada check`/装配期的事,不在工具里重复。
function checkManifest(dir: string, m: Manifest): { oks: string[]; problems: string[] } {
  const oks: string[] = []
  const problems: string[] = []
  const dirName = baseName(dir)
  if (m.id === undefined || m.id === "") {
    problems.push("缺少 id")
  } else if (m.id !== dirName) {
    problems.push("id(" + m.id + ")与目录名(" + dirName + ")不一致")
  } else {
    oks.push("id 与目录同名")
  }
  if (m.version === undefined || m.version === "") problems.push("缺少 version")
  else oks.push("version=" + m.version)
  if (m.kind !== "go" && m.kind !== "ts" && m.kind !== "ui") {
    problems.push("kind 必须是 go、ts 或 ui,得到 " + String(m.kind))
  } else {
    oks.push("kind=" + m.kind)
  }
  // ui 段体检:纯 ui 与全栈(ts+ui)都要组件文件真的在。
  const ui = (m as any).ui
  if (m.kind === "ui" && (!ui || typeof ui.entry !== "string" || ui.entry === "")) {
    problems.push("kind=ui 必须声明 ui.entry")
  } else if (ui && typeof ui.entry === "string" && ui.entry !== "") {
    const uiDir = joinPath(dir, typeof ui.dir === "string" && ui.dir !== "" ? ui.dir : "ui")
    if (hasFile(uiDir, ui.entry + ".tsx")) oks.push("ui 组件 " + ui.entry)
    else problems.push("ui 组件 " + ui.entry + ".tsx 不存在")
  }
  const assets = (m as any).assets
  if (Array.isArray(assets) && assets.length > 0) oks.push("assets 声明 " + assets.length + " 项")
  if (m.kind === "ts") {
    const entry = typeof m.entry === "string" && m.entry !== "" ? m.entry : "plugin.ts"
    if (!hasFile(dir, entry)) problems.push("入口文件 " + entry + " 不存在")
    else oks.push("入口 " + entry)
  } else if (m.kind === "go") {
    oks.push("Go 插件:本工具只支持 TS 生成,这里仅做只读体检(需注册 builtins 后重编)")
  }
  const req = m.inject?.required ?? []
  for (const svc of req) {
    if (typeof svc !== "string" || svc === "") problems.push("inject.required 里有空项")
  }
  if (req.length > 0) oks.push("依赖 " + req.join(","))
  return { oks, problems }
}

export function apply(ctx: Ctx, config?: Record<string, unknown>): void {
  ctx.log("plugin-helper(ts) 装配完成")
  // 四层落点由宿主注入(config.scaffoldDirs);缺席的层在工具里明示不可用。
  const scaffoldDirs = dirsOf(config)

  ctx.tool(
    {
      name: "plugin_list",
      summary: "看已有插件:列出插件目录下的插件清单(id/kind/依赖/入口)并诊断不在扫描层的误放插件;新建插件不要手写目录,先调 plugin_scaffold(用法见技能「写一个插件」§四)",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        properties: {
          root: { type: "string", description: "插件根目录,缺省 /workspace/plugins(只是查看缺省,不是新建落点;新建走 plugin_scaffold 的等级落点)" },
        },
      },
    },
    (args: any): ToolResult => {
      const root = asPath(args?.root, "/workspace/plugins")
      const rootErr = outsideWorkspaceError(root, "插件根目录")
      if (rootErr) return rootErr
      try {
        const found = scanPlugins(root)
        // 落点诊断:在已知误放位置找不在扫描层内的插件。建错位置的
        // 插件重启后看不到且无任何提示,必须在这里点名(见 placement.ts)。
        const misplaced = misplacedPlugins(scaffoldDirs)
        const misplacedDirs = new Set(misplaced.map((m) => m.dir))
        const lines: string[] = []
        if (found.length === 0) {
          lines.push(root + " 下没有找到 plugin.json")
        } else {
          lines.push("插件(" + found.length + "):")
          for (const p of found) {
            const m = p.manifest
            lines.push(
              "- " + String(m.id ?? "?") + "  [" + String(m.kind ?? "?") + "]" +
              "  v" + String(m.version ?? "?") +
              (injectText(m) !== "" ? "  inject=" + injectText(m) : "") +
              (p.dir !== joinPath(root, String(m.id ?? "")) ? "  " + p.dir : "") +
              (misplacedDirs.has(p.dir) ? "  [未被发现:不在扫描层]" : ""),
            )
          }
        }
        if (misplaced.length > 0) {
          lines.push("", "落点诊断(" + misplaced.length + " 个插件不在扫描层内,重启也看不到):")
          for (const m of misplaced) lines.push("- " + misplacedText(m))
        }
        return {
          status: "ok",
          content: lines.join("\n"),
          details: {
            root,
            plugins: found.map((p) => ({
              id: p.manifest.id ?? "",
              kind: p.manifest.kind ?? "",
              version: p.manifest.version ?? "",
              inject: p.manifest.inject ?? {},
              provide: p.manifest.provide ?? [],
              dir: p.dir,
              misplaced: misplacedDirs.has(p.dir),
            })),
            misplaced,
          },
        }
      } catch (err) {
        return { status: "error", content: "列插件失败: " + errorText(err) }
      }
    },
  )

  ctx.tool(
    {
      name: "plugin_show",
      summary: "读一个插件的 plugin.json 并做静态体检(目录名/入口/依赖/落点);改已有插件先用它看现状(用法见技能「写一个插件」§四,清单字段见 references/manifest.md)",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["dir"],
        properties: {
          dir: { type: "string", description: "插件目录,例如 plugins/x-helper" },
        },
      },
    },
    (args: any): ToolResult => {
      const dir = asPath(args?.dir, "")
      if (dir === "") return { status: "error", content: "dir 不能为空" }
      const dirErr = outsideWorkspaceError(dir, "插件目录")
      if (dirErr) return dirErr
      try {
        if (!hasFile(dir, "plugin.json")) {
          return { status: "error", content: dir + " 下没有 plugin.json" }
        }
        const m = parseManifest(joinPath(dir, "plugin.json"))
        const check = checkManifest(dir, m)
        const lines = ["体检:"]
        for (const ok of check.oks) lines.push("ok: " + ok)
        for (const bad of check.problems) lines.push("问题: " + bad)
        // 落点与体检分开报:清单没问题不等于会被发现。
        const placement = classifyTarget(dir, scaffoldDirs)
        if (placement.kind === "misplaced") {
          lines.push("落点: " + misplacedText(placement))
        } else if (placement.kind === "layer") {
          lines.push("落点: 在" + levelLabel(placement.level) + "层扫描目录内,调 plugin_activate 即可动态装配,重启后仍会被发现")
        }
        return {
          status: check.problems.length > 0 ? "error" : "ok",
          content: "清单(" + dir + "/plugin.json):\n" + manifestText(m) + "\n\n" + lines.join("\n"),
          details: { dir, manifest: m, checks: check, placement },
        }
      } catch (err) {
        return { status: "error", content: "读取插件失败: " + errorText(err) }
      }
    },
  )

  ctx.tool(
    {
      name: "plugin_guide",
      summary: "【规范v3】读取 ada 插件编写规范速览:新建第一步必须 plugin_scaffold、禁止手写目录;细节读技能「写一个插件」(§二选一份参考),与旧技能不一致以本工具为准,建议新开会话",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    (): ToolResult => ({ status: "ok", content: PLUGIN_GUIDE }),
  )
  ctx.tool(
    {
      name: "plugin_scaffold",
      summary: "【规范v3·新建插件第一步必须先调它】生成可直接装配的插件骨架:tool/fullstack(工具+右侧面板,bus 预接)/ui/assets,选 shape 与 level 落点;禁止手写目录/plugin.json 新建,尤其禁止工作区根 plugins/<id>/ 非扫描层(形态与落点选择见技能「写一个插件」§一/§四)",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "string", description: "插件 id,小写 kebab-case,与目录同名" },
          shape: {
            type: "string",
            enum: ["tool", "fullstack", "ui", "assets"],
            description: "形态:tool=纯工具;fullstack=检查工具+panel.right 面板(bus 通道预接);ui=纯界面卡片;assets=带大文件资产声明的工具。缺省 tool",
          },
          level: {
            type: "string",
            enum: ["global", "shared", "workspace", "private"],
            description: "等级落点:global=全局(所有机器人);shared=编排共享;workspace=项目(跟随仓库);private=机器人家目录(缺省,只给当前机器人)",
          },
          name: { type: "string", description: "展示名,缺省取 id" },
          summary: { type: "string", description: "一句话说明,写进清单与注释" },
          tool: { type: "string", description: "工具名(snake_case);缺省由 id 派生(fullstack 为 <id>_check,其余 <id>_run)" },
          assetName: { type: "string", description: "assets 形态:资产名,缺省 asset" },
          assetUrl: { type: "string", description: "assets 形态:资产 https 下载地址;不给则生成占位声明(下不了,需改清单)" },
          assetSha256: { type: "string", description: "assets 形态:资产 sha256(64 位小写十六进制)" },
          assetSize: { type: "integer", description: "assets 形态:资产字节数" },
          assetPath: { type: "string", description: "assets 形态:落点相对路径,缺省 assets/asset.bin" },
        },
      },
    },
    (args: any): ToolResult => {
      try {
        const plan = planScaffold(args, scaffoldDirs)
        // 已存在不覆盖:目录里有任何东西都拒绝,不提供 overwrite——
        // 骨架生成是一次性动作,改已有插件走 edit_file。
        if (listNames(plan.dir).length > 0) {
          return { status: "error", content: plan.dir + " 已存在且非空,不覆盖;换 id 或先手动处理该目录" }
        }
        for (const f of plan.files) write(joinPath(plan.dir, f.rel), f.content, true)
        // 生成后自动校验:复用 plugin_show 的清单体检;编译校验不在工具里
        // 重复实现,给出确切的 ada check 命令。
        const check = checkManifest(plan.dir, parseManifest(joinPath(plan.dir, "plugin.json")))
        const lines = [
          "已生成 " + plan.id + "(" + plan.shape + ",落点 " + plan.level + "):" + plan.dir,
          ...plan.files.map((f) => "- " + f.rel),
          "",
          "自动校验:" + (check.problems.length === 0
            ? "清单体检通过(" + check.oks.join(";") + ")"
            : "问题:" + check.problems.join(";")),
          "编译校验:ada check \"" + plan.dir + "\"",
        ]
        for (const w of plan.warnings) lines.push("注意:" + w)
        lines.push("", plan.next)
        return {
          status: check.problems.length > 0 ? "error" : "ok",
          content: lines.join("\n"),
          details: {
            id: plan.id, shape: plan.shape, level: plan.level, dir: plan.dir,
            tool: plan.toolName, files: plan.files.map((f) => f.rel),
            checks: check, warnings: plan.warnings,
          },
        }
      } catch (err) {
        return { status: "error", content: "生成插件失败: " + errorText(err) }
      }
    },
  )

  ctx.tool(
    {
      name: "plugin_preset",
      summary: "改 preset:加/去掉插件目录,或启用/禁用插件 id;plugin_scaffold 生成即可装配、不用改 preset,仅把目录写进某份 preset 时用它(preset 格式见技能 references/preset.md)",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["preset", "action"],
        properties: {
          preset: { type: "string", description: "preset 文件路径,例如 presets/agent-release.preset.json" },
          action: { type: "string", enum: ["add", "remove", "enable", "disable"] },
          id: { type: "string", description: "enable/disable 的插件 id(与清单 id 一致)" },
          dir: { type: "string", description: "add/remove 的插件目录;缺省 plugins/<id>" },
        },
      },
    },
    (args: any): ToolResult => {
      const presetPath = asPath(args?.preset, "")
      if (presetPath === "") return { status: "error", content: "preset 不能为空" }
      // 工作区外的 preset 改不到:先说清楚该怎么做,不要让调用方去猜那条 fs 报错。
      const presetErr = outsideWorkspaceError(presetPath, "preset")
      if (presetErr) return presetErr
      const action = typeof args?.action === "string" ? args.action : ""
      const id = typeof args?.id === "string" ? args.id.trim() : ""
      // preset 里的路径是**相对 preset 文件**的真实路径,不是 /workspace 虚拟路径;
      // 这里按原样写入,只在缺省时给 "plugins/<id>"。
      const dir = typeof args?.dir === "string" && args.dir.trim() !== ""
        ? args.dir.trim()
        : (id === "" ? "" : "plugins/" + id)
      const needID = action === "enable" || action === "disable"
      if (needID && id === "") return { status: "error", content: action + " 需要 id" }
      if (!needID && dir === "") return { status: "error", content: action + " 需要 dir" }

      // 落点校验(批 F3):add 的目标目录在已知误放位置(工作区根
      // plugins/<id> 等)时拒绝写入——写进 preset 也不会被桌面/机器人
      // 自动发现,只会再演一次「改了没生效」。不做自动迁移:ada:fs
      // 没有 rename/delete,复制不删原目录会留下误放副本继续误导,
      // 且二进制资产经文本读写会损坏;给出确切目标路径由调用方移动。
      // 目标在扫描层内:放行并明示层级。目标在其它位置(仓库集合
      // 目录等):靠 preset 引用装配是合法形态,放行但明示自动发现
      // 看不到、且这份 preset 不是宿主启动的那份时加了也不生效。
      let placementNote = ""
      if (action === "add") {
        const target = classifyTarget(resolvePresetDir(presetPath, dir), scaffoldDirs)
        if (target.kind === "misplaced") {
          return {
            status: "error",
            content: "拒绝写入 preset:" + misplacedText(target) +
              "把目录移到扫描层后调 plugin_activate 动态装配(或重启自动发现),无需写入 preset;" +
              "或用 plugin_scaffold 按等级落点重新生成。preset 未改动。",
            details: { preset: presetPath, action, placement: target },
          }
        }
        placementNote = target.kind === "layer"
          ? "目标在" + levelLabel(target.level) + "层扫描目录内,调 plugin_activate 即可动态装配(其实无需写入 preset;重启后也会被自动发现)。"
          : "注意:目标不在五级扫描层内,只能靠这份 preset 被启动时装配,桌面与机器人自动发现看不到它;" +
            "若这份 preset 不是宿主实际启动的那份,加了也不会生效——插件应落到 /workspace/.ada/plugins/<id> 等扫描层。"
      }
      if (action === "enable") {
        const stray = misplacedPlugins(scaffoldDirs).find((m) => m.id === id)
        if (stray) {
          placementNote = "注意:" + misplacedText(stray) +
            "在搬进扫描层之前,enable 不会让它被发现。"
        }
      }

      try {
        const raw = readText(presetPath)
        let preset: any
        try {
          preset = JSON.parse(raw)
        } catch (err) {
          return { status: "error", content: presetPath + " 不是合法 JSON: " + errorText(err) }
        }
        if (preset === null || typeof preset !== "object" || Array.isArray(preset)) {
          return { status: "error", content: presetPath + " 的顶层必须是对象" }
        }
        // 名单有两种写法,别混:enable 是白名单(只装这些),disable 是黑名单
        // (装这些以外的)。启用/停用要按清单用的是哪一张表来改,否则对白名单
        // preset 做 enable 只会往 disable 里塞一条无意义的记录,然后报「已是目标状态」。
        const useEnable = Array.isArray(preset.enable)
        const plugins: string[] = Array.isArray(preset.plugins) ? preset.plugins.map(String) : []
        const enable: string[] = useEnable ? preset.enable.map(String) : []
        const disable: string[] = Array.isArray(preset.disable) ? preset.disable.map(String) : []
        let changed = false
        switch (action) {
          case "add":
            if (plugins.indexOf(dir) < 0) { plugins.push(dir); changed = true }
            break
          case "remove":
            for (let i = plugins.length - 1; i >= 0; i--) { if (plugins[i] === dir) { plugins.splice(i, 1); changed = true } }
            break
          case "enable":
            if (useEnable) {
              if (enable.indexOf(id) < 0) { enable.push(id); changed = true }
            } else {
              for (let i = disable.length - 1; i >= 0; i--) { if (disable[i] === id) { disable.splice(i, 1); changed = true } }
            }
            break
          case "disable":
            if (useEnable) {
              // 白名单里「停用」= 移出白名单。
              for (let i = enable.length - 1; i >= 0; i--) { if (enable[i] === id) { enable.splice(i, 1); changed = true } }
            } else if (disable.indexOf(id) < 0) {
              disable.push(id)
              changed = true
            }
            break
          default:
            return { status: "error", content: "action 必须是 add/remove/enable/disable,得到 " + JSON.stringify(action) }
        }
        if (!changed) {
          return {
            status: "ok",
            content: presetPath + " 已经是目标状态(action=" + action + ")" +
              (placementNote !== "" ? "\n" + placementNote : ""),
          }
        }
        // 只写回动过的那几张表:往用 enable 的 preset 里凭空加一个 disable:[]
        // 会让「两张表同时存在」这种歧义进入数据。
        if (action === "add" || action === "remove") preset.plugins = plugins
        if (useEnable) preset.enable = enable
        else if (action === "enable" || action === "disable") preset.disable = disable
        write(presetPath, JSON.stringify(preset, null, 2) + "\n", false)
        return {
          status: "ok",
          content: "已更新 " + presetPath + "(" + action + ")" +
            (useEnable ? "\nenable=" + JSON.stringify(enable) : "\ndisable=" + JSON.stringify(disable)) +
            (placementNote !== "" ? "\n" + placementNote : ""),
          details: { preset: presetPath, action, whitelist: useEnable, enable, disable, plugins, placementNote },
        }
      } catch (err) {
        return { status: "error", content: "更新 preset 失败: " + errorText(err) }
      }
    },
  )
  registerActivateTool(ctx, scaffoldDirs)
}
