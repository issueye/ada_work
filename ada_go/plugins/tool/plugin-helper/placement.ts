// 插件落点诊断(TS 镜像):判定一个插件目录会不会被五级扫描层发现,
// 并在已知误放位置找不在扫描层内的插件。
//
// 为什么镜像一份:判定规则的权威实现在 Go 侧 platform/plugin/placement.go
// (ada check 与桌面列表页共用),但本工具跑在脚本运行时里调不到 Go,
// 只能按同一规则重写。两边规则必须同步改:扫描层深度口径、误放候选
// 位置、诊断文案。
//
// 路径形态:工具看到的是 /workspace 虚拟路径,宿主注入的四层落点
// (config.scaffoldDirs)是宿主绝对路径。项目层落点形如
// <ws>/.ada/plugins,由此反推工作区宿主根,把虚拟路径换算成宿主
// 路径再与四层比对;反推不出时按路径形状判定(.ada/plugins/<id>
// 是项目层形状,plugins/<id> 是误放形状)。

import { list, read } from "ada:fs"
import { LEVEL_LABELS, ScaffoldDirs, ScaffoldLevel } from "./scaffold.ts"

type Entry = { Path: string; Name: string; Kind: string; Size: number }

// Misplaced 是一个不在扫描层内的插件目录的诊断(路径为虚拟路径)。
export type Misplaced = {
  id: string
  dir: string
  reason: string
  suggest: string
}

// 误放扫描的界:与 Go 侧一致,不遍历整个工作区。
const MAX_ENTRIES = 256
const MAX_RESULTS = 20
const LEVELS: ScaffoldLevel[] = ["global", "shared", "workspace", "private"]

function listNames(dir: string): Entry[] {
  try {
    return list(dir, false, MAX_ENTRIES) as Entry[]
  } catch (err) {
    return []
  }
}

function hasManifest(dir: string): boolean {
  return listNames(dir).some((e) => e.Kind !== "dir" && e.Name === "plugin.json")
}

function childDirs(root: string): string[] {
  return listNames(root)
    .filter((e) => e.Kind === "dir" && !e.Name.startsWith("."))
    .slice(0, MAX_ENTRIES)
    .map((e) => root.replace(/\/+$/, "") + "/" + e.Name)
}

// pluginDirsUnder 列出 root 下的插件目录:root 自身有清单就是它自己;
// 否则带清单的直接子目录;都没有且 deep 时下探分类孙目录。
function pluginDirsUnder(root: string, deep: boolean): string[] {
  if (hasManifest(root)) return [root]
  const children = childDirs(root)
  const direct = children.filter((d) => hasManifest(d))
  if (direct.length > 0 || !deep) return direct
  const out: string[] = []
  for (const dir of children) {
    for (const sub of childDirs(dir)) {
      if (hasManifest(sub)) out.push(sub)
    }
  }
  return out
}

function manifestID(dir: string): string {
  try {
    const obj = JSON.parse(read(dir + "/plugin.json"))
    if (obj && typeof obj.id === "string" && obj.id.trim() !== "") return obj.id.trim()
  } catch (err) {
    // 清单坏不坏是 ada check 的事,诊断只指出落点,退回目录名。
  }
  const at = dir.lastIndexOf("/")
  return at < 0 ? dir : dir.slice(at + 1)
}

// workspaceHostRoot 由项目层落点反推工作区宿主根;形状不对返回空。
function workspaceHostRoot(dirs: ScaffoldDirs): string {
  const ws = (dirs.workspace ?? "").replace(/\/+$/, "")
  const suffix = "/.ada/plugins"
  return ws.endsWith(suffix) ? ws.slice(0, -suffix.length) : ""
}

// hostOfVirtual 把 /workspace 虚拟路径换算成宿主路径;换算不出返回空。
function hostOfVirtual(p: string, dirs: ScaffoldDirs): string {
  if (p !== "/workspace" && !p.startsWith("/workspace/")) return ""
  const root = workspaceHostRoot(dirs)
  if (root === "") return ""
  return root + p.slice("/workspace".length)
}

// virtualOfHost 把工作区内的宿主路径换算回虚拟路径;不在工作区内返回空。
function virtualOfHost(p: string, dirs: ScaffoldDirs): string {
  const root = workspaceHostRoot(dirs)
  if (root === "") return ""
  const clean = p.replace(/\\/g, "/").replace(/\/+$/, "")
  if (clean === root) return "/workspace"
  return clean.startsWith(root + "/") ? "/workspace" + clean.slice(root.length) : ""
}

// layerOfHost 报告宿主路径是否在某一层扫描目录内(深度口径与
// Go 侧 Placement/LoadDir 一致:层自身、直接子目录、分类孙目录
// 仅当直接子目录都无清单时)。
function layerOfHost(hostPath: string, dirs: ScaffoldDirs): ScaffoldLevel | null {
  const clean = hostPath.replace(/\\/g, "/").replace(/\/+$/, "")
  for (const level of LEVELS) {
    const root = (dirs[level] ?? "").replace(/\\/g, "/").replace(/\/+$/, "")
    if (root === "") continue
    if (clean === root) return level
    if (!clean.startsWith(root + "/")) continue
    const depth = clean.slice(root.length + 1).split("/").length
    if (depth === 1) return level
    if (depth === 2 && !childDirs(root).some((d) => hasManifest(d))) return level
  }
  return null
}

// layerOfVirtual 报告虚拟路径是否在扫描层内。
function layerOfVirtual(p: string, dirs: ScaffoldDirs): ScaffoldLevel | null {
  const host = hostOfVirtual(p, dirs)
  if (host !== "") return layerOfHost(host, dirs)
  // 反推不出宿主根时按形状:.ada/plugins/<id> 是项目层形状。
  if (/^\/workspace\/\.ada\/plugins(\/[^/]+)?$/.test(p)) return "workspace"
  return null
}

// misplacedReason 判定虚拟路径是否落在已知误放位置,是则给原因。
function misplacedReason(p: string): string {
  if (/^\/workspace\/plugins(\/[^/]+){0,2}$/.test(p)) {
    return "位于工作区根 plugins/ 下,不在五级扫描层内:项目层是工作区 .ada/plugins/,桌面与机器人都不会扫描工作区根 plugins/"
  }
  const ada = /^\/workspace\/\.ada\/([^/]+)(\/[^/]+)?$/.exec(p)
  if (ada && ada[1] !== "plugins" && ada[1] !== "skills") {
    return "位于工作区 .ada/" + ada[1] + "/ 下,不在五级扫描层内:.ada 下只有 plugins/ 是插件扫描层"
  }
  if (/^\/workspace\/[^/.][^/]*$/.test(p)) {
    return "直接位于工作区根下,不在五级扫描层内:桌面与机器人只扫描等级目录,不会扫描工作区根"
  }
  return ""
}

// misplacedPlugins 在已知误放候选位置找不在扫描层内的插件目录。
// 候选与 Go 侧 DiagnoseMisplaced 一致(工作区内部分)。
export function misplacedPlugins(dirs: ScaffoldDirs): Misplaced[] {
  const candidates: Array<{ root: string; deep: boolean }> = [
    { root: "/workspace/plugins", deep: true },
  ]
  for (const e of listNames("/workspace/.ada")) {
    if (e.Kind === "dir" && e.Name !== "plugins" && e.Name !== "skills") {
      candidates.push({ root: "/workspace/.ada/" + e.Name, deep: true })
    }
  }
  // 工作区自身是插件仓库时,根下子目录多是内部件/示例,不按误放论。
  if (!hasManifest("/workspace")) {
    candidates.push({ root: "/workspace", deep: false })
  }
  const out: Misplaced[] = []
  const seen = new Set<string>()
  for (const cand of candidates) {
    for (const dir of pluginDirsUnder(cand.root, cand.deep)) {
      if (seen.has(dir)) continue
      seen.add(dir)
      if (layerOfVirtual(dir, dirs) !== null) continue
      const reason = misplacedReason(dir)
      if (reason === "") continue
      const id = manifestID(dir)
      out.push({ id, dir, reason, suggest: "/workspace/.ada/plugins/" + id })
      if (out.length >= MAX_RESULTS) return out
    }
  }
  return out.sort((a, b) => (a.dir < b.dir ? -1 : 1))
}

// misplacedText 是单条诊断的人话,与 Go 侧 Misplaced.Text 同措辞。
export function misplacedText(m: Misplaced): string {
  return "插件 " + m.id + " 在 " + m.dir + ":" + m.reason + "。" +
    "请把整个目录移到 " + m.suggest + ",移动后调 plugin_activate 动态装配或重启进程生效。"
}

// normalizePath 做词法归一:反斜杠转正斜杠,折叠 ./ 与 ../。
export function normalizePath(p: string): string {
  const abs = p.startsWith("/") || /^[A-Za-z]:\//.test(p)
  const out: string[] = []
  for (const seg of p.replace(/\\/g, "/").split("/")) {
    if (seg === "" || seg === ".") continue
    if (seg === "..") {
      if (out.length > 0 && out[out.length - 1] !== "..") out.pop()
      else if (!abs) out.push("..")
      continue
    }
    out.push(seg)
  }
  const joined = out.join("/")
  if (p.startsWith("/")) return "/" + joined
  return joined === "" ? "." : joined
}

// resolvePresetDir 把 preset 里的 dir 解析成可判定落点的路径:
// 绝对路径(虚拟或宿主)原样归一,相对路径挂到 preset 文件所在目录。
export function resolvePresetDir(presetPath: string, dir: string): string {
  const clean = dir.trim().replace(/\\/g, "/")
  if (clean.startsWith("/") || /^[A-Za-z]:\//.test(clean)) return normalizePath(clean)
  const at = presetPath.lastIndexOf("/")
  const parent = at < 0 ? "/workspace" : presetPath.slice(0, at)
  return normalizePath(parent + "/" + clean)
}

// TargetClass 是 preset add 目标目录的落点分类。
export type TargetClass =
  | { kind: "layer"; level: ScaffoldLevel }
  | { kind: "misplaced"; id: string; dir: string; reason: string; suggest: string }
  | { kind: "outside" }

// classifyTarget 分类一个已解析的目标目录:在扫描层内、已知误放
// 位置、或其它(仓库集合目录等靠 preset 引用装配的位置)。
export function classifyTarget(resolved: string, dirs: ScaffoldDirs): TargetClass {
  // 先换算成虚拟路径(工作区内的宿主路径),再统一判定。
  const virtual = resolved.startsWith("/workspace")
    ? resolved
    : virtualOfHost(resolved, dirs)
  if (virtual !== "") {
    const level = layerOfVirtual(virtual, dirs)
    if (level !== null) return { kind: "layer", level }
    const reason = misplacedReason(virtual)
    if (reason !== "") {
      // 目标是集合根(如 plugins/ 本身、无 plugin.json)时建议目标
      // 是项目层集合目录;是单个插件目录时建议目标带 id。
      if (!hasManifest(virtual)) {
        return { kind: "misplaced", id: "", dir: virtual, reason, suggest: "/workspace/.ada/plugins" }
      }
      const id = manifestID(virtual)
      return {
        kind: "misplaced", id, dir: virtual, reason,
        suggest: "/workspace/.ada/plugins/" + id,
      }
    }
    return { kind: "outside" }
  }
  const level = layerOfHost(resolved, dirs)
  if (level !== null) return { kind: "layer", level }
  return { kind: "outside" }
}

// levelLabel 是等级的人话标签。
export function levelLabel(level: ScaffoldLevel): string {
  return LEVEL_LABELS[level]
}
