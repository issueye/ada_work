package ui

import (
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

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
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("插入上下文"); !ok {
		t.Fatal("应显示插入上下文弹窗")
	}
	teamShot(t, tt, "context-inject.png")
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
