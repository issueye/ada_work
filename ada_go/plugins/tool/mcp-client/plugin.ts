// mcp-client:MCP(Model Context Protocol)客户端插件。
//
// 按配置连接 stdio 或 Streamable HTTP 的 MCP server,把 tools/list 注册进
// tools seam,调用时转发 tools/call。工具名形如 mcp__<server>__<tool>。
// 它不做策略:工具调用仍走 tools.Registry 的 guard/approval/超时链。
//
// 与 Go 版的分工:
//   - stdio 走 ada:shell.open(同一套 shell seam/sandbox/guard 门禁,不绕过策略);
//   - 配置文件经 ada:fs 贡献者(dispatch)读,CLI 只把 mcp.json 文件本身加入只读白名单;
//   - ${VAR} 展开走 ada:env.expand(宿主受控展开,拒绝密钥类变量),不是放开 process.env。

import { open as openShell } from "ada:shell"
import { expand as expandEnv } from "ada:env"

const PLUGIN_NAME = "mcp-client"
// 握手契约的单一出处是 ada_go/platform/mcpproto(Go 探针直接引用);
// TS 无法共享代码,这里的字面量由 mcpproto 的一致性测试锁定,改契约先改那边。
const PROTOCOL_VERSION = "2025-06-18"
const DEFAULT_STARTUP_TIMEOUT_MS = 20000
const DEFAULT_CALL_TIMEOUT_MS = 60000
const MAX_TOOLS = 512
const MAX_SUMMARY_RUNES = 600
const MAX_RESULT_RUNES = 64 << 10
const DEFAULT_FILE = ".ada/mcp.json"

type Ctx = {
  log: (msg: string) => void
  tool: (spec: any, handler: (args: any) => any) => void
}

type ServerConfig = {
  command?: string
  args?: string[]
  env?: Record<string, string>
  url?: string
  headers?: Record<string, string>
  timeoutMs?: number
  enabled?: boolean
}

type Config = {
  servers: Record<string, ServerConfig>
  mcpServers: Record<string, ServerConfig>
  prefix: string
  file: string
  startupTimeoutMs: number
  callTimeoutMs: number
}

type Transport = {
  call: (method: string, params: any, timeoutMs: number) => Promise<any>
  notify: (method: string, params: any, timeoutMs: number) => Promise<void>
  close: () => Promise<void>
  setProtocol: (v: string) => void
}

type Connection = {
  name: string
  tr: Transport
  timeout: number
}

function errText(err: any): string {
  if (err && typeof err === "object" && typeof err.message === "string") return err.message
  return String(err)
}

function rpcErrorText(e: any): string {
  const code = e && e.code !== undefined ? e.code : 0
  const msg = e && e.message !== undefined ? String(e.message) : ""
  return "MCP 错误 " + String(code) + ": " + msg
}

// decodeID 兼容字符串/数字 id;服务端通常回显客户端 id。
function decodeID(raw: any): number | null {
  if (typeof raw === "number" && Number.isInteger(raw)) return raw
  if (typeof raw === "string" && /^-?\d+$/.test(raw.trim())) {
    const n = Number(raw.trim())
    return Number.isInteger(n) ? n : null
  }
  return null
}

function isObj(v: any): boolean {
  return v !== null && typeof v === "object" && !Array.isArray(v)
}

function optString(obj: any, key: string, where: string): string | undefined {
  const v = obj[key]
  if (v === undefined || v === null) return undefined
  if (typeof v !== "string") throw new Error("mcp-client: " + where + "." + key + " 必须是字符串")
  return v
}

function optInt(obj: any, key: string, where: string): number | undefined {
  const v = obj[key]
  if (v === undefined || v === null) return undefined
  if (typeof v !== "number" || !Number.isFinite(v) || !Number.isInteger(v)) {
    throw new Error("mcp-client: " + where + "." + key + " 必须是整数")
  }
  return v
}

function optStringList(obj: any, key: string, where: string): string[] | undefined {
  const v = obj[key]
  if (v === undefined || v === null) return undefined
  if (!Array.isArray(v)) throw new Error("mcp-client: " + where + "." + key + " 必须是字符串数组")
  const out: string[] = []
  for (const item of v) {
    if (typeof item !== "string") throw new Error("mcp-client: " + where + "." + key + " 必须是字符串数组")
    out.push(item)
  }
  return out
}

function optStringMap(obj: any, key: string, where: string): Record<string, string> | undefined {
  const v = obj[key]
  if (v === undefined || v === null) return undefined
  if (!isObj(v)) throw new Error("mcp-client: " + where + "." + key + " 必须是字符串映射")
  const out: Record<string, string> = {}
  for (const k of Object.keys(v)) {
    if (typeof v[k] !== "string") throw new Error("mcp-client: " + where + "." + key + " 必须是字符串映射")
    out[k] = v[k]
  }
  return out
}

function normalizeServer(raw: any, where: string): ServerConfig {
  if (raw === undefined || raw === null) return {}
  if (!isObj(raw)) throw new Error("mcp-client: " + where + " 必须是对象")
  const sc: ServerConfig = {}
  const command = optString(raw, "command", where)
  if (command !== undefined) sc.command = command
  const url = optString(raw, "url", where)
  if (url !== undefined) sc.url = url
  const args = optStringList(raw, "args", where)
  if (args !== undefined) sc.args = args
  const env = optStringMap(raw, "env", where)
  if (env !== undefined) sc.env = env
  const headers = optStringMap(raw, "headers", where)
  if (headers !== undefined) sc.headers = headers
  const timeoutMs = optInt(raw, "timeoutMs", where)
  if (timeoutMs !== undefined) sc.timeoutMs = timeoutMs
  if (raw.enabled !== undefined && raw.enabled !== null) {
    if (typeof raw.enabled !== "boolean") throw new Error("mcp-client: " + where + ".enabled 必须是布尔值")
    sc.enabled = raw.enabled
  }
  return sc
}

function normalizeServerMap(raw: any, where: string): Record<string, ServerConfig> {
  if (raw === undefined || raw === null) return {}
  if (!isObj(raw)) throw new Error("mcp-client: " + where + " 必须是对象")
  const out: Record<string, ServerConfig> = {}
  for (const name of Object.keys(raw)) out[name] = normalizeServer(raw[name], where + "." + name)
  return out
}

function normalizeConfig(raw: any): Config {
  if (raw === undefined || raw === null) raw = {}
  if (!isObj(raw)) throw new Error("mcp-client: 配置必须是对象")
  return {
    servers: normalizeServerMap(raw.servers, "config.servers"),
    mcpServers: normalizeServerMap(raw.mcpServers, "config.mcpServers"),
    prefix: optString(raw, "prefix", "config") || "",
    file: optString(raw, "file", "config") || "",
    startupTimeoutMs: optInt(raw, "startupTimeoutMs", "config") || 0,
    callTimeoutMs: optInt(raw, "callTimeoutMs", "config") || 0,
  }
}

// hostFS 返回宿主的 fs 能力;没有 fs 服务时返回 null。
function hostFS(): any {
  const host = (globalThis as any).__adaHost
  if (!host || typeof host.dispatch !== "function") return null
  return {
    read: (path: string) =>
      JSON.parse(host.dispatch("fs", "read", JSON.stringify({ path: String(path) }))).value,
  }
}

function workspacePath(file: string): string {
  if (file.startsWith("/") || /^[A-Za-z]:[\\/]/.test(file)) return file
  return "/workspace/" + file.replace(/^\.\//, "")
}

// readMCPFile 读桌面管理页写的同一个文件;不存在表示还没配,不是错误。
function readMCPFile(path: string): Record<string, ServerConfig> {
  const fs = hostFS()
  if (!fs) {
    if (path === DEFAULT_FILE) return {}
    throw new Error("fs 服务不可用,无法读取 MCP 配置 " + path)
  }
  let raw: string
  try {
    raw = fs.read(workspacePath(path))
  } catch (err) {
    const msg = errText(err)
    if (msg.indexOf("ENOENT") >= 0 || msg.indexOf("路径不存在") >= 0) return {}
    // fs 服务缺席/未被 host 白名单授权:与旧 __adaHost.fs 不存在同义。
    if (msg.indexOf("fs 服务不可用") >= 0 || msg.indexOf("未被清单 host 白名单授权") >= 0) {
      if (path === DEFAULT_FILE) return {}
      throw new Error("fs 服务不可用,无法读取 MCP 配置 " + path)
    }
    throw err
  }
  let doc: any
  try {
    doc = JSON.parse(raw)
  } catch (err) {
    throw new Error("不是合法 JSON: " + errText(err))
  }
  if (!isObj(doc)) throw new Error("顶层必须是对象")
  const out: Record<string, ServerConfig> = {}
  const servers = normalizeServerMap(doc.servers, "file.servers")
  for (const name of Object.keys(servers)) out[name] = servers[name]
  const alias = normalizeServerMap(doc.mcpServers, "file.mcpServers")
  for (const name of Object.keys(alias)) {
    if (!Object.prototype.hasOwnProperty.call(out, name)) out[name] = alias[name]
  }
  return out
}

function runeCount(s: string): number {
  let n = 0
  for (const _ch of s) n++
  return n
}

function safeName(s: string): string {
  let x = String(s).trim().replace(/[^A-Za-z0-9_-]/g, "_")
  x = x.replace(/^_+|_+$/g, "")
  return x === "" ? "x" : x
}

function toolName(prefix: string, server: string, tool: string): string {
  return safeName(prefix) + "__" + safeName(server) + "__" + safeName(tool)
}

function toolSummary(server: string, t: any): string {
  let s = typeof t.description === "string" ? t.description.trim() : ""
  if (s === "") s = "MCP 工具 " + (typeof t.name === "string" ? t.name : "")
  s = "[" + server + "] " + s
  const rs = Array.from(s)
  if (rs.length > MAX_SUMMARY_RUNES) s = rs.slice(0, MAX_SUMMARY_RUNES).join("") + "…"
  return s
}

function errorResult(msg: string): any {
  return { status: "error", content: [{ kind: "text", text: msg }] }
}

function toResult(res: any): any {
  const status = res.isError ? "error" : "ok"
  const blocks: any[] = []
  const content = Array.isArray(res.content) ? res.content : []
  for (const c of content) {
    if (!isObj(c)) continue
    const type = typeof c.type === "string" ? c.type : ""
    if (type === "text") {
      if (typeof c.text === "string" && c.text !== "") blocks.push({ kind: "text", text: c.text })
    } else if (type === "resource") {
      if (isObj(c.resource)) {
        let text = typeof c.resource.text === "string" ? c.resource.text : ""
        if (text === "") {
          text = "[resource] " + String(c.resource.uri || "") + " (" + String(c.resource.mimeType || "") + ")"
        }
        blocks.push({ kind: "text", text })
      }
    } else if (type === "image") {
      const len = typeof c.data === "string" ? c.data.length : 0
      blocks.push({ kind: "text", text: "[image] " + String(c.mimeType || "") + " (" + len + " base64 字节,未内联)" })
    } else if (type === "audio") {
      const len = typeof c.data === "string" ? c.data.length : 0
      blocks.push({ kind: "text", text: "[audio] " + String(c.mimeType || "") + " (" + len + " base64 字节,未内联)" })
    } else {
      blocks.push({ kind: "text", text: "[" + type + "] 未支持的 MCP 内容类型" })
    }
  }
  if (res.structuredContent !== undefined && res.structuredContent !== null) {
    blocks.push({ kind: "text", text: "structuredContent: " + JSON.stringify(res.structuredContent) })
  }
  if (blocks.length === 0) blocks.push({ kind: "text", text: "(MCP 工具没有返回内容)" })
  const text = blocks.map((b) => b.text).join("\n")
  if (runeCount(text) > MAX_RESULT_RUNES) {
    const cut = Array.from(text).slice(0, MAX_RESULT_RUNES).join("")
    return { status, content: [{ kind: "text", text: cut + "\n…(已截断)" }] }
  }
  return { status, content: blocks }
}

function expectObject(res: any, method: string): any {
  if (res === null || res === undefined) return {}
  if (!isObj(res)) throw new Error("MCP 结果解码失败(" + method + ")")
  return res
}

async function readBody(res: any, limit: number): Promise<string> {
  try {
    const text = await res.text()
    const buf = Buffer.from(text, "utf8")
    if (buf.length > limit) return buf.subarray(0, limit).toString("utf8").trim()
    return text.trim()
  } catch (_err) {
    return ""
  }
}

// readSSEResponse 从 SSE 里等第一条 id 匹配的 JSON-RPC 响应;日志/通知夹在流里只能跳过。
async function readSSEResponse(res: any, wantID: number, deadline: number): Promise<any> {
  if (!res.body || typeof res.body.getReader !== "function") throw new Error("MCP SSE 响应没有可读流")
  const reader = res.body.getReader()
  let buf = Buffer.alloc(0)
  let data: string[] = []
  const dispatch = (): { found: boolean; result?: any } => {
    if (data.length === 0) return { found: false }
    const raw = data.join("\n")
    data = []
    if (raw.trim() === "[DONE]") return { found: false }
    let rpc: any
    try {
      rpc = JSON.parse(raw)
    } catch (_err) {
      return { found: false }
    }
    const id = decodeID(rpc && rpc.id)
    if (id === null || id !== wantID) return { found: false }
    if (rpc.error) throw new Error(rpcErrorText(rpc.error))
    return { found: true, result: rpc.result }
  }
  try {
    for (;;) {
      if (deadline > 0 && Date.now() > deadline) throw new Error("MCP SSE 调用超时")
      const chunk = await reader.read()
      if (chunk.done) break
      buf = Buffer.concat([buf, Buffer.from(chunk.value)])
      if (buf.length > 16 * 1024 * 1024) throw new Error("MCP SSE 响应行过长")
      for (;;) {
        const idx = buf.indexOf(0x0a)
        if (idx < 0) break
        let line = buf.subarray(0, idx).toString("utf8")
        buf = buf.subarray(idx + 1)
        if (line.endsWith("\r")) line = line.slice(0, -1)
        if (line === "") {
          const got = dispatch()
          if (got.found) return got.result
          continue
        }
        if (line.startsWith("data:")) data.push(line.slice(5).trim())
      }
    }
    if (buf.length > 0) {
      let line = buf.toString("utf8")
      if (line.endsWith("\r")) line = line.slice(0, -1)
      if (line.startsWith("data:")) data.push(line.slice(5).trim())
    }
    const got = dispatch()
    if (got.found) return got.result
    throw new Error("MCP SSE 未返回 id=" + wantID + " 的响应")
  } finally {
    try { await reader.cancel() } catch (_err) {}
  }
}

class HttpTransport implements Transport {
  url: string
  headers: Record<string, string>
  timeoutMs: number
  proto = PROTOCOL_VERSION
  nextId = 0
  session = ""

  constructor(url: string, headers: Record<string, string>, timeoutMs: number) {
    this.url = url
    this.headers = headers
    this.timeoutMs = timeoutMs
  }

  setProtocol(v: string): void {
    if (v.trim() !== "") this.proto = v
  }

  private headersFor(): Record<string, string> {
    const h: Record<string, string> = {
      "Content-Type": "application/json",
      "Accept": "application/json, text/event-stream",
      "MCP-Protocol-Version": this.proto,
    }
    for (const k of Object.keys(this.headers)) h[k] = this.headers[k]
    if (this.session !== "") h["Mcp-Session-Id"] = this.session
    return h
  }

  // doFetch 返回响应和清理函数:超时计时器要覆盖**响应体消费**,
  // 旧实现拿到响应头就 clearTimeout,body 永不结束时请求会永久挂住。
  private async doFetch(raw: string, timeoutMs: number): Promise<{ res: any; cleanup: () => void }> {
    const timeout = timeoutMs > 0 ? timeoutMs : this.timeoutMs
    const controller = new AbortController()
    const timer = setTimeout(() => {
      try { controller.abort() } catch (_err) {}
    }, timeout > 0 ? timeout : DEFAULT_CALL_TIMEOUT_MS)
    try {
      const res = await fetch(this.url, {
        method: "POST",
        headers: this.headersFor(),
        body: raw,
        signal: controller.signal,
      })
      const sid = res.headers.get("mcp-session-id")
      if (sid) this.session = sid
      return { res: res, cleanup: () => clearTimeout(timer) }
    } catch (err) {
      clearTimeout(timer)
      throw new Error("MCP HTTP 请求失败(" + this.url + "): " + errText(err))
    }
  }

  async call(method: string, params: any, timeoutMs: number): Promise<any> {
    const id = ++this.nextId
    const raw = JSON.stringify({ jsonrpc: "2.0", id: id, method: method, params: params })
    try {
      const { res, cleanup } = await this.doFetch(raw, timeoutMs)
      try {
        if (res.status === 202) return null
        const ctype = String(res.headers.get("content-type") || "").toLowerCase()
        const deadline = timeoutMs > 0 ? Date.now() + timeoutMs : 0
        if (ctype.indexOf("text/event-stream") >= 0) return await readSSEResponse(res, id, deadline)
        if (res.status < 200 || res.status >= 300) {
          const body = await readBody(res, 512)
          throw new Error("MCP HTTP " + method + " 返回 " + res.status + ": " + body)
        }
        let rpc: any
        try {
          rpc = await res.json()
        } catch (err) {
          throw new Error("MCP HTTP 响应解码失败(" + method + "): " + errText(err))
        }
        if (rpc && rpc.error) throw new Error(rpcErrorText(rpc.error))
        const got = decodeID(rpc && rpc.id)
        if (got !== null && got !== id) {
          throw new Error("MCP HTTP 响应 id 不匹配(期望 " + id + ",得到 " + got + ")")
        }
        return rpc && Object.prototype.hasOwnProperty.call(rpc, "result") ? rpc.result : undefined
      } finally {
        cleanup()
      }
    } catch (err) {
      if (errText(err).indexOf("aborted") >= 0 || errText(err).indexOf("abort") >= 0) {
        throw new Error("MCP HTTP 调用超时")
      }
      throw err
    }
  }

  async notify(method: string, params: any, timeoutMs: number): Promise<void> {
    const raw = JSON.stringify({ jsonrpc: "2.0", method: method, params: params })
    const { res, cleanup } = await this.doFetch(raw, timeoutMs)
    try {
      if (res.status === 202 || res.status === 204) return
      if (res.status < 200 || res.status >= 300) {
        const body = await readBody(res, 512)
        throw new Error("MCP HTTP 通知 " + method + " 返回 " + res.status + ": " + body)
      }
      // 通知可能带响应体;读完/丢弃都行,但要在超时内完成。
      await readBody(res, 512)
    } finally {
      cleanup()
    }
  }

  async close(): Promise<void> {}
}

class StdioTransport implements Transport {
  name: string
  session: any
  nextId = 0
  buf: any = Buffer.alloc(0)
  eof = false
  closed = false
  // queue 让同一 stdio server 的请求按到达顺序执行:共享读缓冲不能同时被
  // 两个调用消费(会互相吃掉 id 不匹配的响应)。排队时间不计入调用超时。
  queue: Promise<void> = Promise.resolve()

  constructor(name: string, session: any) {
    this.name = name
    this.session = session
  }

  static async start(name: string, command: string, args: string[], env: Record<string, string>): Promise<StdioTransport> {
    let sess: any
    try {
      sess = await openShell(command, args, { env: env, noIdleTimeout: true })
    } catch (err) {
      throw new Error("启动 MCP server " + name + " 失败: " + errText(err))
    }
    return new StdioTransport(name, sess)
  }

  setProtocol(_v: string): void {}

  // exclusive 串行化同一 transport 的操作:关闭/超时只影响本次调用,排队者
  // 在拿到执行权之后才开始计算自己的 deadline。
  private async exclusive<T>(fn: () => Promise<T>): Promise<T> {
    const prior = this.queue
    let release: () => void = () => {}
    this.queue = new Promise<void>((resolve) => { release = resolve })
    await prior
    try {
      return await fn()
    } finally {
      release()
    }
  }

  private async stderrTail(): Promise<string> {
    try {
      const text = String(await this.session.stderr() || "")
      const tail = text.trim()
      return tail === "" ? "" : " (stderr: " + tail.slice(-300) + ")"
    } catch (_err) {
      return ""
    }
  }

  private async write(raw: string): Promise<void> {
    if (this.closed) throw new Error("MCP server \"" + this.name + "\" 已退出")
    try {
      await this.session.write(raw + "\n")
    } catch (err) {
      throw new Error("写入 MCP server \"" + this.name + "\": " + errText(err) + (await this.stderrTail()))
    }
  }

  private async readLine(deadline: number): Promise<string | null> {
    for (;;) {
      const idx = this.buf.indexOf(0x0a)
      if (idx >= 0) {
        const lineBuf = this.buf.subarray(0, idx)
        this.buf = this.buf.subarray(idx + 1)
        let line = lineBuf.toString("utf8")
        if (line.endsWith("\r")) line = line.slice(0, -1)
        return line
      }
      if (this.eof) {
        if (this.buf.length > 0) {
          let line = this.buf.toString("utf8")
          this.buf = Buffer.alloc(0)
          if (line.endsWith("\r")) line = line.slice(0, -1)
          return line
        }
        return null
      }
      const remaining = deadline - Date.now()
      if (!(remaining > 0)) throw new Error("MCP 调用超时")
      let chunk: any
      try {
        chunk = await this.session.read({ maxBytes: 64 * 1024, timeoutMs: remaining })
      } catch (err) {
        const msg = errText(err)
        if (msg.indexOf("deadline") >= 0 || msg.indexOf("超时") >= 0) throw new Error("MCP 调用超时")
        throw err
      }
      if (chunk.eof) {
        this.eof = true
        continue
      }
      this.buf = Buffer.concat([this.buf, chunk.data])
      if (this.buf.length > 16 * 1024 * 1024) throw new Error("MCP 响应行过长")
    }
  }

  async call(method: string, params: any, timeoutMs: number): Promise<any> {
    const timeout = timeoutMs > 0 ? timeoutMs : DEFAULT_CALL_TIMEOUT_MS
    return await this.exclusive(async () => {
      const id = ++this.nextId
      const deadline = Date.now() + timeout
      await this.write(JSON.stringify({ jsonrpc: "2.0", id: id, method: method, params: params }))
      for (;;) {
        const line = await this.readLine(deadline)
        if (line === null) throw new Error("MCP server \"" + this.name + "\" 已关闭")
        const trimmed = line.trim()
        if (trimmed === "") continue
        let msg: any
        try {
          msg = JSON.parse(trimmed)
        } catch (_err) {
          continue
        }
        if (!isObj(msg)) continue
        const got = decodeID(msg.id)
        if (got === null || got !== id) continue
        if (msg.error) throw new Error(rpcErrorText(msg.error))
        return msg.result
      }
    })
  }

  async notify(method: string, params: any, _timeoutMs: number): Promise<void> {
    await this.exclusive(async () => {
      await this.write(JSON.stringify({ jsonrpc: "2.0", method: method, params: params }))
    })
  }

  async close(): Promise<void> {
    if (this.closed) return
    this.closed = true
    try {
      await this.session.close()
    } catch (_err) {}
  }
}

async function listTools(tr: Transport, timeoutMs: number): Promise<any[]> {
  const out: any[] = []
  let cursor = ""
  for (let page = 0; page < 50; page++) {
    const params: any = {}
    if (cursor !== "") params.cursor = cursor
    const res = expectObject(await tr.call("tools/list", params, timeoutMs), "tools/list")
    if (Array.isArray(res.tools)) out.push(...res.tools)
    const next = typeof res.nextCursor === "string" ? res.nextCursor : ""
    if (next === "") return out
    cursor = next
  }
  throw new Error("tools/list 分页超过 50 页")
}

async function connect(name: string, sc: ServerConfig, startupTimeout: number, callTimeout: number): Promise<Connection> {
  const command = (sc.command || "").trim()
  const url = expandEnv(sc.url || "").trim()
  if (command !== "" && url !== "") throw new Error("command 与 url 只能选一个")
  let timeout = callTimeout
  if (sc.timeoutMs !== undefined && sc.timeoutMs > 0) timeout = sc.timeoutMs
  let tr: Transport
  if (url !== "") {
    const headers: Record<string, string> = {}
    for (const k of Object.keys(sc.headers || {})) headers[k] = expandEnv((sc.headers as any)[k])
    tr = new HttpTransport(url, headers, timeout)
  } else {
    if (command === "") throw new Error("缺少 command 或 url")
    const args: string[] = (sc.args || []).map((a) => expandEnv(a))
    const env: Record<string, string> = {}
    for (const k of Object.keys(sc.env || {})) env[k] = expandEnv((sc.env as any)[k])
    tr = await StdioTransport.start(name, command, args, env)
  }
  try {
    const initRes = expectObject(
      await tr.call(
        "initialize",
        {
          protocolVersion: PROTOCOL_VERSION,
          capabilities: {},
          clientInfo: { name: PLUGIN_NAME, version: "0.1.0" },
        },
        startupTimeout,
      ),
      "initialize",
    )
    const pv = initRes.protocolVersion
    if (typeof pv !== "string" || pv === "") throw new Error("initialize 没有返回 protocolVersion")
    tr.setProtocol(pv)
    await tr.notify("notifications/initialized", {}, 5000)
    return { name: name, tr: tr, timeout: timeout }
  } catch (err) {
    try { await tr.close() } catch (_err) {}
    throw err
  }
}

async function callTool(conn: Connection, remote: string, rawArgs: any): Promise<any> {
  let args: any = rawArgs
  if (args === undefined || args === null) args = {}
  try {
    const res = expectObject(
      await conn.tr.call("tools/call", { name: remote, arguments: args }, conn.timeout),
      "tools/call",
    )
    return toResult(res)
  } catch (err) {
    return errorResult("MCP 调用 " + conn.name + "/" + remote + " 失败: " + errText(err))
  }
}

export async function apply(ctx: Ctx, rawConfig: any): Promise<void> {
  const conf = normalizeConfig(rawConfig)
  let servers = conf.servers
  if (Object.keys(servers).length === 0) servers = conf.mcpServers
  if (Object.keys(servers).length === 0) {
    const path = conf.file.trim() || DEFAULT_FILE
    try {
      servers = readMCPFile(path)
    } catch (err) {
      throw new Error("mcp-client: 读取 MCP 配置 " + path + " 失败: " + errText(err))
    }
  }
  const startup = conf.startupTimeoutMs > 0 ? conf.startupTimeoutMs : DEFAULT_STARTUP_TIMEOUT_MS
  const callTimeout = conf.callTimeoutMs > 0 ? conf.callTimeoutMs : DEFAULT_CALL_TIMEOUT_MS
  const prefix = conf.prefix.trim() || "mcp"
  const registered: Record<string, boolean> = {}
  for (const name of Object.keys(servers).sort()) {
    const sc = servers[name]
    if (sc.enabled === false) continue
    let conn: Connection | null = null
    let registeredCount = 0
    try {
      conn = await connect(name, sc, startup, callTimeout)
      // 装配期用 startupTimeout:tools/list 卡住的 server 不应吃掉整个装配预算。
      const tools = await listTools(conn.tr, startup)
      if (tools.length > MAX_TOOLS) throw new Error("工具数 " + tools.length + " 超过上限 " + MAX_TOOLS)
      const defs: { name: string; t: any }[] = []
      const localNames: Record<string, boolean> = {}
      for (const t of tools) {
        if (!isObj(t)) throw new Error("MCP 结果解码失败(tools/list)")
        if (t.name !== undefined && t.name !== null && typeof t.name !== "string") {
          throw new Error("MCP 结果解码失败(tools/list)")
        }
        if (t.inputSchema !== undefined && t.inputSchema !== null && !isObj(t.inputSchema)) {
          throw new Error("MCP 结果解码失败(tools/list)")
        }
        const nameStr = toolName(prefix, name, typeof t.name === "string" ? t.name : "")
        if (localNames[nameStr] || registered[nameStr]) throw new Error("工具名重复: " + nameStr)
        localNames[nameStr] = true
        defs.push({ name: nameStr, t: t })
      }
      const connection = conn
      for (const d of defs) {
        const t = d.t
        let inputSchema = t.inputSchema
        if (!isObj(inputSchema) || Object.keys(inputSchema).length === 0) inputSchema = { type: "object" }
        const readOnly = !!(t.annotations && isObj(t.annotations) && t.annotations.readOnlyHint === true)
        const remote = typeof t.name === "string" ? t.name : ""
        ctx.tool(
          {
            name: d.name,
            summary: toolSummary(name, t),
            input: inputSchema,
            readOnly: readOnly,
            timeoutMs: connection.timeout,
          },
          async (args: any) => callTool(connection, remote, args),
        )
        registeredCount++
      }
      for (const n of Object.keys(localNames)) registered[n] = true
    } catch (err) {
      ctx.log("mcp-client: 跳过 MCP server " + name + ": " + errText(err))
      // 已经有工具注册成功时不要关连接:否则那些工具会指向已关闭的 session,
      // 变成一组永远报错的死工具。只跳过本次没能注册的部分。
      if (conn && registeredCount === 0) {
        try { await conn.tr.close() } catch (_err) {}
      }
    }
  }
}
