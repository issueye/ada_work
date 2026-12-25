package bridge

// tool_module.go 是 ada:tool / ada:store 两个核心模块的 shim 源码:
// ada:tool 是 TS 工具插件共用的纯函数助手
// (errText/ok/fail/denied/clip/clipRunes)。此前 14 个插件各存一份
// errText、10 份 ok/fail、十余份 clip 变体,改工具结果形状要逐个改。
//
// 为什么是核心模块而不是 hostmod 贡献者:它不访问任何宿主资源、
// 不 dispatch,只是工具结果形状 {status, content} 的构造与文本
// 截断——与 ada:store 同类,任何 host 白名单下都保留,不进 host
// 白名单/caps 词表(词表只登记资源访问能力,见 platform/caps)。
// 语义与迁移前各插件的同构版本逐字一致;语义不同的变体
// (mcp-client 的 errText 取 err.message、http-helper 的 clip 做
// 空白归一、数值 clip/clampInt 各家参数序不同)不强行合并,
// 仍留在各自插件里。

// toolModuleJS 是 ada:tool 的模块源码。clip 的 marker 参数承接
// bot/bus 的 "\n(内容已截断)" 与 pty-console 的续读提示两种后缀;
// 缺省 "…" 与多数插件的 clip/clipRunes 一致。max<=0 时不截断
// (background-helper 的历史守卫;其余插件调用点 max 恒为正)。
const toolModuleJS = `
export function errText(err) {
  return String(err).replace(/^Error:\s*/, "");
}
export function ok(text) {
  return { status: "ok", content: text };
}
export function fail(text) {
  return { status: "error", content: text };
}
export function denied(text) {
  return { status: "denied", content: text };
}
export function clip(s, max, marker) {
  if (max <= 0) return s;
  const chars = Array.from(s);
  if (chars.length <= max) return s;
  return chars.slice(0, max).join("") + (marker === undefined ? "…" : marker);
}
export function clipRunes(s, n) {
  return clip(s, n);
}
`

// storeModuleJS 是 ada:store 的模块源码:ctx.store 的模块形式,
// 插件私有、进程内 KV,重启不保留。与 ada:tool 同为核心模块,
// 任何 host 白名单下都保留。抽成常量供文档覆盖率门禁静态抽
// export 名(见 docs_coverage_test.go)。
const storeModuleJS = `const host = globalThis.__adaHost;
export function get(key) { return host.store.get(String(key)); }
export function set(key, value) { host.store.set(String(key), value); }
export function remove(key) { host.store.delete(String(key)); }
export function list(prefix) { return host.store.list(String(prefix || "")); }
`
