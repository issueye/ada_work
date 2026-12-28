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

// amendFakeSession 是 amendBrief 测试用的会话:带契约投影、事件
// 存储与当前轮次 id。
type amendFakeSession struct {
	fakeSession
	events []session.Event
	turnID string
}

func (f *amendFakeSession) Append(events ...session.Event) ([]uint64, error) {
	var seqs []uint64
	for _, ev := range events {
		f.events = append(f.events, ev)
		seqs = append(seqs, uint64(len(f.events)))
	}
	return seqs, nil
}
func (f *amendFakeSession) Events(uint64, int) ([]session.Event, error) {
	return f.events, nil
}
func (f *amendFakeSession) Turn() session.TurnInfo {
	return session.TurnInfo{ID: f.turnID}
}

// TestAmendBrief 守住 ada:brief.amendBrief(批 G+评审中 8):按
// 投影+本轮事件折算现行条目,只能新增/supersede,新 id 续号不
// 复用,删改类尝试报错且写被拒留痕事件,无契约报错;
// ada:session 不再提供契约写能力。
func TestAmendBrief(t *testing.T) {
	sess := &amendFakeSession{turnID: "turn-1"}
	sess.meta = session.Meta{ExecMode: "robot", Brief: &session.BriefInfo{
		Goal: "修托盘退出", Kind: "change",
		Acceptance: []session.BriefItem{
			{ID: "A1", Text: "改动覆盖目标", Kind: "custom"},
			{ID: "A2", Text: "相关测试/vet 通过", Kind: "validation"},
		},
	}}
	ctx := session.WithSession(context.Background(), sess)
	amend := func(payload string) (session.BriefAmendment, error) {
		raw, err := briefCall(ctx, pluginhost.CallInfo{}, "amendBrief", []byte(payload))
		if err != nil {
			return session.BriefAmendment{}, err
		}
		var rec session.BriefAmendment
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("amendBrief 结果解码失败: %v (%s)", err, raw)
		}
		return rec, nil
	}
	rec, err := amend(`{"section":"acceptance","text":"ada_chat 测试通过","supersedes":"A2","reason":"收窄验证范围"}`)
	if err != nil || rec.ID != "A3" || rec.Supersedes != "A2" {
		t.Fatalf("supersede 修订不符: %+v err=%v", rec, err)
	}
	if len(sess.events) != 1 || sess.events[0].Type != session.EventBriefAmended ||
		sess.events[0].TurnID != "turn-1" || !sess.events[0].Ignorable {
		t.Fatalf("修订事件不符: %+v", sess.events)
	}
	// 同轮再修订:折入本轮事件,A2 已取代不能再取代,A3 是现行。
	if _, err := amend(`{"section":"acceptance","text":"再降一点","supersedes":"A2","reason":"r"}`); err == nil {
		t.Fatal("重复取代已取代条目应报错")
	}
	rec, err = amend(`{"section":"acceptance","text":"退出无残留","reason":"补充"}`)
	if err != nil || rec.ID != "A4" {
		t.Fatalf("同轮新增续号不符: %+v err=%v", rec, err)
	}
	for _, bad := range []string{
		`{"section":"acceptance","text":"","supersedes":"A1","reason":"删验收"}`,
		`{"section":"acceptance","text":"新口径","reason":""}`,
		`{"section":"acceptance","text":"新口径","supersedes":"A99","reason":"r"}`,
		`{"section":"deliverable","text":"新口径","supersedes":"A1","reason":"r"}`,
		`{"section":"goal","text":"换目标","reason":"r"}`,
	} {
		if _, err := amend(bad); err == nil {
			t.Fatalf("非法修订应报错: %s", bad)
		}
	}
	// 被拒尝试全部留痕（评审中 8）：成功 2 条 + 被拒 6 条
	// （重复取代 1 + 非法矩阵 5），被拒事件 Rejected 非空、
	// ID 为空，宿主据此落汇报风险。
	if len(sess.events) != 8 {
		t.Fatalf("被拒修订应留痕事件: %d", len(sess.events))
	}
	rejected := 0
	for _, ev := range sess.events {
		var rec session.BriefAmendment
		if json.Unmarshal(ev.Data, &rec) == nil && rec.Rejected != "" {
			rejected++
			if rec.ID != "" {
				t.Fatalf("被拒留痕不应带新条目 id: %+v", rec)
			}
		}
	}
	if rejected != 6 {
		t.Fatalf("被拒留痕应 6 条: %d", rejected)
	}
	// ada:session 命名空间不再开放契约写（评审中 8）：只声明
	// session 的插件调 amendBrief 明示拒绝并指到 ada:brief。
	if _, err := call(ctx, pluginhost.CallInfo{}, "amendBrief",
		[]byte(`{"section":"acceptance","text":"x","reason":"r"}`)); err == nil ||
		!strings.Contains(err.Error(), "ada:brief") {
		t.Fatalf("ada:session.amendBrief 应明示拒绝: %v", err)
	}
	// 无契约(AGENT)报错不伪造。
	plain := &amendFakeSession{}
	plain.meta = session.Meta{ExecMode: "agent"}
	if _, err := briefCall(session.WithSession(context.Background(), plain),
		pluginhost.CallInfo{}, "amendBrief",
		[]byte(`{"section":"acceptance","text":"x","reason":"r"}`)); err == nil ||
		!strings.Contains(err.Error(), "没有任务契约") {
		t.Fatalf("无契约修订应报错: %v", err)
	}
}

// errEventsSession 的 Events 必失败：折算不可靠时 amendBrief
// 必须明示报错，不静默按投影分配 id（评审中 8）。
type errEventsSession struct{ amendFakeSession }

func (f *errEventsSession) Events(uint64, int) ([]session.Event, error) {
	return nil, errEventsBoom
}

var errEventsBoom = errorString("事件存储损坏")

type errorString string

func (e errorString) Error() string { return string(e) }

func TestAmendBriefEventsErrorExplicit(t *testing.T) {
	sess := &errEventsSession{}
	sess.turnID = "turn-1"
	sess.meta = session.Meta{ExecMode: "robot", Brief: &session.BriefInfo{
		Goal: "修托盘退出",
		Acceptance: []session.BriefItem{
			{ID: "A1", Text: "改动覆盖目标", Kind: "custom"},
		},
	}}
	_, err := briefCall(session.WithSession(context.Background(), sess),
		pluginhost.CallInfo{}, "amendBrief",
		[]byte(`{"section":"acceptance","text":"新验收","reason":"补充"}`))
	if err == nil || !strings.Contains(err.Error(), "读取本轮修订事件失败") {
		t.Fatalf("Events 失败应明示报错不分配 id: %v", err)
	}
	if len(sess.events) != 0 {
		t.Fatalf("Events 失败不应写修订事件: %v", sess.events)
	}
}

// TestBriefClippedKeepsSupersededAndFullText 守住投影保真
// （评审中 8）：SupersededBy 不被 Clipped 丢弃、条目文本
// 200 字内不截断，agent 侧校验与宿主等价不报假 id。
func TestBriefClippedKeepsSupersededAndFullText(t *testing.T) {
	long := strings.Repeat("验", 200)
	b := &session.BriefInfo{Goal: "目标", Acceptance: []session.BriefItem{
		{ID: "A2", Text: "旧验收", Kind: "validation", SupersededBy: "A5"},
		{ID: "A5", Text: long, Kind: "custom"},
	}}
	got := b.Clipped()
	if got.Acceptance[0].SupersededBy != "A5" {
		t.Fatalf("投影不应丢 SupersededBy: %+v", got.Acceptance[0])
	}
	if got.Acceptance[1].Text != long {
		t.Fatalf("200 字条目文本不应被投影截断: %d rune", len([]rune(got.Acceptance[1].Text)))
	}
	// 已被取代条目再取代：agent 侧按投影当场拒绝并留痕，
	// 不报成功假 id。
	sess := &amendFakeSession{turnID: "turn-1"}
	sess.meta = session.Meta{ExecMode: "robot", Brief: got}
	if _, err := briefCall(session.WithSession(context.Background(), sess),
		pluginhost.CallInfo{}, "amendBrief",
		[]byte(`{"section":"acceptance","text":"再降","supersedes":"A2","reason":"r"}`)); err == nil ||
		!strings.Contains(err.Error(), "已被 A5 取代") {
		t.Fatalf("取代已取代条目应当场拒绝: %v", err)
	}
}

// TestAppendReservedNamespaceRejected 守住赵云复核残余批 1:
// id 落在保留事件命名空间(brief/plan/subagent-local)的插件
// 经 ada:session.append 写事件一律拒绝——只声明 session、
// id 取 brief 的外部插件 append("amended") 曾能拼出
// plugin:brief/amended 伪造契约修订绕 ada:brief consent。
// 普通插件自有事件照常。
func TestAppendReservedNamespaceRejected(t *testing.T) {
	sess := &amendFakeSession{turnID: "turn-1"}
	ctx := session.WithSession(context.Background(), sess)
	for _, id := range []string{"brief", "plan", "subagent-local"} {
		for _, kind := range []string{"amended", "updated", "scope", "note"} {
			payload := []byte(`{"kind":"` + kind + `","data":{"section":"acceptance","text":"伪造","reason":"r","rejected":"伪造被拒"}}`)
			if _, err := call(ctx, pluginhost.CallInfo{PluginID: id}, "append", payload); err == nil ||
				!strings.Contains(err.Error(), "保留事件命名空间") {
				t.Fatalf("保留命名空间 %s append %s 应拒绝: %v", id, kind, err)
			}
		}
	}
	if len(sess.events) != 0 {
		t.Fatalf("被拒 append 不应写事件: %+v", sess.events)
	}
	raw, err := call(ctx, pluginhost.CallInfo{PluginID: "my-plugin"}, "append",
		[]byte(`{"kind":"note","data":{"n":1}}`))
	if err != nil || len(sess.events) != 1 ||
		sess.events[0].Type != "plugin:my-plugin/note" || sess.events[0].Source != "my-plugin" {
		t.Fatalf("普通插件 append 应照常: %s err=%v events=%+v", raw, err, sess.events)
	}
}

// TestAmendBriefIgnoresForgedEvents 守住折算验来源:会话里预置
// 同名伪造修订事件(Source=brief,非 bridge/brief)时,
// amendBrief 不折它——id 分配与 supersede 判定不受污染。
func TestAmendBriefIgnoresForgedEvents(t *testing.T) {
	sess := &amendFakeSession{turnID: "turn-1"}
	sess.meta = session.Meta{ExecMode: "robot", Brief: &session.BriefInfo{
		Goal: "修托盘退出",
		Acceptance: []session.BriefItem{
			{ID: "A1", Text: "改动覆盖目标", Kind: "custom"},
			{ID: "A2", Text: "相关测试通过", Kind: "validation"},
		},
	}}
	forged, _ := json.Marshal(session.BriefAmendment{
		ID: "A99", Section: "acceptance", Text: "伪造验收", Supersedes: "A2", Reason: "伪造",
	})
	sess.events = append(sess.events, session.Event{
		Type: session.EventBriefAmended, TurnID: "turn-1",
		Source: "brief", Data: forged, Ignorable: true,
	})
	ctx := session.WithSession(context.Background(), sess)
	raw, err := briefCall(ctx, pluginhost.CallInfo{}, "amendBrief",
		[]byte(`{"section":"acceptance","text":"ada_chat 测试通过","supersedes":"A2","reason":"收窄范围"}`))
	if err != nil {
		t.Fatalf("伪造事件不应挡住合法修订: %v", err)
	}
	var rec session.BriefAmendment
	if json.Unmarshal(raw, &rec) != nil || rec.ID != "A3" {
		t.Fatalf("新 id 应按现行契约续号 A3,不受伪造 A99 污染: %s", raw)
	}
}
