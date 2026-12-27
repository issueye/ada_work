// @ada/sdk — TS 插件契约的类型声明（纯类型，无运行时代码）。
//
// 用法:
//   import type { PluginContext, ToolSpec, ToolResult } from "@ada/sdk"
//   export function apply(ctx: PluginContext, config: MyConfig) { ... }
//
// 作者项目的 tsconfig 需要把 "@ada/sdk" 映射到本文件:
//   "paths": { "@ada/sdk": ["path/to/ada_go/sdk/ts/index.d.ts"] }
// 模块声明 (ada:fs / ada:llm / ...) 在同目录 modules.d.ts,由本文件引用引入。
// 运行时由 ada_go/platform/bridge 注入这些模块;类型必须与 bridge 的 JS 包装保持同源。
//
// 手写/生成边界:本文件与 modules.d.ts、shims.d.ts 是手写(PluginContext
// 方法面与 ada:* 模块签名对应 bridge 的 JS 包装,无可枚举词表);
// 词表与声明形状(host 命名空间、caps、信任等级、内核错误码、服务版本
// 声明 provideVersions/inject.versions 等)在 generated.d.ts,由 Go 侧
// 契约生成(勿手改,见其文件头),经下面的 export * 并入 @ada/sdk。

/// <reference path="./modules.d.ts" />
/// <reference path="./shims.d.ts" />

export * from "./generated"

export type MaybePromise<T> = T | Promise<T>

/** 释放函数:与 ctx.effect / 各种 disposer 配套。 */
export type Disposer = () => MaybePromise<void>

/** Effect:在 apply 期间登记,插件卸载时按逆序调用。 */
export type EffectCleanup = (ctx?: unknown) => MaybePromise<void>

export interface ToolSpec {
  /** 模型可见的稳定工具名。 */
  name: string
  /** 一句话摘要(工具索引/系统提示使用)。 */
  summary?: string
  description?: string
  /** JSON Schema 对象;缺省是空对象。 */
  input?: Record<string, any>
  /** 只读工具参与并行/审批判断。 */
  readOnly?: boolean
  /** 工具超时(毫秒);缺省由 tools seam 的默认值决定。 */
  timeoutMs?: number
  /**
   * 语义 tag 声明(批 4):"write"=会落盘改动,"validation"=跑验证。
   * 宿主机器人汇报据此判定改动/验证段——第三方工具声明后与内置
   * 工具同口径进汇报;未声明不猜(只对内置默认名单兜底)。
   * 形状:小写字母/数字/-/_;写错在注册期报错,不静默丢弃。
   */
  tags?: ToolTag[]
}

export interface ToolResult {
  status?: "ok" | "error" | "timeout" | "denied" | string
  content?: string | Array<Record<string, any>>
  details?: unknown
  terminate?: boolean
  usage?: Record<string, any>
}

/** 工具 handler 可以返回字符串、结构化 ToolResult,或其它可 JSON 序列化的值。 */
export type ToolHandler = (args: any) => MaybePromise<string | ToolResult | object | undefined>

export interface ToolOptions {
  timeoutMs?: number
}

export interface WatchOptions {
  /** true:事件到达时宿主先返回,处理放到插件自己的后台队列。 */
  background?: boolean
  /** 后台处理预算(毫秒),默认 30s、上限 120s。 */
  timeoutMs?: number
}

/**
 * ctx.waterfall 的模式:
 * - mandatory(缺省):worker 正忙时排队/超时失败,绝不跳过;
 * - best-effort:提示词增强类改写,worker 正忙时允许宿主直接 next(input)。
 */
export type WaterfallMode = "mandatory" | "best-effort"

export interface WaterfallOptions {
  /** 越大越先执行,0 与省略等价。 */
  priority?: number
  /** 覆盖 kernel 默认 2s 的监听器上限,最大 10000。 */
  timeoutMs?: number
  mode?: WaterfallMode
}

export type Next<T = any> = (value?: any) => T

export type WaterfallHandler<T = any> = (input: T, next: Next<T>) => T

export interface WatchHandler<T = any> {
  (payload: T): MaybePromise<void | any>
}

export interface ContextStore {
  get(key: string): any
  set(key: string, value: unknown): void
  /** 别名:ada:store 用 remove,ctx.store 用 delete。 */
  delete(key: string): void
  list(prefix?: string): any
}

export type LogFn = (message: any, ...args: any[]) => void

/**
 * JS 插件 apply(ctx, config) 的 ctx。
 *
 * 所有注册都只允许在 apply 期间发生;运行期只能调用 emit / store 等
 * 已经提交后的能力。状态不要放模块级变量(同一 runtime 跨会话共享)。
 */
export interface PluginContext {
  readonly log: LogFn
  /** 注册一个给模型调用的工具。 */
  tool(spec: ToolSpec, handler: ToolHandler): void
  /** 提供一个 JS 服务(对象的方法可被 Go 侧调用;目前 control/compaction/session.projection 有专用适配)。 */
  provide(name: string, value: unknown): void
  /** 广播事件(观察点);运行期也可调用。 */
  emit(event: string, payload?: unknown): void
  /** 同步事件监听;options.background 时走后台队列。 */
  on<T = any>(event: string, handler: WatchHandler<T>, options?: WatchOptions): void
  /** 登记卸载清理函数(apply 期间)。 */
  effect(label: string, cleanup: EffectCleanup): void
  /** 插件私有、进程内 KV;重启后不保留。 */
  readonly store: ContextStore
  /**
   * 会话级 KV:同一套 get/set/delete/list,但作用域是当前会话。
   *
   * 没有会话上下文时调用会抛错(不会回落到全局 store);作用域按 LRU 有上限,
   * 被淘汰会话的数据会丢——它只适合「可重建的派生状态」,不是持久存储。
   */
  readonly sessionStore: ContextStore
  /** 注册 waterfall 中间件;third 参数为优先级或选项对象。 */
  waterfall<T = any>(event: string, handler: WaterfallHandler<T>, priorityOrOptions?: number | WaterfallOptions): void
}

export type PluginApply<C = any> = (ctx: PluginContext, config: C) => MaybePromise<void>

/** `ada:tools` 的 invoke 结果(原始 JSON 形状由宿主 tools.Result 决定)。 */
export interface ToolInvokeResult {
  status?: string
  content?: Array<Record<string, any>>
  details?: unknown
  [key: string]: any
}

/** `ada:llm.complete` 的返回(宿主 llmCompleteResult)。 */
export interface LLMCompleteResult {
  text: string
  model: string
  usage?: Record<string, any>
  finish?: string
}

export interface SessionInfo {
  id?: string
  [key: string]: any
}

/** 常见错误码的 TS 形态;JS 抛普通 Error 时宿主可能不保留 code。 */
export type AdaErrorCode =
  | "EUNIMPLEMENTED"
  | "EINVALID"
  | "EUNAVAILABLE"
  | "EAUTH"
  | "ERATELIMIT"
  | "ECONTEXT"
  | "ECANCELED"
  | "ETIMEOUT"
  | "EDENIED"
  | "ESCHEMA"
  | "EINTERNAL"
  | "ELIMIT"

export interface AdaError extends Error {
  /** seam 层码(AdaErrorCode,手写)或内核层码(KernelErrorCode,生成)。 */
  code?: AdaErrorCode | import("./generated").KernelErrorCode | string
}
