// 手写文件(ada:* 模块签名对应 bridge 的 JS 包装);词表类类型见 generated.d.ts(生成,勿手改)。
// ada:* 注入模块的环境声明。
//
// 这些模块由 ada_go/platform/bridge 的 moejs 注入模块提供;不是 npm 包。
// tsconfig 把本文件包含进程序即可让 `import { read } from "ada:fs"` 等通过类型检查。
// 参数/返回类型标记 any 的地方是宿主 JSON 透传的宽松面(避免把 Go 结构体钉死)。

declare module "ada:fs" {
  export function read(path: string): string
  export function write(path: string, content: string, createDirs?: boolean): any
  export function edit(path: string, oldText: string, newText: string, all?: boolean): any
  export function search(query: string, path?: string, limit?: number): any
  export function list(path?: string, recursive?: boolean, limit?: number): any
}

declare module "ada:shell" {
  export interface ShellSession {
    id: string
    write(data: string): Promise<number>
    read(options?: { maxBytes?: number; timeoutMs?: number }): Promise<{ data: any; eof: boolean }>
    stderr(): Promise<string>
    kill(): Promise<void>
    close(): Promise<void>
    wait(options?: { timeoutMs?: number }): Promise<{ exitCode: number; durationMs: number; truncated: boolean }>
  }
  export function run(program: string, args?: string[], dir?: string): Promise<any>
  export function exec(program: string, args?: string[], dir?: string, options?: any): Promise<any>
  export function open(
    program: string,
    args?: string[],
    options?: { dir?: string; env?: Record<string, string>; timeoutMs?: number; noIdleTimeout?: boolean },
  ): Promise<ShellSession>
  export function platform(): string
}

declare module "ada:env" {
  export function expand(text: string): string
}

declare module "ada:tools" {
  export function list(): any
  export function invoke(name: string, args?: any, options?: { timeoutMs?: number }): Promise<any>
}

declare module "ada:llm" {
  export function complete(messages: any[], options?: { model?: string; maxTokens?: number; temperature?: number }): Promise<any>
}

declare module "ada:session" {
  export function current(): any | null
  export function append(kind: string, data?: any): number
  export function history(from?: number, limit?: number): any
  export function recent(limit?: number): any
}

declare module "ada:prompt" {
  export function hasSystemSection(messages: any[], marker: string): boolean
  export function section(title: string, body: string, order?: number, key?: string): void
  export function insertSystemSection(messages: any[], marker: string, text: string): any[]
  export function appendSystemSection(messages: any[], marker: string, text: string): any[]
}

declare module "ada:ask" {
  export function ask(spec: any): Promise<any>
  export function notify(spec: any): void
}

declare module "ada:plan" {
  export function get(): any | null
  export function set(plan: any): any
  export function update(index: number, status: string): any
}

// 契约修订(append-only)独立命名空间:清单 host 须声明 "brief"
// 并经同意面批准,只声明 "session" 拿不到契约写能力。
declare module "ada:brief" {
  export function amendBrief(spec: {
    section: "deliverable" | "acceptance"
    text: string
    supersedes?: string
    reason: string
  }): any
}

declare module "ada:workspace" {
  export function info(): any
  export function list(): any
}

declare module "ada:sched" {
  export function next(cron: string, from?: string): string
}

declare module "ada:subagent" {
  export function run(spec: any): Promise<any>
}

declare module "ada:jobs" {
  export function run(spec: any): any
  export function get(id: string): any
  export function list(includeDone?: boolean): any
  export function wait(id: string, timeoutMs?: number): Promise<any>
  export function cancel(id: string): any
  export function takeCompleted(): any
}

declare module "ada:host" {
  export function read(path: string, line?: number, limit?: number): any
  export function write(path: string, content: string): any
  export function caps(): any
  // invoke 调宿主反向方法:方法必须在清单 hostMethods 声明
  // (精确名如 "bot.send",或尾部通配如 "memory.*"),未声明 EDENIED。
  export function invoke(method: string, params?: any, options?: { progress?: string }): any
}

declare module "ada:store" {
  export function get(key: string): any
  export function set(key: string, value: unknown): void
  export function remove(key: string): void
  export function list(prefix?: string): any
}

declare module "ada:secrets" {
  export function get(name: string): string
  export function has(name: string): boolean
}

declare module "ada:tool" {
  export function errText(err: unknown): string
  export function ok(text: string): { status: "ok"; content: string }
  export function fail(text: string): { status: "error"; content: string }
  export function denied(text: string): { status: "denied"; content: string }
  export function clip(s: string, max: number, marker?: string): string
  export function clipRunes(s: string, n: number): string
}
