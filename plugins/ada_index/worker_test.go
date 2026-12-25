package adaindex

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWorkerRPC 走真实 wire 帧验证 hello 契约与方法往返：
// protocol=3、extensions=["index"]、事件帧与响应帧交错时能对上 id。
func TestWorkerRPC(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "alpha beta gamma\n")
	clientIn, serverOut := io.Pipe() // 服务端写 → 客户端读
	serverIn, clientOut := io.Pipe() // 客户端写 → 服务端读
	done := make(chan error, 1)
	go func() {
		done <- RunWorker(serverIn, serverOut, Config{DataDir: t.TempDir()})
	}()
	defer func() {
		clientOut.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("RunWorker 未退出")
		}
	}()
	reader := bufio.NewReader(clientIn)
	events := map[string]bool{}
	call := func(id, method string, params any) map[string]any {
		t.Helper()
		rawParams, _ := json.Marshal(params)
		frame, _ := json.Marshal(map[string]any{
			"v": 1, "id": id, "m": method, "p": json.RawMessage(rawParams),
		})
		if _, err := clientOut.Write(append(frame, '\n')); err != nil {
			t.Fatal(err)
		}
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatalf("读帧失败: %v", err)
			}
			var msg map[string]any
			if err := json.Unmarshal(line, &msg); err != nil {
				t.Fatalf("帧解析失败 %s: %v", line, err)
			}
			if ev, ok := msg["ev"].(string); ok {
				events[ev] = true
				continue
			}
			if msg["id"] != id {
				continue
			}
			if e, ok := msg["e"]; ok {
				t.Fatalf("方法 %s 返回错误 %v", method, e)
			}
			result, _ := msg["r"].(map[string]any)
			return result
		}
	}

	hello := call("1", "hello", map[string]any{})
	if hello["server"] != "ada_index" || hello["protocol"] != float64(3) || hello["version"] != "0.3.0" {
		t.Fatalf("hello 身份/协议/版本异常 %+v", hello)
	}
	extensions, _ := hello["extensions"].([]any)
	if len(extensions) != 1 || extensions[0] != "index" {
		t.Fatalf("hello extensions 应为 [index]: %+v", hello["extensions"])
	}
	methods, _ := hello["methods"].([]any)
	names := map[string]bool{}
	for _, m := range methods {
		if mm, ok := m.(map[string]any); ok {
			names[mm["name"].(string)] = true
		}
	}
	for _, want := range []string{"index.open", "index.close", "index.search", "index.touch", "index.status", "index.rebuild"} {
		if !names[want] {
			t.Fatalf("hello.methods 缺 %s: %v", want, names)
		}
	}

	opened := call("2", "index.open", map[string]any{"root": root})
	if opened["model"] != ModelMissing {
		t.Fatalf("open model 应 missing: %+v", opened)
	}
	// 等异步构建完成（status 轮询），顺带收集事件帧。
	deadline := time.Now().Add(10 * time.Second)
	for {
		status := call("3", "index.status", map[string]any{"root": root})
		roots, _ := status["roots"].([]any)
		if len(roots) == 1 {
			r0, _ := roots[0].(map[string]any)
			if r0["pending"] == float64(0) && r0["files"] == float64(1) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("构建超时 status=%+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	searched := call("4", "index.search", map[string]any{"root": root, "query": "alpha", "mode": "hybrid"})
	hits, _ := searched["hits"].([]any)
	if len(hits) != 1 {
		t.Fatalf("search 应 1 命中: %+v", searched)
	}
	hit, _ := hits[0].(map[string]any)
	if hit["path"] != "a.txt" || hit["line"] != float64(1) {
		t.Fatalf("命中形状异常 %+v", hit)
	}
	if !events["index.progress"] {
		t.Fatalf("应收到 index.progress 事件，实际 %v", events)
	}
	// status 扩展字段形状（0.3.0）。
	status := call("5", "index.status", map[string]any{"root": root})
	roots, _ := status["roots"].([]any)
	if len(roots) != 1 {
		t.Fatalf("status roots 应为 1: %+v", status)
	}
	r0, _ := roots[0].(map[string]any)
	for _, key := range []string{"cacheBytes", "cacheDir", "updatedAt", "building", "buildDone", "buildTotal"} {
		if _, ok := r0[key]; !ok {
			t.Fatalf("status root 缺字段 %s: %+v", key, r0)
		}
	}
	if r0["cacheBytes"].(float64) <= 0 || r0["updatedAt"].(float64) <= 0 ||
		r0["building"] != false || r0["buildDone"] != float64(1) || r0["buildTotal"] != float64(1) {
		t.Fatalf("status 扩展字段值异常: %+v", r0)
	}
	// rebuild 往返：返回 RootStatus 形状，异步重建后仍可搜。
	rebuilt := call("6", "index.rebuild", map[string]any{"root": root})
	if rebuilt["root"] != r0["root"] || rebuilt["cacheDir"] != r0["cacheDir"] || rebuilt["refs"] != float64(1) {
		t.Fatalf("rebuild 结果形状异常: %+v", rebuilt)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		status := call("7", "index.status", map[string]any{"root": root})
		roots, _ := status["roots"].([]any)
		if len(roots) == 1 {
			if r0, _ := roots[0].(map[string]any); r0["pending"] == float64(0) && r0["files"] == float64(1) && r0["building"] == false {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("重建超时 status=%+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	searched = call("8", "index.search", map[string]any{"root": root, "query": "alpha", "mode": "hybrid"})
	if hits, _ := searched["hits"].([]any); len(hits) != 1 {
		t.Fatalf("rebuild 后 search 应 1 命中: %+v", searched)
	}
	closed := call("9", "index.close", map[string]any{"root": root})
	if closed["closed"] != true || closed["refs"] != float64(0) {
		t.Fatalf("close 结果异常 %+v", closed)
	}
}

// TestWorkerShutdownCompactsDelta 守住优雅停机落盘：proc.shutdown
// 钩子把 delta 压实成基线后才 ack——停机前只有 delta.log、
// 无 base.gob，ack 后 base.gob 含已索引文件。
func TestWorkerShutdownCompactsDelta(t *testing.T) {
	root := t.TempDir()
	dataDir := t.TempDir()
	writeFile(t, root, "a.txt", "alpha beta gamma\n")
	clientIn, serverOut := io.Pipe()
	serverIn, clientOut := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- RunWorker(serverIn, serverOut, Config{DataDir: dataDir})
	}()
	reader := bufio.NewReader(clientIn)
	call := func(id, method string, params any) map[string]any {
		t.Helper()
		rawParams, _ := json.Marshal(params)
		frame, _ := json.Marshal(map[string]any{
			"v": 1, "id": id, "m": method, "p": json.RawMessage(rawParams),
		})
		if _, err := clientOut.Write(append(frame, '\n')); err != nil {
			t.Fatal(err)
		}
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatalf("读帧失败: %v", err)
			}
			var msg map[string]any
			if err := json.Unmarshal(line, &msg); err != nil {
				t.Fatalf("帧解析失败 %s: %v", line, err)
			}
			if _, ok := msg["ev"]; ok {
				continue
			}
			if msg["id"] != id {
				continue
			}
			if e, ok := msg["e"]; ok {
				t.Fatalf("方法 %s 返回错误 %v", method, e)
			}
			result, _ := msg["r"].(map[string]any)
			return result
		}
	}

	call("1", "hello", map[string]any{})
	call("2", "index.open", map[string]any{"root": root})
	deadline := time.Now().Add(10 * time.Second)
	for {
		status := call("3", "index.status", map[string]any{"root": root})
		roots, _ := status["roots"].([]any)
		if len(roots) == 1 {
			if r0, _ := roots[0].(map[string]any); r0["pending"] == float64(0) && r0["files"] == float64(1) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("构建超时 status=%+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	storeDir := storeDirFor(dataDir, root)
	if _, err := os.Stat(filepath.Join(storeDir, "base.gob")); !os.IsNotExist(err) {
		t.Fatalf("停机前不应有基线（delta 未压实），stat err=%v", err)
	}
	if ack := call("4", "proc.shutdown", map[string]any{}); ack["ok"] != true {
		t.Fatalf("proc.shutdown ack 异常 %+v", ack)
	}
	// ack 到手即知钩子已压实落盘。
	base, _, _, _, _ := loadCache(storeDir, root)
	if _, ok := base.Files["a.txt"]; !ok {
		t.Fatalf("停机压实后基线应含 a.txt，实际 %v", base.Files)
	}
	_ = clientOut.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stdin 关闭后 RunWorker 未退出")
	}
}
