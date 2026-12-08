// 本文件是 mmnode:ipc:父子通道在脚本一侧的模块。
//
// 为什么不把它写成 Go 里的 native 函数表:模块是 JS,宿主只给它两样东西——
//   - __adaHost.provide:把 handle(name, fn) 的 JS 回调交给宿主(mmnode 的 Host.Provide 收);
//   - __adaHost.invoke:把 request/notify/log/ready 转给宿主(mmnode 的 Options.Invoke 收),
//     返回 Promise,所以脚本可以 await,也可以让出 worker 去处理同一通道上的其它帧。
//
// 唯一的「协议知识」在这里:错误文本的形状("ipc: <code> <message>")由 ipc.Error 定义,
// 这里把它还原成带 code 的 Error,脚本据此区分「对端拒绝」与「对端没回」。
package mmnode

import "strings"

// ipcSpecifier 是 mmnode 自己的模块名;只有 serve/嵌入模式注册它。
const ipcSpecifier = "mmnode:ipc"

// handlerServicePrefix 是 handle(name, fn) 注册进宿主的服务名前缀。
const handlerServicePrefix = "mmnode/handler/"

// cancelEvent 是宿主 → 脚本的取消事件:脚本侧的 AbortSignal 由它 abort。
//
// 为什么取消不能走服务方法:jsrt 的调用是串行的(callMu),而在途 handler 正占着
// 那个串行位;事件走的是「其它 goroutine 触发 JS」的路径,能在 handler 挂起时送达。
const cancelEvent = "mmnode:ipc/cancel"

// protocolReserved 是协议方法的前缀:脚本的 handler 名不允许用它。
const protocolReserved = "mmnode/"

// handlerNameOf 从服务名取出帧方法名;不是 handler 服务时返回 false。
func handlerNameOf(service string) (string, bool) {
	name, ok := strings.CutPrefix(service, handlerServicePrefix)
	if !ok || name == "" || strings.HasPrefix(name, protocolReserved) {
		return "", false
	}
	return name, true
}

// ipcModuleSource 是 mmnode:ipc 的源码。
//
// 约定(与设计 §4.11 的 JS API 一致):
//   handle(name, fn)         fn(params, {signal}) 可以是 async,返回值按 JSON 回给父侧
//   request(method, params)  await 父侧能力,白名单由握手决定;失败 throw(带 code)
//   notify(method, params)   单向通知,不等父侧
//   log(level, text, fields) 结构化日志(mmnode/log 通知,由父侧落盘)
//   ready()                  在 setup 之后发 mmnode/ready(不调也会自动发)
const ipcModuleSource = `const host = globalThis.__adaHost;
const controllers = new Map();


// ipcError 把宿主抛回的 "ipc: <code> <message>" 还原成带 code 的 Error。
function ipcError(e) {
  const text = String(e && e.message ? e.message : e);
  const m = /^ipc: (-?\d+) ([^]*)$/.exec(text);
  const err = new Error(m ? m[2] : text);
  err.code = m ? Number(m[1]) : -32603;
  return err;
}

function call(method, payload) {
  let p;
  try {
    p = host.invoke(method, JSON.stringify(payload || {}));
  } catch (e) {
    return Promise.reject(ipcError(e));
  }
  return Promise.resolve(p).catch(function (e) { throw ipcError(e); });
}

// service 是 handle() 交给宿主的服务对象:
//   invoke(params, id) 由宿主按帧调用,id 用来对上 mmnode/cancel;
//   cancel(id) 由宿主在父侧取消时调用,abort 该请求的 signal。
function service(fn) {
  return {
    invoke: function (params, id) {
      const key = String(id);
      const ctl = new AbortController();
      controllers.set(key, ctl);
      const done = function (v) { controllers.delete(key); return v; };
      const fail = function (e) { controllers.delete(key); throw e; };
      let out;
      try {
        out = fn(params, { signal: ctl.signal });
      } catch (e) {
        controllers.delete(key);
        throw e;
      }
      return Promise.resolve(out).then(done, fail);
    },
    cancel: function (id) {
      const c = controllers.get(String(id));
      if (c) c.abort();
      return null;
    },
  };
}

export function handle(name, fn) {
  if (typeof name !== "string" || name === "") throw new TypeError("handle(name, fn):name 必须是非空字符串");
  if (name.indexOf("mmnode/") === 0) throw new TypeError("handler 名不允许 mmnode/ 前缀: " + name);
  if (typeof fn !== "function") throw new TypeError("handle(name, fn):fn 必须是函数");
  host.provide("mmnode/handler/" + name, service(fn));
}

// 取消事件:父侧 mmnode/cancel(或子侧超时)经宿主总线送到这里,abort 对应请求。
// 注册在模块求值期(脚本 import mmnode:ipc 时),因此取消总是有接收方。
if (typeof host.on === "function") {
  host.on("mmnode:ipc/cancel", function (payload) {
    const id = payload && payload.id !== undefined ? String(payload.id) : "";
    const c = controllers.get(id);
    if (c) c.abort();
    return null;
  });
}

export function request(method, params) {
  return call("request", { method: String(method), params: params === undefined ? {} : params })
    .then(function (text) { return JSON.parse(text); });
}

export function notify(method, params) {
  return call("notify", { method: String(method), params: params === undefined ? {} : params })
    .then(function () { return undefined; });
}

export function log(level, text, fields) {
  return call("log", { level: String(level), text: String(text), fields: fields || {} })
    .then(function () { return undefined; });
}

export function ready() {
  return call("ready", {}).then(function () { return undefined; });
}
`
