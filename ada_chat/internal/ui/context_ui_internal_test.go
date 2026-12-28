package ui

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

type contextEngine struct {
	injected string
}

func (e *contextEngine) Start(*app.Bot) error { return nil }
func (e *contextEngine) Stop(int) error       { return nil }
func (e *contextEngine) Send(*app.Bot, int, string, int) error {
	return nil
}
func (e *contextEngine) Cancel(int, int) error { return nil }
func (e *contextEngine) Approve(int, string, bool, string) error {
	return nil
}
func (e *contextEngine) Close() error { return nil }
func (e *contextEngine) InjectContext(_ int, text string) error {
	e.injected = text
	return nil
}

func TestContextDialogInjectsIntoRunningTurn(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{
		ActiveID: 1,
		Bots:     []*app.Bot{{ID: 2, Name: "小A", Workspace: t.TempDir()}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 2, Updated: time.Now(),
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "开始", At: time.Now()},
				{ID: 2, Role: app.RoleAssistant, Text: "生成中", At: time.Now(), Streaming: true},
			},
		}},
		Engine: &contextEngine{},
	}
	u := New(a)
	u.contextUp = true
	u.contextDraft = "补充一段接口约定"
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("插入上下文"); !ok {
		t.Fatal("应显示插入上下文弹窗")
	}
	uiShot(t, tt, "context-inject.png")
	if err := tt.Click("插入"); err != nil {
		t.Fatalf("点插入失败: %v", err)
	}
	tt.Frame()
	msg := a.Sessions[0].Messages[1]
	if len(msg.Parts) != 1 || msg.Parts[0].Kind != app.PartContext {
		t.Fatalf("应插入上下文 part: %+v", msg.Parts)
	}
	if u.contextUp {
		t.Fatal("成功后弹窗应关闭")
	}
}

// TestContextInjectionRowAlignsAndExpands 守住上下文注入行的三点:
// 缩进要和工具/思考行对齐;默认收起(过程区只多一行);点开能看到真正插进去的正文。
func TestContextInjectionRowAlignsAndExpands(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	call := &app.ToolCall{ID: "call-1", Name: "list_dir", State: app.ToolDone}
	msg := &app.Message{
		ID: 2, Role: app.RoleAssistant, Streaming: true, At: time.Now(),
		Tools: []*app.ToolCall{call},
		Parts: []app.Part{
			{Kind: app.PartTool, ToolID: call.ID},
			{Kind: app.PartContext, Text: "来自 心理咨询专家", Detail: "补充：先看 docs/orch.md 再改"},
		},
	}
	a := &app.App{
		ActiveID: 1,
		Bots:     []*app.Bot{{ID: 2, Name: "小A", Workspace: t.TempDir()}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 2, Updated: time.Now(), Messages: []*app.Message{msg},
		}},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 工具行与注入行都是整行触发器：左边缘必须一致，才对得齐图标槽与文字列。
	toolRow, ok := tt.Find("list_dir")
	if !ok {
		t.Fatal("应显示工具行")
	}
	ctxRow, ok := tt.Find("上下文注入 · 来自 心理咨询专家")
	if !ok {
		t.Fatal("应显示上下文注入行")
	}
	if math.Abs(float64(ctxRow.X-toolRow.X)) > 0.5 {
		t.Fatalf("上下文注入行没有和工具行对齐: 注入 x=%.1f，工具 x=%.1f", ctxRow.X, toolRow.X)
	}
	// 文字列应在图标槽之后（与工具/思考行共用 processIndent）。
	ctxText, ok := tt.Find("上下文注入")
	if !ok {
		t.Fatal("应显示上下文注入行的文字")
	}
	if math.Abs(float64(ctxText.X-(ctxRow.X+processIndent))) > 0.5 {
		t.Fatalf("上下文注入文字没有落在图标槽之后: 文字 x=%.1f，应为 %.1f", ctxText.X, ctxRow.X+processIndent)
	}
	// 默认收起:正文不该占地方,过程区只多一行。
	if tt.HasText("docs/orch.md") {
		t.Fatal("注入内容应默认收起,不直接铺开")
	}
	uiShot(t, tt, "context-inject-row.png")
	if err := tt.Click("上下文注入"); err != nil {
		t.Fatalf("点上下文注入失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !msg.Parts[1].Open {
		t.Fatal("点击后应记住展开状态")
	}
	if !tt.HasText("docs/orch.md") {
		t.Fatal("展开后应能看到插入的正文")
	}
}
