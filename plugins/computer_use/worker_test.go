package computeruse

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// TestWorkerPingAndShutdown 守住协议 v3 接入：hello 报 protocol 3
// 与 version 0.3.0，proc.ping 应答，proc.shutdown ack 后关 stdin
// worker 正常返回（清理钩子释放引擎）。
func TestWorkerPingAndShutdown(t *testing.T) {
	clientIn, serverOut := io.Pipe()
	serverIn, clientOut := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- RunWorkerMode(serverIn, serverOut, "interactive") }()
	reader := bufio.NewReader(clientIn)
	call := func(id, method string) string {
		t.Helper()
		frame, _ := json.Marshal(map[string]any{
			"v": 1, "id": id, "m": method, "p": json.RawMessage(`{}`),
		})
		if _, err := clientOut.Write(append(frame, '\n')); err != nil {
			t.Fatal(err)
		}
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatalf("读帧失败: %v", err)
			}
			var msg struct {
				ID string          `json:"id"`
				EV string          `json:"ev"`
				R  json.RawMessage `json:"r"`
				E  json.RawMessage `json:"e"`
			}
			if err := json.Unmarshal(line, &msg); err != nil {
				t.Fatalf("帧解析失败 %s: %v", line, err)
			}
			if msg.EV != "" || msg.ID != id {
				continue
			}
			if len(msg.E) > 0 {
				t.Fatalf("方法 %s 返回错误 %s", method, msg.E)
			}
			return string(msg.R)
		}
	}

	hello := call("1", "hello")
	if !strings.Contains(hello, `"protocol":3`) || !strings.Contains(hello, `"version":"0.3.0"`) {
		t.Fatalf("hello 应报 protocol 3 / version 0.3.0: %s", hello)
	}
	if ack := call("2", "proc.ping"); !strings.Contains(ack, `"ok":true`) {
		t.Fatalf("proc.ping ack 异常 %s", ack)
	}
	if ack := call("3", "proc.shutdown"); !strings.Contains(ack, `"ok":true`) {
		t.Fatalf("proc.shutdown ack 异常 %s", ack)
	}
	_ = clientOut.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunWorkerMode 应正常返回: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stdin 关闭后 worker 未退出")
	}
}
