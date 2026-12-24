// 手写文件;词表类类型见 generated.d.ts(生成,勿手改)。
// Node 内置模块的最小环境声明:只用于开发期 tsc --noEmit 类型检查。
// 运行时由 ada_jsrt 的 nodemods 提供;真实 API 比这里宽,但插件不应依赖未声明的新 API。
// 不安装 @types/node:保持仓库零 npm 依赖、离线可 typecheck(只需 typescript 编译器)。

declare module "node:crypto" {
  export function randomUUID(): string
  export function randomBytes(size: number): any
  export function createHash(algorithm: string): any
  export function createHmac(algorithm: string, key: any): any
  export function pbkdf2Sync(password: any, salt: any, iterations: number, keylen: number, digest: string): any
  export function timingSafeEqual(a: any, b: any): boolean
}

declare module "node:url" {
  export const URL: any
  export const URLSearchParams: any
  export function fileURLToPath(url: any): string
}

declare module "node:http" {
  const http: any
  export default http
}
declare module "node:https" {
  const https: any
  export default https
}
declare module "node:zlib" {
  const zlib: any
  export default zlib
}
declare module "node:process" {
  const process: any
  export default process
}
declare module "node:fs" {
  const fs: any
  export default fs
}
declare module "node:path" {
  const path: any
  export default path
}
declare module "node:buffer" {
  export const Buffer: any
}

declare const Buffer: any
declare const process: any
