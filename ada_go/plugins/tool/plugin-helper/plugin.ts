// plugin-helper 的 TS 实现:给模型一组「看插件、生成插件、改 preset」的工具。
//
// 归属与边界:
//   - 它是 tool 插件,只把文件操作与 JSON 编辑包成工具,不实现装载/校验机制;
//   - 文件读写全部走 `ada:fs`(fs seam 的装饰器链),因此 fs-sandbox / workspace-guard
//     仍然决定「能不能写、写到哪」;
//   - **只生成 TS 插件**:TS 是运行期能从目录装载的唯一形态,生成即装配;
//     Go 插件要注册进 builtins 并重新编译,不在本工具范围(只读体检仍可看它的清单)。
import { read, write, list } from "ada:fs"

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

const ID_RE = /^[a-z0-9][a-z0-9-]{0,47}$/
// PLUGIN_GUIDE 是给模型的插件规范(plugin_guide 原样返回,scaffold 的 README 也引用)。
// 用「行数组 + join」而不是模板字符串:正文里要写 Markdown 代码围栏(反引号)。
const PLUGIN_GUIDE = [
  "# ada 插件编写规范",
  "",
  "## 三种插件(按运行侧选择)",
  "",
  "| kind | 形态 | 能否运行期新建 |",
  "|---|---|---|",
  "| ui | 纯界面插件: `kind:\"ui\"`、`caps:[\"ui\"]` + `ui/<Entry>.tsx` 受限 TSX | 能: 写进桌面安装根/随包发布,重启桌面宿主或列表点启用后生效 |",
  "| ts | plugin.ts 源码,装配时用内置 esbuild 现场编译 | 能:写进工作区目录,重启机器人进程后生效 |",
  "| go | 编译进宿主的实现,靠 builtins 注册表 | 不能:要改 Go 代码、注册 builtins、重新编译宿主 |",
  "",
  "## 直接交付(常规插件别先翻宿主源码)",
  "",
  "- 先读技能 `plugin/plugin-authoring` 与对应的一份参考即可动手;UI 插件按 `references/ui-plugin.md` 选最近槽位、写 `plugin.json` + TSX,再 `adat plugin build -write` + `verify`;清单/依赖问题查 `references/manifest.md`。",
  "- 读文件/列目录/搜文本用 read_file/list_dir/search_files;run_shell 只跑构建、校验、测试,不要用 PowerShell 扫整仓或读宿主实现。",
  "- 编译校验通过就交付第一版。`adat render` 的 headless 环境不注入宿主服务,`host.*` 未注册属预期,不要据此改代码或逆查宿主。",
  "- 装载/重装发生在宿主启动或插件列表点启用;不要杀掉承载当前会话的宿主。需要用户重启时如实说明,不要继续找热重载或读历史会话日志。",
  "",
  "## 目录与清单",
  "",
  "每个插件一个目录,目录名 = 插件 id(kebab-case):",
  "",
  "```",
  "plugins/<id>/",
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
  "- ctx 能力:log / tool / provide / emit / on / effect / store / inject。",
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
  "| 桌面 UI 插件(ada_chat 侧) | ctx.api.callAsync('host','context.insert',{sessionId,text,source}),清单 ui.capabilities 声明 host.context.insert | 真的把正文插进当前回合,并留一行注入记录 |",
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
  "## 接入并生效",
  "",
  "1. 用 plugin_scaffold 生成骨架(或手写 plugin.json + plugin.ts);",
  "2. 把插件目录写进 preset 的 plugins 列表(相对路径按 preset 文件所在目录解析);",
  "   preset 用 enable 白名单时把 id 加进 enable;默认关闭时从 disable 里移除;",
  "3. 重启机器人进程:装配只发生在进程启动时,运行中的进程不会热加载新插件;",
  "4. 验证:ada plan --preset <preset> 看清单与顺序,ada check <目录> 编译校验。",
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
  "| 写 .tsx 组件本身 | references/tsx.md(模板指令、setup 契约、控件、样式、i18n) |",
  "| 清单字段 / 种类 / 生成与校验 | references/manifest.md |",
  "| 找一份能跑的完整例子 | references/examples.md |",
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
  if (m.kind !== "go" && m.kind !== "ts") {
    problems.push("kind 必须是 go 或 ts,得到 " + String(m.kind))
  } else {
    oks.push("kind=" + m.kind)
  }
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

// scaffoldTS 生成一个能被 preset 直接引用的 TS 插件(源码即产物)。
function scaffoldTS(id: string, name: string, summary: string, toolName: string): string {
  const toolDecl = toolName === "" ? "" : `
  ctx.tool(
    {
      name: "${toolName}",
      summary: "${summary}",
      input: {
        type: "object",
        properties: {
          text: { type: "string", description: "示例输入;换成这个插件真正需要的参数" },
        },
      },
    },
    (args: any) => {
      const text = typeof args?.text === "string" ? args.text : ""
      return { status: "ok", content: "${id}: " + (text === "" ? "(空输入)" : text) }
    },
  )`
  return `// ${name}:${summary}
//
// 这是 plugin-helper 生成的骨架:apply(ctx, config) 可重入、无模块级状态,
// 工具/服务的注册都必须在 ctx 里完成,卸载时由内核回收。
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

export function apply(ctx: Ctx, cfg?: Record<string, unknown>): void {
  ctx.log("${id} 装配完成")${toolDecl}
}
`
}

// scaffoldReadme 说明下一步:TS 插件生成即可装配,不需要改二进制。
function scaffoldReadme(id: string, name: string, summary: string): string {
  const next = `1. 把插件目录写进 preset 的 plugins(相对路径按 preset 文件所在目录解析;preset 用 enable 时把 "${id}" 加进 enable):\n\n\`\`\`json\n"plugins": ["plugins", "plugins/${id}"]\n\`\`\`\n\n2. **重启机器人进程**——装配只在进程启动时发生;\n\n3. 用 \`ada plan --preset <preset>\` 验证装配。\n\n完整规范见 \`plugin_guide\` 工具的输出。`
  return `# ${id}

${name}:${summary}

由 \`plugin-helper\` 生成。

## 下一步

${next}

## 约定

- 注释用中文,标识符用英文;
- 一个插件只做一件事;跨插件协作走服务或事件,不 import 别的插件包;
- secret 不进 config/日志,按名字走 \`ada:secrets\`。
`
}

export function apply(ctx: Ctx): void {
  ctx.log("plugin-helper(ts) 装配完成")

  ctx.tool(
    {
      name: "plugin_list",
      summary: "列出插件目录下的插件清单(id/kind/依赖/入口)",
      readOnly: true,
      timeoutMs: 30000,
      input: {
        type: "object",
        properties: {
          root: { type: "string", description: "插件根目录,缺省 /workspace/plugins" },
        },
      },
    },
    (args: any): ToolResult => {
      const root = asPath(args?.root, "/workspace/plugins")
      const rootErr = outsideWorkspaceError(root, "插件根目录")
      if (rootErr) return rootErr
      try {
        const found = scanPlugins(root)
        if (found.length === 0) {
          return { status: "ok", content: root + " 下没有找到 plugin.json" }
        }
        const lines = ["插件(" + found.length + "):"]
        for (const p of found) {
          const m = p.manifest
          lines.push(
            "- " + String(m.id ?? "?") + "  [" + String(m.kind ?? "?") + "]" +
            "  v" + String(m.version ?? "?") +
            (injectText(m) !== "" ? "  inject=" + injectText(m) : "") +
            (p.dir !== joinPath(root, String(m.id ?? "")) ? "  " + p.dir : ""),
          )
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
            })),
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
      summary: "读一个插件的 plugin.json 并做静态体检(目录名/入口/依赖)",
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
        return {
          status: check.problems.length > 0 ? "error" : "ok",
          content: "清单(" + dir + "/plugin.json):\n" + manifestText(m) + "\n\n" + lines.join("\n"),
          details: { dir, manifest: m, checks: check },
        }
      } catch (err) {
        return { status: "error", content: "读取插件失败: " + errorText(err) }
      }
    },
  )

  ctx.tool(
    {
      name: "plugin_guide",
      summary: "读取 ada 插件编写规范:清单字段、目录、ctx API、接入 preset 与验证",
      readOnly: true,
      input: { type: "object", properties: {} },
    },
    (): ToolResult => ({ status: "ok", content: PLUGIN_GUIDE }),
  )
  ctx.tool(
    {
      name: "plugin_scaffold",
      summary: "生成一个新的 TS 插件骨架(生成即可被 preset 装配)",
      timeoutMs: 30000,
      input: {
        type: "object",
        required: ["id"],
        properties: {
          id: { type: "string", description: "插件 id,小写 kebab-case,与目录同名" },
          dir: { type: "string", description: "目录,缺省 plugins/<id>" },
          name: { type: "string", description: "展示名,缺省取 id" },
          summary: { type: "string", description: "一句话说明,写进清单与注释" },
          kind: { type: "string", enum: ["ts"], description: "只支持 ts(Go 插件需注册 builtins 后重编,不在本工具范围)" },
          tool: { type: "string", description: "示例工具的名字;留空则不生成工具" },
          overwrite: { type: "boolean", description: "目录已存在时是否覆盖" },
        },
      },
    },
    (args: any): ToolResult => {
      const id = typeof args?.id === "string" ? args.id.trim() : ""
      if (!ID_RE.test(id)) {
        return { status: "error", content: "id 必须是小写 kebab-case(字母数字与 -),得到 " + JSON.stringify(id) }
      }
      const name = typeof args?.name === "string" && args.name.trim() !== "" ? args.name.trim() : id
      const summary = typeof args?.summary === "string" && args.summary.trim() !== "" ? args.summary.trim() : name
      // schema 的 enum 已经挡住 go;这里再挡一次,避免调用方绕过 schema 直接传参。
      if (args?.kind !== undefined && args.kind !== "ts") {
        return { status: "error", content: "plugin-helper 只生成 TS 插件;Go 插件必须注册进 builtins 并重新编译" }
      }
      const toolName = typeof args?.tool === "string" ? args.tool.trim() : ""
      const dir = asPath(args?.dir, "/workspace/plugins/" + id)
      const dirErr = outsideWorkspaceError(dir, "插件目录")
      if (dirErr) return dirErr
      const overwrite = args?.overwrite === true

      try {
        if (!overwrite && hasFile(dir, "plugin.json")) {
          return { status: "error", content: dir + " 已存在;要覆盖请传 overwrite=true" }
        }
        const files: Array<{ path: string; content: string }> = []
        const manifest: Manifest = {
          id,
          name,
          version: "0.1.0",
          kind: "ts",
          entry: "plugin.ts",
          inject: { required: toolName !== "" ? ["tools"] : [] },
        }
        files.push({ path: joinPath(dir, "plugin.json"), content: JSON.stringify(manifest, null, 2) + "\n" })
        files.push({ path: joinPath(dir, "plugin.ts"), content: scaffoldTS(id, name, summary, toolName) })
        files.push({ path: joinPath(dir, "README.md"), content: scaffoldReadme(id, name, summary) })
        for (const f of files) write(f.path, f.content, true)

        const next = "下一步:在 preset 的 plugins 里加 \"" + dir + "\",然后 ada plan --preset <preset> 验证。"
        return {
          status: "ok",
          content: "已生成 " + id + "(ts):\n- " + files.map((f) => f.path).join("\n- ") + "\n\n" + next,
          details: { id, kind: "ts", dir, files: files.map((f) => f.path) },
        }
      } catch (err) {
        return { status: "error", content: "生成插件失败: " + errorText(err) }
      }
    },
  )

  ctx.tool(
    {
      name: "plugin_preset",
      summary: "改 preset:加/去掉插件目录,或启用/禁用插件 id",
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
          return { status: "ok", content: presetPath + " 已经是目标状态(action=" + action + ")" }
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
            (useEnable ? "\nenable=" + JSON.stringify(enable) : "\ndisable=" + JSON.stringify(disable)),
          details: { preset: presetPath, action, whitelist: useEnable, enable, disable, plugins },
        }
      } catch (err) {
        return { status: "error", content: "更新 preset 失败: " + errorText(err) }
      }
    },
  )
}
