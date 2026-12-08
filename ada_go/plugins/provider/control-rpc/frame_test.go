package controlrpc

// 线格式的 golden:报文形状一旦被两端采用就不能漂移,所以按字节比较。

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGoldenFrames(t *testing.T) {
	req, err := Request("c-1", "session.prompt", map[string]any{"sessionId": "s1", "text": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,"id":"c-1","m":"session.prompt","p":{"sessionId":"s1","text":"hi"}}`; string(req) != want {
		t.Fatalf("请求帧不符:\n got %s\nwant %s", req, want)
	}

	rep, err := Response("c-1", map[string]string{"stopReason": "end_turn"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,"id":"c-1","r":{"stopReason":"end_turn"}}`; string(rep) != want {
		t.Fatalf("响应帧不符:\n got %s\nwant %s", rep, want)
	}

	ev, err := Event(EventUpdate, map[string]string{"kind": "assistant/delta"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"v":1,"ev":"update","p":{"kind":"assistant/delta"}}`; string(ev) != want {
		t.Fatalf("事件帧不符:\n got %s\nwant %s", ev, want)
	}

	fail := Failure("c-1", "ELIMIT", "配额不足")
	if want := `{"v":1,"id":"c-1","e":{"code":"ELIMIT","msg":"配额不足"}}`; string(fail) != want {
		t.Fatalf("错误帧不符:\n got %s\nwant %s", fail, want)
	}
}

func TestDecodeRoundTrip(t *testing.T) {
	ev, err := Event(EventUpdate, json.RawMessage(`{"sessionId":"s1"}`))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Decode(ev)
	if err != nil {
		t.Fatalf("事件帧应能解码: %v", err)
	}
	if !m.IsEvent() || m.EV != EventUpdate || m.ID != "" {
		t.Fatalf("事件形状不符: %+v", m)
	}
	if string(m.P) != `{"sessionId":"s1"}` {
		t.Fatalf("事件载荷被改写: %s", m.P)
	}

	req, err := Request("c-2", "session.cancel", map[string]string{"sessionId": "s1"})
	if err != nil {
		t.Fatal(err)
	}
	m, err = Decode(req)
	if err != nil || !m.IsRequest() || m.M != "session.cancel" {
		t.Fatalf("请求帧解码不符: %+v err=%v", m, err)
	}
}

func TestDecodeRejects(t *testing.T) {
	cases := map[string]string{
		"版本不符":        `{"v":2,"id":"c-1","m":"hello"}`,
		"缺 v":         `{"id":"c-1","m":"hello"}`,
		"未知字段":        `{"v":1,"id":"c-1","m":"hello","x":1}`,
		"请求缺 id":      `{"v":1,"m":"hello"}`,
		"方法名非法":       `{"v":1,"id":"c-1","m":"Session.Prompt"}`,
		"请求带结果":       `{"v":1,"id":"c-1","m":"hello","r":{}}`,
		"响应同时带 r 与 e": `{"v":1,"id":"c-1","r":{},"e":{"code":"EINVALID","msg":"x"}}`,
		"错误缺 code":    `{"v":1,"id":"c-1","e":{"msg":"x"}}`,
		"事件带 id":      `{"v":1,"id":"c-1","ev":"update","p":{}}`,
		"事件带错误":       `{"v":1,"ev":"update","e":{"code":"EINVALID","msg":"x"}}`,
		"什么都不是":       `{"v":1}`,
		"不是 JSON":     `{`,
	}
	for name, raw := range cases {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("%s 应被拒绝: %s", name, raw)
		}
	}
}

func TestMaxLine(t *testing.T) {
	big := strings.Repeat("a", MaxLine+1)
	if _, err := Decode([]byte(`{"v":1,"m":"hello","id":"` + big + `"}`)); err == nil {
		t.Fatal("超过上限的帧应被拒绝")
	}
	// 刚好在上限内(这个报文本身很小,这里只验证边界不 panic)。
	if _, err := Decode([]byte(`{"v":1,"id":"c","m":"hello"}`)); err != nil {
		t.Fatalf("正常帧应通过: %v", err)
	}
}

func TestEncodeRejectsMixedKinds(t *testing.T) {
	if _, err := Encode(&Message{V: 1, ID: "c-1"}); err == nil {
		t.Fatal("既有 id 又没有结果/方法/事件应被拒绝")
	}
	if _, err := Encode(&Message{V: 1, M: "hello", EV: "update"}); err == nil {
		t.Fatal("同一帧既是请求又是事件应被拒绝")
	}
	if _, err := Encode(&Message{V: 1, EV: "update", ID: "c-1"}); err == nil {
		t.Fatal("事件带 id 应被拒绝")
	}
}
