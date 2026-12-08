package controlrpc

// 反向能力适配:文件读写、扩展方法、提问/通知。
// 宿主侧用 net.Pipe 上的一个假客户端应答,断言参数注入与结果解码。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

func TestHostAdapterFilesAndInvoke(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, b := net.Pipe()
	agentConn := NewConn(ctx, a, a)
	hostConn := NewConn(ctx, b, b)
	defer func() { _ = agentConn.Close(); _ = hostConn.Close() }()

	hostConn.SetRequestHandler(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		switch method {
		case MethodFSRead:
			var p struct {
				SessionID string `json:"sessionId"`
				Path      string `json:"path"`
			}
			_ = json.Unmarshal(params, &p)
			if p.SessionID != "s1" || p.Path != "a.txt" {
				return nil, seamerr.New(seamerr.ErrInvalid, "test", "参数不符", false)
			}
			return json.Marshal(map[string]string{"text": "hello"})
		case MethodFSWrite:
			return json.RawMessage(`{}`), nil
		case "bot.list":
			var p map[string]any
			_ = json.Unmarshal(params, &p)
			if p["sessionId"] != "s1" {
				return nil, seamerr.New(seamerr.ErrInvalid, "test", "缺少会话归属", false)
			}
			return json.Marshal(map[string]any{"bots": []map[string]any{{"id": 1}}})
		default:
			return nil, seamerr.Unimplemented("test", "未知方法")
		}
	})
	go func() { _ = hostConn.Serve() }()
	// 两个角色都要有读循环:回包也得有人从管道里读。
	go func() { _ = agentConn.Serve() }()

	adapter := NewHostAdapter(agentConn, HostOptions{ReadTextFile: true, WriteTextFile: true})
	text, err := adapter.ReadTextFile(ctx, "s1", "a.txt", 1, 0)
	if err != nil || text != "hello" {
		t.Fatalf("fs.read 往返失败: %q err=%v", text, err)
	}
	if err := adapter.WriteTextFile(ctx, "s1", "a.txt", "hi"); err != nil {
		t.Fatalf("fs.write 往返失败: %v", err)
	}
	var out struct {
		Bots []struct {
			ID int `json:"id"`
		} `json:"bots"`
	}
	if err := adapter.Invoke(ctx, "s1", "bot.list", map[string]any{}, &out); err != nil {
		t.Fatalf("扩展调用失败: %v", err)
	}
	if len(out.Bots) != 1 || out.Bots[0].ID != 1 {
		t.Fatalf("扩展结果不符: %+v", out)
	}

	// 没声明文件能力的宿主:直接 EUNIMPLEMENTED,不发请求。
	closed := NewHostAdapter(agentConn, HostOptions{})
	if _, err := closed.ReadTextFile(ctx, "s1", "a.txt", 0, 0); !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("未声明能力应返回 EUNIMPLEMENTED: %v", err)
	}
	if caps := closed.Capabilities(); caps.ReadTextFile || caps.WriteTextFile {
		t.Fatalf("能力应全 false: %+v", caps)
	}
	if caps := adapter.Capabilities(); !caps.ReadTextFile || !caps.WriteTextFile {
		t.Fatalf("能力声明不符: %+v", caps)
	}
}

func TestAskerRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, b := net.Pipe()
	agentConn := NewConn(ctx, a, a)
	hostConn := NewConn(ctx, b, b)
	defer func() { _ = agentConn.Close(); _ = hostConn.Close() }()

	hostConn.SetRequestHandler(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		switch method {
		case MethodAsk:
			return json.Marshal(ask.Answer{Answers: []ask.ItemAnswer{{ID: "q1", OptionID: "a"}}})
		case MethodNotify:
			var n ask.Notification
			_ = json.Unmarshal(params, &n)
			if n.Text == "" {
				return nil, seamerr.New(seamerr.ErrInvalid, "test", "通知正文不能为空", false)
			}
			return json.RawMessage(`{}`), nil
		default:
			return nil, seamerr.Unimplemented("test", "未知方法")
		}
	})
	go func() { _ = hostConn.Serve() }()
	go func() { _ = agentConn.Serve() }()

	asker := NewAsker(agentConn)
	if asker.Name() != AskerName {
		t.Fatalf("通道名不符: %q", asker.Name())
	}
	answer, err := asker.Ask(ctx, ask.Request{SessionID: "s1", Questions: []ask.Question{{ID: "q1", Question: "?"}}})
	if err != nil || len(answer.Answers) != 1 || answer.Answers[0].OptionID != "a" {
		t.Fatalf("提问往返失败: %+v err=%v", answer, err)
	}
	if err := asker.Notify(ctx, ask.Notification{SessionID: "s1", Text: "完成"}); err != nil {
		t.Fatalf("通知失败: %v", err)
	}
}
