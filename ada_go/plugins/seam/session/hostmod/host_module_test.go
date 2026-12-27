package hostmod

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// fakeSession 只实现 current() 用到的 ID/Meta,其余方法不被本测试调用。
type fakeSession struct{ meta session.Meta }

func (f fakeSession) ID() string         { return "s1" }
func (f fakeSession) Meta() session.Meta { return f.meta }
func (f fakeSession) Append(...session.Event) ([]uint64, error) {
	return nil, nil
}
func (f fakeSession) Events(uint64, int) ([]session.Event, error) { return nil, nil }
func (f fakeSession) Subscribe(uint64) (<-chan session.Event, contract.Dispose) {
	return nil, func(context.Context) error { return nil }
}
func (f fakeSession) Turn() session.TurnInfo { return session.TurnInfo{} }
func (f fakeSession) Fork(uint64) (session.Session, contract.Dispose, error) {
	return nil, nil, nil
}
func (f fakeSession) Compact(context.Context, uint64, session.Event) error { return nil }
func (f fakeSession) Project(string) (any, error)                          { return nil, nil }

// TestCurrentModeProjection 守住 ada:session.current() 的模式投影
// (批 1):声明过带 execMode/kind/brief,未声明三键缺省不伪造,
// 无会话上下文仍返回 null。
func TestCurrentModeProjection(t *testing.T) {
	robot := fakeSession{meta: session.Meta{
		Title: "主会话", Workspace: "ws", ExecMode: "robot", Kind: "main",
		Brief: &session.BriefInfo{Goal: "修托盘退出", Kind: "change",
			Acceptance: []session.BriefItem{{ID: "A1", Text: "测试全绿"}}},
	}}
	ctx := session.WithSession(context.Background(), robot)
	raw, err := call(ctx, pluginhost.CallInfo{}, "current", nil)
	if err != nil {
		t.Fatalf("current 失败: %v", err)
	}
	var got struct {
		ID        string             `json:"id"`
		ExecMode  string             `json:"execMode"`
		Kind      string             `json:"kind"`
		Brief     *session.BriefInfo `json:"brief"`
		Workspace string             `json:"workspace"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("current 结果解码失败: %v (%s)", err, raw)
	}
	if got.ExecMode != "robot" || got.Kind != "main" || got.Brief == nil ||
		got.Brief.Goal != "修托盘退出" || len(got.Brief.Acceptance) != 1 {
		t.Fatalf("current 模式投影不符: %s", raw)
	}

	plain := fakeSession{meta: session.Meta{Title: "直连会话"}}
	raw, err = call(session.WithSession(context.Background(), plain),
		pluginhost.CallInfo{}, "current", nil)
	if err != nil {
		t.Fatalf("current 失败: %v", err)
	}
	for _, key := range []string{`"execMode"`, `"kind"`, `"brief"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("未声明投影不应带 %s 键: %s", key, raw)
		}
	}

	raw, err = call(context.Background(), pluginhost.CallInfo{}, "current", nil)
	if err != nil || string(raw) != "null" {
		t.Fatalf("无会话 current 应为 null: %s err=%v", raw, err)
	}
}

// 评审 9:Meta 里非法 ExecMode/Kind/brief Kind 不透出,旧值归一,
// brief 限长净化后才给插件。
func TestCurrentModeProjectionSanitized(t *testing.T) {
	bad := fakeSession{meta: session.Meta{
		Title: "主会话", ExecMode: strings.Repeat("x", 200), Kind: "evil",
		Brief: &session.BriefInfo{Goal: strings.Repeat("长", 300), Kind: "evil-kind",
			Acceptance: []session.BriefItem{{ID: "A1", Text: "测试", Kind: "evil"}}},
	}}
	raw, err := call(session.WithSession(context.Background(), bad),
		pluginhost.CallInfo{}, "current", nil)
	if err != nil {
		t.Fatalf("current 失败: %v", err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("current 结果解码失败: %v (%s)", err, raw)
	}
	for _, key := range []string{"execMode", "kind"} {
		if _, ok := top[key]; ok {
			t.Fatalf("非法投影不应透出顶层 %s: %s", key, raw)
		}
	}
	if strings.Contains(string(raw), "evil") {
		t.Fatalf("非法 Kind 原文不应透出: %s", raw)
	}
	var got struct {
		Brief *session.BriefInfo `json:"brief"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Brief == nil ||
		len([]rune(got.Brief.Goal)) > 201 || got.Brief.Acceptance[0].Kind != "custom" {
		t.Fatalf("brief 应限长净化: %s err=%v", raw, err)
	}
	legacy := fakeSession{meta: session.Meta{ExecMode: "quiet", Kind: "side"}}
	raw, err = call(session.WithSession(context.Background(), legacy),
		pluginhost.CallInfo{}, "current", nil)
	if err != nil || !strings.Contains(string(raw), `"execMode":"robot"`) {
		t.Fatalf("旧值 quiet 应归一 robot 透出: %s err=%v", raw, err)
	}
}
