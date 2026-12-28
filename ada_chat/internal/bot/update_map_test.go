package bot

// RPC 路径的事件映射:control.Update 直接落成界面状态,不经过 RPC 词表。
// 测试按 rpcmap 的既有载荷形状构造数据(它是同一条线的 agent 侧实现)。

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"

	"ada_chat/internal/app"
)

// fixture 建一个最小 App 与一条已绑定的 turn。
func fixture() (*app.App, *Supervisor, *instance) {
	a := &app.App{Bots: []*app.Bot{{ID: 2, Name: "b"}}}
	a.Sessions = []*app.Session{{
		ID: 1, BotID: 2,
		Messages: []*app.Message{{ID: 5, Role: app.RoleAssistant, Streaming: true}},
	}}
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{
		"s1": {BotID: 2, Turn: 5, SessionID: 1},
	}}
	return a, s, r
}

// feed 走真实的事件入口:supervisor 在 OnUpdate 里调用 rpcUpdate。
func feed(t *testing.T, s *Supervisor, r *instance, u control.Update) {
	t.Helper()
	r.touch()
	s.rpcUpdate(r, u)
}

func TestRPCUpdateDeltaAndMessage(t *testing.T) {
	a, s, r := fixture()
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateAssistantDelta, Data: json.RawMessage(`{"text":"你好"}`)})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateAssistantReasoning, Data: json.RawMessage(`{"text":"想想"}`)})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.TypeAssistantMessage,
		Data: json.RawMessage(`{"message":{"content":[{"kind":"text","text":"，世界"}]}}`)})

	msg := a.Sessions[0].Messages[0]
	if msg.Text != "你好，世界" {
		t.Fatalf("正文增量/整段消息映射不符: %q", msg.Text)
	}
	reasoning := false
	for _, p := range msg.Parts {
		if p.Kind == app.PartReasoning && p.Text == "想想" {
			reasoning = true
		}
	}
	if !reasoning {
		t.Fatalf("推理段映射不符: %+v", msg.Parts)
	}
}

func TestRPCUpdateTools(t *testing.T) {
	a, s, r := fixture()
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.TypeToolCall,
		Data: json.RawMessage(`{"id":"call-1","name":"write_file","args":{"path":"out.txt"}}`)})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateToolProgress,
		Data: json.RawMessage(`{"call":{"id":"call-1"},"text":"写到一半"}`)})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.TypeToolResult,
		Data: json.RawMessage(`{"call":{"id":"call-1"},"result":{"status":"ok","content":[{"kind":"text","text":"已写入"}]}}`)})

	msg := a.Sessions[0].Messages[0]
	if len(msg.Tools) != 1 {
		t.Fatalf("应有一条工具卡片: %+v", msg.Tools)
	}
	tc := msg.Tools[0]
	if tc.ID != "call-1" || tc.Name != "write_file" || tc.Args == "" {
		t.Fatalf("工具调用字段不符: %+v", tc)
	}
	if tc.State != app.ToolDone || tc.Result != "已写入" {
		t.Fatalf("工具结果没写回: %+v", tc)
	}
}

// TestRPCUpdateToolImages 守住工具结果里的图片块:base64 解码后交给宿主落盘,
// 名字取自调用参数里的 path,文本结果与图片同时保留。
func TestRPCUpdateToolImages(t *testing.T) {
	a, s, r := fixture()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{R: 20, G: 180, B: 90, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())

	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.TypeToolCall,
		Data: json.RawMessage(`{"id":"call-img","name":"image_read","args":{"path":"assets/cat.png"}}`)})
	payload := fmt.Sprintf(`{"call":{"id":"call-img","name":"image_read","args":{"path":"assets/cat.png"}},"result":{"status":"ok","content":[{"kind":"text","text":"已读取图片"},{"kind":"image","mimeType":"image/png","resource":"%s"}]}}`, b64)
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.TypeToolResult, Data: json.RawMessage(payload)})

	msg := a.Sessions[0].Messages[0]
	if len(msg.Tools) != 1 {
		t.Fatalf("应有一条工具卡片: %+v", msg.Tools)
	}
	tc := msg.Tools[0]
	if tc.State != app.ToolDone || tc.Result != "已读取图片" {
		t.Fatalf("文本结果或状态丢失: %+v", tc)
	}
	if len(tc.Images) != 1 {
		t.Fatalf("应落下一张工具图片: %+v", tc.Images)
	}
	got := tc.Images[0]
	if got.Name != "cat.png" || got.Bytes != buf.Len() {
		t.Fatalf("图片元数据不对: %+v", got)
	}
	data, err := os.ReadFile(got.Path)
	if err != nil || !bytes.Equal(data, buf.Bytes()) {
		t.Fatalf("落盘图片内容不一致: err=%v", err)
	}
}

// TestRPCUpdateToolImagesRejectsInvalid 坏 base64 / 非图片字节不应影响工具卡片与文本结果。
func TestRPCUpdateToolImagesRejectsInvalid(t *testing.T) {
	a, s, r := fixture()
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.TypeToolResult,
		Data: json.RawMessage(`{"call":{"id":"c1","name":"image_read","args":{"path":"a.png"}},"result":{"status":"ok","content":[{"kind":"text","text":"读到了"},{"kind":"image","resource":"!!!"},{"kind":"image","resource":"aGVsbG8="}]}}`)})
	tc := a.Sessions[0].Messages[0].Tools[0]
	if tc.State != app.ToolDone || tc.Result != "读到了" || len(tc.Images) != 0 {
		t.Fatalf("非法图片块应被跳过: %+v", tc)
	}
}

func TestRPCUpdateUsageContextPlan(t *testing.T) {
	a, s, r := fixture()
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateUsage,
		Data: json.RawMessage(`{"inputTokens":100,"outputTokens":20,"cacheRead":60,"lastInputTokens":40,"lastCacheRead":10,"contextWindow":8192,"model":"m1"}`)})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateContext,
		Data: json.RawMessage(`{"source":"记忆召回","text":"用户偏好中文"}`)})
	plan := planseam.Encode(planseam.Plan{Title: "计划", Steps: []planseam.Step{
		{Content: "第一步", Status: planseam.StatusInProgress},
		{Content: "第二步", Status: planseam.StatusPending, Priority: planseam.PriorityHigh},
	}})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: planseam.EventUpdated, Source: planseam.EventSource, Data: plan})

	sess := a.Sessions[0]
	if u := sess.Usage; u == nil || u.InputTokens != 100 || u.ContextWindow != 8192 || u.Model != "m1" {
		t.Fatalf("用量快照不符: %+v", u)
	}
	if u := sess.Usage; u == nil || u.LastInputTokens != 40 || u.LastCacheRead != 10 {
		t.Fatalf("最近一次调用用量没透传: %+v", u)
	}
	msg := sess.Messages[0]
	if len(msg.Parts) == 0 || msg.Parts[len(msg.Parts)-1].Kind != app.PartContext ||
		msg.Parts[len(msg.Parts)-1].Text != "记忆召回" {
		t.Fatalf("上下文注入没落成一行: %+v", msg.Parts)
	}
	if sess.Todo == nil || len(sess.Todo.Steps) != 2 || sess.Todo.Title != "计划" {
		t.Fatalf("计划映射不符: %+v", sess.Todo)
	}
	// 伪造计划事件(Source 不是 bridge/plan)不进任务面板。
	forged := planseam.Encode(planseam.Plan{Title: "伪造计划", Steps: []planseam.Step{
		{Content: "伪造步", Status: planseam.StatusCompleted},
	}})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: planseam.EventUpdated, Source: "plan", Data: forged})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: planseam.EventUpdated, Data: forged})
	if sess.Todo.Title != "计划" || len(sess.Todo.Steps) != 2 {
		t.Fatalf("伪造计划事件不应覆盖任务面板: %+v", sess.Todo)
	}
}

// 会话回顾在回合结束后回来:落成这一轮助手消息下的「回顾」行。
// 跳过也要落(带原因),否则「模型判定不值得记」在界面上和没启用一样。
func TestRPCUpdateReview(t *testing.T) {
	a, s, _ := fixture()
	// 回合已经收尾:绑定保留(回顾要写记忆、要上报),但只接受回顾结果。
	r := &instance{rpcBindings: map[string]rpcBinding{
		"s1": {BotID: 2, Turn: 5, SessionID: 1, Ended: true},
	}}
	// 收尾之后的正文增量必须丢弃:它属于已结束的那一轮。
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateAssistantDelta,
		Data: json.RawMessage(`{"text":"不该出现"}`)})
	if got := a.Sessions[0].Messages[0].Text; got != "" {
		t.Fatalf("收尾后的增量不应改写消息: %q", got)
	}

	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateReview,
		Data: json.RawMessage(`{"action":"skip","written":0,"reason":"内容可直接从文件读到","kinds":[]}`)})
	msg := a.Sessions[0].Messages[0]
	if msg.Review == nil || msg.Review.Action != "skip" || msg.Review.Reason == "" {
		t.Fatalf("回顾结果没落进消息: %+v", msg.Review)
	}

	// 同一轮补发「记住」时以后到的为准。
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateReview,
		Data: json.RawMessage(`{"action":"remember","written":2,"reason":"用户明确了偏好","kinds":["反思","总结"]}`)})
	if msg.Review.Action != "remember" || msg.Review.Written != 2 || len(msg.Review.Kinds) != 2 {
		t.Fatalf("补发的回顾结果没覆盖: %+v", msg.Review)
	}
}

// 新一轮已经开始(绑定未收尾)时,上一轮迟到的回顾结果丢弃:
// 宁可不显示,也不能贴到新一轮的消息上。
func TestRPCUpdateDropsLateReviewForActiveTurn(t *testing.T) {
	a, s, r := fixture()
	feed(t, s, r, control.Update{SessionID: "s1", Kind: control.UpdateReview,
		Data: json.RawMessage(`{"action":"remember","written":1,"reason":"上一轮的结论"}`)})
	if a.Sessions[0].Messages[0].Review != nil {
		t.Fatalf("进行中的一轮不该接受上一轮的回顾: %+v", a.Sessions[0].Messages[0].Review)
	}
}

// 没有会话绑定的更新(例如回放期)直接丢弃,不写进界面。
func TestRPCUpdateIgnoresUnboundSession(t *testing.T) {
	a, s, _ := fixture()
	r := &instance{rpcBindings: map[string]rpcBinding{}}
	feed(t, s, r, control.Update{SessionID: "unknown", Kind: control.UpdateAssistantDelta,
		Data: json.RawMessage(`{"text":"不该出现"}`)})
	if got := a.Sessions[0].Messages[0].Text; got != "" {
		t.Fatalf("未绑定会话的更新不应落进界面: %q", got)
	}
}

// TestRPCUpdateBriefAmended 守住契约修订事件映射(批 G):
// plugin:brief/amended 落到本轮契约 append-only 修订,被拒尝试
// 留痕,不改已有验收原文。
func TestRPCUpdateBriefAmended(t *testing.T) {
	a, s, r := fixture()
	msg := a.Sessions[0].Messages[0]
	msg.ExecMode = app.ExecModeRobot
	msg.Brief = &app.TaskBrief{Goal: "修托盘", Kind: "change",
		Acceptance: []app.BriefItem{
			{ID: "A1", Text: "覆盖目标", Kind: app.BriefItemCustom},
			{ID: "A2", Text: "测试通过", Kind: app.BriefItemValidation},
		}}
	// 伪造修订(Source 是插件 id brief / 无可信 Source 的 emit
	// 冒充)不落契约,伪造被拒留痕也不进汇报风险(赵云复核
	// 残余批 1)。
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.EventBriefAmended, Source: "brief",
		Data: json.RawMessage(`{"id":"A3","section":"acceptance","text":"伪造验收","supersedes":"A2","reason":"伪造"}`)})
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.EventBriefAmended,
		Data: json.RawMessage(`{"section":"acceptance","text":"伪造","reason":"伪造","rejected":"伪造被拒"}`)})
	if len(msg.Brief.Acceptance) != 2 || len(msg.Brief.Amendments) != 0 ||
		msg.Brief.Acceptance[1].SupersededBy != "" {
		t.Fatalf("伪造修订不应落契约: %+v", msg.Brief)
	}
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.EventBriefAmended, Source: session.BriefAmendSource,
		Data: json.RawMessage(`{"id":"A3","section":"acceptance","text":"ada_chat 测试通过","supersedes":"A2","reason":"收窄范围"}`)})
	if len(msg.Brief.Acceptance) != 3 || msg.Brief.Acceptance[1].SupersededBy != "A3" ||
		msg.Brief.Acceptance[1].Text != "测试通过" ||
		msg.Brief.Acceptance[2].Kind != app.BriefItemCustom || // supersede 不继承类别,降 custom 防自证
		len(msg.Brief.Amendments) != 1 || msg.Brief.Amendments[0].RunID != msg.ID {
		t.Fatalf("修订映射不符: %+v", msg.Brief)
	}
	feed(t, s, r, control.Update{SessionID: "s1", Kind: session.EventBriefAmended, Source: session.BriefAmendSource,
		Data: json.RawMessage(`{"section":"acceptance","text":"","supersedes":"A1","reason":"删验收"}`)})
	if len(msg.Brief.Acceptance) != 3 || len(msg.Brief.Amendments) != 2 ||
		!strings.Contains(msg.Brief.Amendments[1].Rejected, "不能删改已有验收") {
		t.Fatalf("被拒修订应留痕且不改契约: %+v", msg.Brief.Amendments)
	}
}
