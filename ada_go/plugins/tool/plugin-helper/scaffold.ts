// plugin_scaffold 的参数解析与文件组装:纯逻辑,不碰文件系统。
//
// 落点规则(批 B 插件等级):四层外部目录由宿主注入
// ADA_RPC_PLUGIN_DIRS,host/cli 再把它们以 config.scaffoldDirs 交给本
// 插件。工具上下文里没有某层路径就明示报错并列出可选落点,不猜路径——
// 猜错等于把插件写进一个没人装配的目录,还报成功。
import {
  ScaffoldShape,
  TemplateVars,
  assetsPluginTS,
  fullstackPanelTSX,
  fullstackPluginTS,
  manifestOf,
  readmeOf,
  toolPluginTS,
  typesDTS,
  uiPanelTSX,
} from "./templates.ts"

export type ScaffoldLevel = "global" | "shared" | "workspace" | "private"
export type ScaffoldDirs = Partial<Record<ScaffoldLevel, string>>

export const LEVEL_LABELS: Record<ScaffoldLevel, string> = {
  global: "全局(所有机器人共享)",
  shared: "编排(名单共享)",
  workspace: "项目(跟随仓库)",
  private: "机器人(家目录,只给当前机器人)",
}

const SHAPES: ScaffoldShape[] = ["tool", "fullstack", "ui", "assets"]
const LEVELS: ScaffoldLevel[] = ["global", "shared", "workspace", "private"]
// id 口径与 ada_plugin 清单校验一致:小写字母开头、kebab-case。
const ID_RE = /^[a-z][a-z0-9]*(-[a-z0-9]+)*$/
const TOOL_RE = /^[a-z][a-z0-9_]*$/

export type ScaffoldPlan = {
  id: string
  shape: ScaffoldShape
  level: ScaffoldLevel
  dir: string
  toolName: string
  files: Array<{ rel: string; content: string }>
  warnings: string[]
  next: string
}

function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : ""
}

// componentOf 把 id 变成 PascalCase 组件名(fullstack-check →
// FullstackCheckPanel);ui.entry 必须是合法标识符。
function componentOf(id: string): string {
  const parts = id.split("-").map((p) => p.charAt(0).toUpperCase() + p.slice(1))
  return parts.join("") + "Panel"
}

// assetOf 解析 assets 声明:给了就逐项校验(口径同 ada_plugin 的
// validateAssets),没给就生成形状合法的占位并明确警告下不了。
function assetOf(args: any, warnings: string[]): TemplateVars["asset"] {
  const url = str(args?.assetUrl)
  const sha256 = str(args?.assetSha256)
  const size = typeof args?.assetSize === "number" ? Math.floor(args.assetSize) : 0
  const name = str(args?.assetName) || "asset"
  const path = str(args?.assetPath) || "assets/asset.bin"
  if (url === "" && sha256 === "" && size === 0) {
    warnings.push("assets 声明是占位值(example.com + 全零哈希),下不了;改 plugin.json 换真实 url/sha256/size 后再启用。")
    return { name, url: "https://example.com/asset.bin", sha256: "0".repeat(64), size: 1, path }
  }
  if (!/^https:\/\/[^/\s]+/.test(url)) throw new Error("assetUrl 必须是 https 绝对地址,得到 " + JSON.stringify(url))
  if (!/^[0-9a-f]{64}$/.test(sha256)) throw new Error("assetSha256 必须是 64 位小写十六进制")
  if (size <= 0) throw new Error("assetSize 必须是正整数(字节)")
  if (path.startsWith("/") || path.includes("\\") || path.split("/").includes("..")) {
    throw new Error("assetPath 必须是插件目录内的相对路径(正斜杠、不含 ..),得到 " + JSON.stringify(path))
  }
  return { name, url, sha256, size, path }
}

// planScaffold 把工具参数变成「写哪些文件 + 下一步」;参数非法或落点
// 不可用时抛错,错误信息直接给模型看。落盘与已存在检查在 plugin.ts。
export function planScaffold(args: any, dirs: ScaffoldDirs): ScaffoldPlan {
  const id = str(args?.id)
  if (!ID_RE.test(id) || id.length > 64) {
    throw new Error("id 必须是小写 kebab-case(字母开头),得到 " + JSON.stringify(id))
  }
  const shape = (str(args?.shape) || "tool") as ScaffoldShape
  if (!SHAPES.includes(shape)) {
    throw new Error("shape 必须是 tool/fullstack/ui/assets,得到 " + JSON.stringify(shape))
  }
  const level = (str(args?.level) || "private") as ScaffoldLevel
  if (!LEVELS.includes(level)) {
    throw new Error("level 必须是 global/shared/workspace/private,得到 " + JSON.stringify(level))
  }
  const root = str(dirs[level])
  if (root === "") {
    const available = LEVELS.filter((l) => str(dirs[l]) !== "")
    throw new Error(
      "落点 " + level + "(" + LEVEL_LABELS[level] + ")在本会话不可用:宿主没有注入这一层的插件目录,不猜路径。" +
        (available.length > 0
          ? "可选落点:" + available.map((l) => l + "(" + LEVEL_LABELS[l] + ")").join("、") + "。"
          : "当前没有任何可选落点(宿主未注入 ADA_RPC_PLUGIN_DIRS)。") +
        (level === "shared" ? "编排落点需要当前会话有编排上下文且「共享插件」开关打开。" : ""),
    )
  }
  const name = str(args?.name) || id
  const summary = str(args?.summary) || name
  const suffix = shape === "fullstack" ? "_check" : "_run"
  const base = id.replace(/-/g, "_")
  const toolName = str(args?.tool) || (base.endsWith(suffix) ? base : base + suffix)
  if (shape !== "ui" && !TOOL_RE.test(toolName)) {
    throw new Error("tool 必须是小写 snake_case,得到 " + JSON.stringify(toolName))
  }
  const warnings: string[] = []
  const asset = assetOf(args, warnings)
  const v: TemplateVars = {
    id,
    name,
    summary,
    toolName,
    component: componentOf(id),
    topic: "topic/" + id + "/result",
    asset,
    assetPlaceholder: warnings.length > 0,
  }
  const dir = root.replace(/\/+$/, "") + "/" + id
  const files: ScaffoldPlan["files"] = [
    { rel: "plugin.json", content: JSON.stringify(manifestOf(shape, v), null, 2) + "\n" },
  ]
  if (shape === "tool") files.push({ rel: "plugin.ts", content: toolPluginTS(v) })
  if (shape === "assets") files.push({ rel: "plugin.ts", content: assetsPluginTS(v) })
  if (shape === "fullstack") {
    files.push({ rel: "plugin.ts", content: fullstackPluginTS(v) })
    files.push({ rel: "ui/" + v.component + ".tsx", content: fullstackPanelTSX(v) })
    files.push({ rel: "ui/ada-plugin.d.ts", content: typesDTS(v, ["host.bus.subscribe", "host.bus.poll"]) })
  }
  if (shape === "ui") {
    files.push({ rel: "ui/" + v.component + ".tsx", content: uiPanelTSX(v) })
    files.push({ rel: "ui/ada-plugin.d.ts", content: typesDTS(v, []) })
  }
  files.push({ rel: "README.md", content: readmeOf(shape, v, dir, level + " " + LEVEL_LABELS[level]) })

  // 下一步与 README 同口径,但写成给模型的一段:怎么激活、面板在哪看。
  // 项目层桌面不扫(仓库代码不自动进桌面 UI),ui/fullstack 落 workspace
  // 时必须明说面板不会出现,不能报「重启桌面即可」。
  let next: string
  if (shape === "tool" || shape === "assets") {
    next = "下一步:ada check \"" + dir + "\" 校验;调 plugin_activate(dir=\"" + dir + "\") 动态装配,工具 " + toolName + " 下一轮对话可见,不用重启。"
  } else if (level === "workspace") {
    next = "下一步:ada check \"" + dir + "\" 校验;调 plugin_activate(dir=\"" + dir + "\") 动态装配 agent 侧。" +
      "注意:桌面宿主不扫描项目层目录,面板不会出现;要看面板请改落 global 或 private 重新生成。"
  } else if (shape === "fullstack") {
    next = "下一步:ada check \"" + dir + "\" 校验;调 plugin_activate(dir=\"" + dir + "\") 动态装配(工具 " + toolName + ",权限面需用户同意时先等桌面插件列表同意再调一次),桌面收到激活通知自动重扫后" +
      "面板在对话区右侧信息栏(panel.right),标题「" + name + "」;跑一次工具结果即出现在面板。"
  } else {
    next = "下一步:ada check \"" + dir + "\" 校验;调 plugin_activate(dir=\"" + dir + "\") 登记,桌面收到激活通知自动重扫后卡片出现在对话区右侧信息栏(panel.right),标题「" + name + "」。"
  }
  return { id, shape, level, dir, toolName, files, warnings, next }
}

// dirsOf 从插件 config 里取宿主注入的四层落点;形状不对的项丢弃,
// 缺席就是「该落点不可用」,由 planScaffold 明示。
export function dirsOf(config: any): ScaffoldDirs {
  const raw = config?.scaffoldDirs
  const out: ScaffoldDirs = {}
  if (raw === null || typeof raw !== "object") return out
  for (const level of LEVELS) {
    const dir = str(raw[level])
    if (dir !== "") out[level] = dir.replace(/\\/g, "/")
  }
  return out
}
