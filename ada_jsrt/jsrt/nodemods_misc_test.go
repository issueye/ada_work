package jsrt_test

import (
	"context"
	"reflect"
	"runtime"
	"testing"

	"github.com/issueye/ada_jsrt/jsrt"
)

// 这一组用例守住五个此前没有任何直接测试的 Node 模块:os / events / assert /
// querystring / string_decoder。期望值都按 Node 的语义写,不是照着现有实现抄;
// 实现与 Node 不一致时应该改实现,而不是改这里的期望。

// nodePlatform / nodeArch / nodeOSType 是 Node 对各平台的叫法。jsrt 侧有一份
// 同样的映射(它从 GOOS/GOARCH 出发换算);映射被改坏时这里会先红。
func nodePlatform(goos string) string {
	if goos == "windows" {
		return "win32"
	}
	return goos
}

func nodeArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	case "mipsle":
		return "mipsel"
	}
	return goarch
}

func nodeOSType(goos string) string {
	switch goos {
	case "windows":
		return "Windows_NT"
	case "darwin":
		return "Darwin"
	case "linux":
		return "Linux"
	}
	return goos
}

// callObject 调用无参导出函数,并要求结果是 JSON 对象。
func callObject(t *testing.T, rt *jsrt.Runtime, name string) map[string]any {
	t.Helper()
	got, err := rt.Call(context.Background(), name)
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	m, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("%s 应返回对象,实际 %#v", name, got)
	}
	return m
}

// wantString 调用无参导出函数,并要求结果是给定字符串。
func wantString(t *testing.T, rt *jsrt.Runtime, name, want string) {
	t.Helper()
	got, err := rt.Call(context.Background(), name)
	if err != nil || got != want {
		t.Fatalf("%s = %#v(err %v),期望 %q", name, got, err, want)
	}
}

// norm 把 JS 返回的值归一成可比形式:moejs 对整数值返回 int64、对小数返回 float64,
// 这里统一成 float64;数组与对象递归处理。
func norm(v any) any {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = norm(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = norm(e)
		}
		return out
	}
	return v
}

// wantFields 逐字段比对;got 里多出来的键不比对。
func wantFields(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	for k, w := range want {
		if !reflect.DeepEqual(norm(got[k]), norm(w)) {
			t.Errorf("%s = %#v,期望 %#v", k, got[k], w)
		}
	}
}

// TestNodeOSModule 守住 node:os 的形状:平台名用 Node 的叫法(脚本按 win32 / x64 分支),
// 宿主身份信息不外泄,没实现的能力调用即抛而不是返回空值。
func TestNodeOSModule(t *testing.T) {
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `
import os from "node:os";

export function snapshot(): Record<string, unknown> {
  const cpus = os.cpus();
  return {
    platform: os.platform(),
    arch: os.arch(),
    type: os.type(),
    eol: os.EOL,
    tmpdir: os.tmpdir(),
    hostname: os.hostname(),
    homedir: os.homedir(),
    uptime: os.uptime(),
    loadavg: os.loadavg().join("/"),
    cpuCount: cpus.length,
    cpuModel: cpus[0].model,
    cpuSpeed: cpus[0].speed,
    parallelism: os.availableParallelism(),
    totalmemType: typeof os.totalmem(),
    freememType: typeof os.freemem(),
    hasUserInfo: typeof os.userInfo,
  };
}

export function unsupported(name: string): string {
  try {
    (os as any)[name]();
    return "no-throw";
  } catch (e: any) {
    return String(e && e.code);
  }
}
`,
	}, jsrt.Options{})

	eol := "\n"
	if runtime.GOOS == "windows" {
		eol = "\r\n"
	}
	wantFields(t, callObject(t, rt, "snapshot"), map[string]any{
		"platform":     nodePlatform(runtime.GOOS),
		"arch":         nodeArch(runtime.GOARCH),
		"type":         nodeOSType(runtime.GOOS),
		"eol":          eol,
		"tmpdir":       "/workspace/.ada-tmp",
		"hostname":     "",
		"homedir":      "",
		"uptime":       float64(0),
		"loadavg":      "0/0/0",
		"cpuCount":     float64(runtime.NumCPU()),
		"cpuModel":     "ada_go_v2 virtual cpu",
		"cpuSpeed":     float64(0),
		"parallelism":  float64(runtime.NumCPU()),
		"totalmemType": "number",
		"freememType":  "number",
		"hasUserInfo":  "function",
	})
	for _, name := range []string{"networkInterfaces", "userInfo"} {
		got, err := rt.Call(context.Background(), "unsupported", name)
		if err != nil || got != "ERR_NOT_SUPPORTED" {
			t.Errorf("os.%s 应抛 ERR_NOT_SUPPORTED,实际 %#v(err %v)", name, got, err)
		}
	}
}

// TestNodeEventsModule 守住 node:events 的基本语义:监听顺序、once、off 别名、
// once() 的 Promise 在 error 时拒绝、on() 的异步迭代,以及 getEventListeners
// 在给定事件名时返回数组(Node 的形状)。
func TestNodeEventsModule(t *testing.T) {
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `
import { EventEmitter, once, on, getEventListeners, listenerCount } from "node:events";

export function basics(): Record<string, unknown> {
  const log: string[] = [];
  const em = new EventEmitter();
  const second = () => log.push("second");
  em.on("tick", () => log.push("first"));
  em.prependListener("tick", second);
  em.once("tick", () => log.push("once"));
  const countBefore = em.listenerCount("tick");
  em.emit("tick");
  em.emit("tick");
  em.off("tick", second);
  const names = em.eventNames();
  em.removeAllListeners("tick");
  return { log, countBefore, names, countAfter: em.listenerCount("tick") };
}

export async function oncePromise(): Promise<string> {
  const em = new EventEmitter();
  const p = once(em, "go");
  em.emit("go", "payload");
  return (await p)[0];
}

export async function onceRejects(): Promise<string> {
  const em = new EventEmitter();
  const p = once(em, "go");
  em.emit("error", new Error("lost"));
  try {
    await p;
    return "resolved";
  } catch (e: any) {
    return "rejected:" + e.message;
  }
}

export async function iterator(): Promise<string> {
  const em = new EventEmitter();
  const out: string[] = [];
  em.emit("data", "before"); // on() 调用前发出的事件没人接收
  const it = on(em, "data"); // 调用时立即挂监听:之后的事件先进队列,等迭代时再取
  em.emit("data", "x");
  em.emit("data", "y");
  for await (const item of it) {
    out.push(String(item));
    if (out.length === 2) break;
  }
  em.emit("data", "after"); // break 触发迭代器的 return(),这次事件不再入队
  return out.join(",");
}

export function listeners(): number[] {
  const em = new EventEmitter();
  const a = () => {};
  const b = () => {};
  em.on("x", a);
  em.on("x", b);
  const single = getEventListeners(em, "x");
  const all = getEventListeners(em);
  return [single.length, single[0] === a ? 1 : 0, single[1] === b ? 1 : 0, all.x.length, listenerCount(em, "x")];
}
`,
	}, jsrt.Options{})

	wantFields(t, callObject(t, rt, "basics"), map[string]any{
		"log":         []any{"second", "first", "once", "second", "first"},
		"countBefore": float64(3),
		"names":       []any{"tick"},
		"countAfter":  float64(0),
	})
	wantString(t, rt, "oncePromise", "payload")
	wantString(t, rt, "onceRejects", "rejected:lost")
	wantString(t, rt, "iterator", "x,y")

	got, err := rt.Call(context.Background(), "listeners")
	if err != nil {
		t.Fatalf("listeners 调用失败: %v", err)
	}
	if want := []any{float64(2), float64(1), float64(1), float64(2), float64(2)}; !reflect.DeepEqual(norm(got), norm(want)) {
		t.Fatalf("getEventListeners / listenerCount = %#v,期望 %#v", got, want)
	}
}

// TestNodeAssertModule 守住 node:assert 的两套比较:strictEqual / deepStrictEqual
// 不做隐式转换,旧版 equal / deepEqual 按宽松规则(1 与 "1" 相等,与 Node 一致)。
func TestNodeAssertModule(t *testing.T) {
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `
import assert, { strict } from "node:assert";

// code 返回 fn 抛出的错误的 code|name;不抛则返回 no-throw。
function code(fn: () => void): string {
  try {
    fn();
    return "no-throw";
  } catch (e: any) {
    return String(e && e.code) + "|" + e.name;
  }
}

export function checks(): Record<string, string> {
  // 这几条都不该抛:宽松比较允许 1 == "1",旧版 deepEqual 同样宽松;NaN 等于自身。
  assert.ok(1, "truthy");
  assert.equal(1, "1");
  assert.deepEqual({ a: 1, nested: [2, "3"] }, { a: "1", nested: ["2", 3] });
  assert.deepStrictEqual({ a: 1, nested: [2, 3] }, { a: 1, nested: [2, 3] });
  assert.doesNotThrow(() => 1);
  assert.strictEqual(NaN, NaN);

  return {
    okFalsy: code(() => assert.ok(0)),
    strictTypes: code(() => assert.strictEqual(1, "1")),
    strictDeep: code(() => assert.deepStrictEqual({ a: 1 }, { a: "1" })),
    strictNotSame: code(() => assert.notStrictEqual(1, 1)),
    looseNotSame: code(() => assert.notEqual(1, "1")),
    deepNotSame: code(() => assert.notDeepEqual({ a: 1 }, { a: 2 })),
    deepStrictNotSame: code(() => assert.notDeepStrictEqual({ a: 1 }, { a: 1 })),
    throwsNoThrow: code(() => assert.throws(() => 1)),
    throwsWrongType: code(() => assert.throws(() => { throw new TypeError("boom"); }, RangeError)),
    throwsMissing: code(() => assert.throws(() => { throw new Error("x"); }, { code: "E_X" })),
    ifError: code(() => assert.ifError(new TypeError("bad"))),
    fail: code(() => assert.fail("nope")),
    strictAlias: code(() => strict.equal(1, "1")),
  };
}
`,
	}, jsrt.Options{})

	const assertion = "ERR_ASSERTION|AssertionError"
	wantFields(t, callObject(t, rt, "checks"), map[string]any{
		"okFalsy":           assertion,
		"strictTypes":       assertion,
		"strictDeep":        assertion,
		"strictNotSame":     assertion,
		"looseNotSame":      assertion,
		"deepNotSame":       "no-throw",
		"deepStrictNotSame": assertion,
		"throwsNoThrow":     assertion,
		"throwsWrongType":   assertion,
		"throwsMissing":     assertion,
		"ifError":           "undefined|TypeError",
		"fail":              assertion,
		"strictAlias":       assertion,
	})
}

// TestNodeQuerystringModule 守住 node:querystring 与 URLSearchParams 的区别:
// 重复键升级成数组,空格编码成 %20,加号当普通字符;stringify 跳过 undefined。
func TestNodeQuerystringModule(t *testing.T) {
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `
import qs from "node:querystring";

export function roundtrip(): Record<string, unknown> {
  const parsed = qs.parse("a=1&b=2&a=3&empty&plus=a+b&cjk=%E4%BD%A0");
  return {
    a: parsed.a,
    b: parsed.b,
    empty: parsed.empty,
    plus: parsed.plus,
    cjk: parsed.cjk,
    stringified: qs.stringify({ a: "b c", d: ["1", "2"], n: 3, nil: null, skip: undefined }),
    escaped: qs.escape("a=b&c 你"),
    unescaped: qs.unescape("%E4%BD%A0%20ok"),
    emptyKeys: Object.keys(qs.parse("")).length,
    maxKeys: qs.parse("a=1&b=2&c=3", undefined, undefined, { maxKeys: 2 }),
    encodeAlias: qs.encode === qs.escape,
    decodeAlias: qs.decode === qs.unescape,
  };
}
`,
	}, jsrt.Options{})

	wantFields(t, callObject(t, rt, "roundtrip"), map[string]any{
		"a":           []any{"1", "3"},
		"b":           "2",
		"empty":       "",
		"plus":        "a+b",
		"cjk":         "你",
		"stringified": "a=b%20c&d=1&d=2&n=3&nil=",
		"escaped":     "a%3Db%26c%20%E4%BD%A0",
		"unescaped":   "你 ok",
		"emptyKeys":   float64(0),
		"maxKeys":     map[string]any{"a": "1", "b": "2"},
		"encodeAlias": true,
		"decodeAlias": true,
	})
}

// TestNodeStringDecoderModule 守住 node:string_decoder 的核心用途:跨块的多字节
// 字符先缓存、凑齐再输出;ascii 解码是清掉最高位再按 latin1 解,不是丢字符。
func TestNodeStringDecoderModule(t *testing.T) {
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `
import { StringDecoder } from "node:string_decoder";

export function utf8Split(): string[] {
  const d = new StringDecoder("utf8");
  return [
    d.write(Buffer.from([0xe4, 0xbd])),
    d.write(Buffer.from([0xa0, 0x61])),
    d.end(),
  ];
}

export function others(): Record<string, string> {
  return {
    base64: new StringDecoder("base64").end(Buffer.from("hi")),
    hex: new StringDecoder("hex").end(Buffer.from([0x00, 0xff])),
    latin1: new StringDecoder("latin1").end(Buffer.from([0xe9])),
    ascii: new StringDecoder("ascii").end(Buffer.from([0x41, 0xe9])),
    utf16leOdd: new StringDecoder("utf16le").end(Buffer.from([0x41, 0x00, 0x42])),
  };
}

export function badEncoding(): string {
  try {
    new StringDecoder("nope");
    return "no-throw";
  } catch (e: any) {
    return String(e && e.code);
  }
}
`,
	}, jsrt.Options{})

	got, err := rt.Call(context.Background(), "utf8Split")
	if err != nil {
		t.Fatalf("utf8Split 调用失败: %v", err)
	}
	if want := []any{"", "你a", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("utf8 跨块解码 = %#v,期望 %#v", got, want)
	}
	wantFields(t, callObject(t, rt, "others"), map[string]any{
		"base64":     "aGk=",
		"hex":        "00ff",
		"latin1":     "é",
		"ascii":      "Ai",
		"utf16leOdd": "A" + string(rune(0xFFFD)),
	})
	wantString(t, rt, "badEncoding", "ERR_UNKNOWN_ENCODING")
}
