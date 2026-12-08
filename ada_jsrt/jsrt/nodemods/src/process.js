// node:process —— 受限子集:只暴露宿主愿意给的状态。
//
// cwd 缺省是虚拟工作区根 /workspace（宿主可以通过 __adaProcess.cwd 覆盖），env 只包含
// EnvPermission 允许的键，写 env 需要 EnvPermission.Set；process.exit 受 ExitPolicy 控制。
// uncaughtException / unhandledRejection 等事件由宿主通过 __adaProcessEmit 投递。
//
// __adaProcess / __adaExitState 是宿主注入的纯数据（Options.Globals）：插件宿主不注入，
// 于是这里的每个缺省值都与历史行为逐字一致；mmnode 这类「程序宿主」才用它们提供
// argv/cwd/execPath 与可回读的退出码。
import { EventEmitter } from "node:events";

const info = globalThis.__adaOSInfo || {};
// proc 是「程序语义」的宿主注入值：没有它时下面每个字段都退回本文档原先的常量。
const proc = globalThis.__adaProcess || {};
const emitter = new EventEmitter();
const processStart = Date.now();

const envTarget = Object.assign({}, globalThis.__adaEnv || {});
const envSetAllowed = globalThis.__adaEnvSet === true;

export const platform = info.platform || "";
export const arch = info.arch || "";
export const version = "v20.0.0";
export const versions = { node: "20.0.0", ada: "0.1.0", moejs: "" };
export const pid = Number(proc.pid) || 0;
export const env = new Proxy(envTarget, {
  set(target, key, value) {
    if (!envSetAllowed) {
      const err = new Error("process.env 写入被禁用");
      err.code = "ERR_ACCESS_DENIED";
      throw err;
    }
    target[String(key)] = String(value);
    return true;
  },
  deleteProperty(target, key) {
    if (!envSetAllowed) {
      const err = new Error("process.env 写入被禁用");
      err.code = "ERR_ACCESS_DENIED";
      throw err;
    }
    delete target[key];
    return true;
  },
});
// argv 与 execPath 是「程序」才有意义的东西：插件宿主不注入 proc，于是保持空数组与 "/ada"。
// 它们必须与 proc 同源，否则 mmnode 里 process.argv[0] 会是 "/ada" 而 execPath 是 "/mmnode"。
export const argv = Array.isArray(proc.argv) ? proc.argv.slice() : [];
export const execPath = typeof proc.execPath === "string" ? proc.execPath : "/ada";

// exitCode 是活变量：默认导出对象上的访问器每次调用都读当前值，脚本写它再调 exit() 才生效。
// 用独立的盒子而不是模块级 let，是为了让 `process.exitCode = n` 与 `process.exit()` 共享同一份值，
// 而 `export let` 的写入在 ESM 里只能从本模块发生。
const exitBox = globalThis.__adaExitState || { code: 0 };
globalThis.__adaExitState = exitBox;

// 具名导出保留:它是 ESM 活绑定,任何 `import { exitCode }` 仍能读到最新值。
export let exitCode = Number(exitBox.code) || 0;

export function getExitCode() {
  return Number(exitBox.code) || 0;
}

export function setExitCode(value) {
  exitBox.code = Number(value) || 0;
  exitCode = exitBox.code;
  return exitBox.code;
}

export function on(name, listener) {
  return emitter.on(name, listener);
}

export function once(name, listener) {
  return emitter.once(name, listener);
}

export function off(name, listener) {
  return emitter.off(name, listener);
}

export function emit(name, ...args) {
  return emitter.emit(name, ...args);
}

export function listeners(name) {
  return emitter.listeners(name);
}

export function listenerCount(name) {
  return emitter.listenerCount(name);
}

export function cwd() {
  return typeof proc.cwd === "string" ? proc.cwd : "/workspace";
}

export function nextTick(fn, ...args) {
  if (typeof fn !== "function") {
    const err = new TypeError("The callback argument must be of type function");
    err.code = "ERR_INVALID_ARG_TYPE";
    throw err;
  }
  Promise.resolve().then(() => fn(...args));
}

export function uptime() {
  return (Date.now() - processStart) / 1000;
}

export function hrtime(previous) {
  const elapsedMs = Date.now() - processStart;
  const seconds = Math.floor(elapsedMs / 1000);
  const nanoseconds = Math.floor((elapsedMs % 1000) * 1e6);
  if (Array.isArray(previous) && previous.length >= 2) {
    let ds = seconds - Number(previous[0]);
    let dn = nanoseconds - Number(previous[1]);
    if (dn < 0) {
      ds -= 1;
      dn += 1e9;
    }
    return [ds, dn];
  }
  return [seconds, nanoseconds];
}

hrtime.bigint = function () {
  return BigInt(Date.now() - processStart) * BigInt(1000000);
};

export function exit(code) {
  // code 为空时用 exitCode 的当前值（脚本先写 process.exitCode = n 再 exit() 是 Node 的常见写法）。
  const value = code === undefined ? getExitCode() : Number(code) || 0;
  setExitCode(value);
  emitter.emit("exit", value);
  const fn = globalThis.__adaExit;
  if (typeof fn === "function") {
    fn(value);
    return;
  }
  const err = new Error("process.exit 被宿主禁用:脚本不能结束 Core");
  err.code = "ERR_ACCESS_DENIED";
  throw err;
}

// 宿主投递 uncaughtException / unhandledRejection 的入口。
globalThis.__adaProcessEmit = function __adaProcessEmit(name, payload) {
  emitter.emit(name, payload);
};

export default {
  platform,
  arch,
  version,
  versions,
  pid,
  env,
  argv,
  execPath,
  // exitCode 走访问器:读是当前值,写进同一个盒子(与 exit() 共享)。
  get exitCode() {
    return getExitCode();
  },
  set exitCode(value) {
    setExitCode(value);
  },
  on,
  once,
  off,
  emit,
  listeners,
  listenerCount,
  cwd,
  nextTick,
  uptime,
  hrtime,
  exit,
};
