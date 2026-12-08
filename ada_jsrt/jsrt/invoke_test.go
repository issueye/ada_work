package jsrt_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/issueye/ada_jsrt/jsrt"
)

// TestHostInvokeAsync 守住新增的通用宿主调用口 A8:注入模块经 __adaHost.invoke 回调宿主,
// 返回 Promise,await 之后拿到宿主给的 JSON 文本。
//
// 这条路径是 mmnode:ipc 的地基:没有它,注入模块只能同步阻塞 worker。
func TestHostInvokeAsync(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `import { call } from "host:probe"
export async function main() { return call("echo", { n: 7 }) }`,
	}, jsrt.Options{
		ModuleSources: map[string]string{
			"host:probe": `export function call(method, params) {
  const out = globalThis.__adaHost.invoke(String(method), JSON.stringify(params || {}));
  return out.then((text) => JSON.parse(text));
}`,
		},
		Invoke: func(_ context.Context, method, argsJSON string) (string, error) {
			mu.Lock()
			calls = append(calls, method+" "+argsJSON)
			mu.Unlock()
			var in struct {
				N int `json:"n"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &in); err != nil {
				return "", fmt.Errorf("参数不是 JSON: %w", err)
			}
			// 宿主返回的永远是 JSON 文本(与 IPC 帧的边界一致)。
			return fmt.Sprintf(`{"double":%d}`, in.N*2), nil
		},
	})

	got, err := rt.Call(context.Background(), "main")
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	obj, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("返回值应是对象,实际 %T(%v)", got, got)
	}
	if n := asInt(t, obj["double"]); n != 14 {
		t.Fatalf("宿主结果没有回传: %+v", obj)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "echo ") {
		t.Fatalf("宿主没有被调用一次: %+v", calls)
	}
}

// TestHostInvokeErrorRejects 守住「宿主错误变成 Promise reject」。
//
// 契约:错误文本原样到 JS,脚本用 try/catch 能区分「对端拒绝」与「对端没回」。
func TestHostInvokeErrorRejects(t *testing.T) {
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `import { fail } from "host:probe"
export async function main() {
  try {
    await fail();
    return "no-error";
  } catch (e) {
    return String(e && e.message ? e.message : e);
  }
}`,
	}, jsrt.Options{
		ModuleSources: map[string]string{
			"host:probe": `export function fail() { return globalThis.__adaHost.invoke("boom", "{}"); }`,
		},
		Invoke: func(context.Context, string, string) (string, error) {
			return "", fmt.Errorf("对端拒绝")
		},
	})
	got, err := rt.Call(context.Background(), "main")
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	text, _ := got.(string)
	if !strings.Contains(text, "对端拒绝") {
		t.Fatalf("错误文本没有到 JS: %q", text)
	}
}

// TestModuleSourcesProvide 守住「注入模块能用 ctx 等价面注册服务」。
//
// mmnode:ipc 的 handle(name, fn) 就靠这条:模块把 JS 函数注册成服务,
// 宿主随后按帧调用它。这里断言宿主拿到的是可调用的 Service。
func TestModuleSourcesProvide(t *testing.T) {
	var (
		mu  sync.Mutex
		got *jsrt.Service
	)
	rt := newRuntime(t, map[string]string{
		"plugin.ts": `import { register } from "host:probe"
export function main() { register() }`,
	}, jsrt.Options{
		ModuleSources: map[string]string{
			"host:probe": `export function register() {
  globalThis.__adaHost.provide("probe/handler", { invoke: (x) => ({ echo: x }) });
}`,
		},
		Host: jsrt.Host{
			Provide: func(_ string, svc *jsrt.Service) error {
				mu.Lock()
				got = svc
				mu.Unlock()
				return nil
			},
		},
	})

	if _, err := rt.Call(context.Background(), "main"); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	mu.Lock()
	svc := got
	mu.Unlock()
	if svc == nil {
		t.Fatal("宿主没有收到模块注册的服务")
	}
	if methods := svc.Methods(); len(methods) != 1 || methods[0] != "invoke" {
		t.Fatalf("服务方法不对: %+v", methods)
	}
	// 宿主 → JS:按名调用注册进来的函数(IPC 的 handler 派发就是这么走的)。
	out, err := svc.Call(context.Background(), "invoke", map[string]any{"v": 1})
	if err != nil {
		t.Fatalf("调用服务方法失败: %v", err)
	}
	obj, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("服务返回值应是对象,实际 %T(%v)", out, out)
	}
	if inner, ok := obj["echo"].(map[string]any); !ok || asInt(t, inner["v"]) != 1 {
		t.Fatalf("服务返回值不对: %+v", obj)
	}
}

// TestUnknownModuleSourceSpec 守住「源码注入不覆盖相对导入的解析」。
func TestModuleSourceNotLeaking(t *testing.T) {
	_, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact: newArtifact(t, map[string]string{
			"plugin.ts": `import { x } from "host:probe"
export function main() { return x }`,
		}),
	})
	if err == nil {
		t.Fatal("没有注入该模块时应链接失败")
	}
	if !strings.Contains(err.Error(), "无法解析") {
		t.Fatalf("错误文案应指出无法解析: %v", err)
	}
}
