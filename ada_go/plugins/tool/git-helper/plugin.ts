// 脚本插件示例:git-helper。
//
// 功能来自宿主注入的 moejs 模块 `ada:shell`;插件本身只做参数校验与工具注册。
// git 的工作目录默认是 /workspace;`dir` 可以把仓库指到虚拟路径或(完全权限下)
// 宿主绝对路径。`path` 仍是 git pathspec,不是工作目录。
import { run } from "ada:shell"

type ToolSpec = {
  name: string
  summary?: string
  input?: Record<string, unknown>
  readOnly?: boolean
}
type Ctx = {
  log: (msg: string) => void
  tool: (spec: ToolSpec, handler: (args: any) => any) => void
}

const VIRTUAL_ROOTS = ["/workspace", "/tmp", "/host", "/plugin"]

function pathArg(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined
  const p = value.trim()
  if (p === "" || p.startsWith("-") || p.includes("\u0000")) return undefined
  return p
}

// hostVirtual 把宿主绝对路径编成 /host/...(与 text-helper/fs-local 同一规则)。
function hostVirtual(p: string): string {
  const slash = p.replace(/\\/g, "/")
  return slash.startsWith("/") ? "/host" + slash : "/host/" + slash
}

// isHostAbsolute 判断「不是虚拟路径的绝对路径」:Windows 盘符或未知的 `/...`。
function isHostAbsolute(p: string): boolean {
  if (/^[A-Za-z]:[\\/]/.test(p)) return true
  if (!p.startsWith("/")) return false
  return !VIRTUAL_ROOTS.some((root) => p === root || p.startsWith(root + "/"))
}

// workDir 把 dir 参数归一成 shell 能接受的工作目录:虚拟路径原样,
// 宿主绝对路径编成 /host,相对路径挂到 /workspace。
function workDir(value: unknown): string | undefined {
  const p = pathArg(value)
  if (!p) return undefined
  if (p.startsWith("/")) {
    if (isHostAbsolute(p)) return hostVirtual(p)
    return p
  }
  if (/^[A-Za-z]:/.test(p)) {
    if (!/^[A-Za-z]:[\\/]/.test(p)) return undefined
    return hostVirtual(p)
  }
  return "/workspace/" + p
}

// gitArgs 归一工作目录与 pathspec。兼容旧调用:
// 模型只传一个绝对 path 时,把它当仓库目录(否则会被 git 当成非法 pathspec)。
function gitArgs(args: any): { dir: string; pathspec?: string } {
  const dir = workDir(args?.dir)
  const p = pathArg(args?.path)
  if (dir) {
    if (p && !isHostAbsolute(p)) return { dir, pathspec: p }
    return { dir }
  }
  if (p && isHostAbsolute(p)) return { dir: workDir(p) as string }
  return { dir: "/workspace", pathspec: p }
}

// NOT_A_REPO 是 git 在「这个目录不是仓库」时的固定提示。
const NOT_A_REPO = /not a git repository/i

// EMPTY_REPO 是「仓库刚 init、还没有任何提交」时的提示(git log 会以 128 退出)。
// 这也是正常状态:新仓库第一次看 log 必然是空的,不该显示成故障。
const EMPTY_REPO = /does not have any commits yet|unknown revision or path not in the working tree/i

// gitRun 跑一条 git 命令,并把**预期内的失败**变成可读结果而不是异常。
//
// 为什么需要它:ada:shell 在退出码非 0 时抛错,而下面两类都完全正常——
//   - 目录不是 git 仓库(模型指错了目录、工作区本来就没初始化);
//   - 仓库刚 init、还没有第一个提交(git log 必然 128)。
//
// 直接抛出去会让界面显示一坨 JS 堆栈(jsrt: JS 异常: Error: 命令退出码 128:
// fatal: not a git repository ... at __adaInvokeFn),模型也只拿到异常文本,
// 不知道该换目录、该 git init,还是「仓库是空的」。
//
// 这里只拦这两类;其它错误(权限、参数错、非法选项)照旧抛出,
// 免得把真故障伪装成正常结果。
async function gitRun(args: string[], dir: string): Promise<any> {
  try {
    return await run("git", args, dir)
  } catch (err: any) {
    const text = String((err && (err.message || err.stderr)) || err || "")
    if (EMPTY_REPO.test(text)) {
      return {
        ok: false,
        reason: "empty-repository",
        dir,
        message:
          "仓库 " + dir + " 还没有任何提交,所以没有可看的历史。" +
          "先提交一次(git add . && git commit -m \"init\")再查看。",
      }
    }
    if (!NOT_A_REPO.test(text)) throw err
    return {
      ok: false,
      reason: "not-a-git-repository",
      dir,
      message:
        "目录 " + dir + " 不是 git 仓库(或它的父目录里也没有 .git)。" +
        "请把 dir 换成仓库目录;若确实要在这里用 git,先执行 git init。",
    }
  }
}

export function apply(ctx: Ctx): void {
  ctx.log("git-helper-ts 装配完成")

  ctx.tool(
    {
      name: "git_status",
      summary: "查看 git 分支与工作区状态",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          dir: { type: "string", description: "git 仓库目录;相对路径按 /workspace 解析,也可给宿主绝对路径(工作区外仅完全权限)" },
          path: { type: "string", description: "可选:限制到相对仓库目录的 pathspec" },
        },
      },
    },
    (args: any) => {
      const { dir, pathspec } = gitArgs(args)
      const argv = ["status", "--porcelain=v1", "--branch"]
      if (pathspec) argv.push("--", pathspec)
      return gitRun(argv, dir)
    },
  )

  ctx.tool(
    {
      name: "git_diff",
      summary: "查看 git diff(可只取统计)",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          dir: { type: "string", description: "git 仓库目录;相对路径按 /workspace 解析,也可给宿主绝对路径(工作区外仅完全权限)" },
          path: { type: "string", description: "可选:限制到相对仓库目录的 pathspec" },
          stat: { type: "boolean", description: "只返回 --stat 摘要" },
        },
      },
    },
    (args: any) => {
      const { dir, pathspec } = gitArgs(args)
      const argv = ["diff"]
      if (args?.stat === true) argv.push("--stat")
      if (pathspec) argv.push("--", pathspec)
      return gitRun(argv, dir)
    },
  )

  ctx.tool(
    {
      name: "git_log",
      summary: "查看最近的 git 提交(one-line)",
      readOnly: true,
      input: {
        type: "object",
        properties: {
          dir: { type: "string", description: "git 仓库目录;相对路径按 /workspace 解析,也可给宿主绝对路径(工作区外仅完全权限)" },
          limit: { type: "integer", minimum: 1 },
        },
      },
    },
    (args: any) => {
      let limit = Number(args?.limit)
      if (!Number.isFinite(limit) || limit <= 0) limit = 10
      if (limit > 50) limit = 50
      // 兼容只把仓库路径塞进 path 的旧调用:绝对宿主路径当目录,否则仍用工作区。
      const hint = pathArg(args?.path)
      const dir = workDir(args?.dir) || (hint && isHostAbsolute(hint) ? workDir(hint) as string : "/workspace")
      return gitRun(["log", "--oneline", "-n", String(Math.trunc(limit))], dir)
    },
  )
}
