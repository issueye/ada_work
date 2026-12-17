package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestConversationMenuBranch 守住会话分支入口：从当前对话创建一条带上下文的分支，
// 切到新分支但来源会话保持原样；来源为正在生成的会话时显示错误而不创建。
func TestConversationMenuBranch(t *testing.T) {
	a := baseApp(t)
	// baseApp 手写 Session ID=1 但没初始化 nextID；把来源挪开，避免新分支撞号。
	a.Sessions[0].ID = 100
	a.ActiveID = 100
	a.Sessions[0].Updated = time.Now()
	a.Sessions[0].Messages = []*app.Message{
		{ID: 9001, Role: app.RoleUser, Text: "先分析登录页"},
		{ID: 9002, Role: app.RoleAssistant, Text: "已定位到错误码映射", At: time.Now()},
	}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("打开对话菜单失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("创建分支"); !ok {
		t.Fatalf("对话菜单缺少「创建分支」\n文本: %v", tt.Texts())
	}
	if err := tt.Click("创建分支"); err != nil {
		t.Fatalf("点创建分支失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()

	if len(a.Sessions) != 2 {
		t.Fatalf("创建分支后应有多一条会话: %d", len(a.Sessions))
	}
	branch := a.Current()
	if branch == nil || branch.ID == 100 || branch.BranchFromSessionID != 100 {
		t.Fatalf("应切到带来源标记的新分支: %+v", branch)
	}
	if branch.Title != "你好（分支）" || len(branch.Messages) != 2 ||
		branch.Messages[0].Text != "先分析登录页" || branch.Messages[1].Text != "已定位到错误码映射" {
		t.Fatalf("分支应复制上下文: %+v", branch)
	}
	source := a.SessionByID(100)
	if source == nil || len(source.Messages) != 2 || source.Messages[0].ID != 9001 {
		t.Fatalf("来源会话不应被分支修改: %+v", source)
	}
	shot(t, tt, "session-branch.png")

	// 正在生成时入口仍然存在，但点下去应提示错误且不产生分支。
	source.Messages = append(source.Messages, &app.Message{ID: 9003, Role: app.RoleAssistant, Streaming: true})
	u.SelectConversation(source.ID)
	tt.Frame()
	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("再次打开对话菜单失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("创建分支"); err != nil {
		t.Fatalf("点创建分支失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("正在生成") || len(a.Sessions) != 2 {
		t.Fatalf("正在生成的来源应拒绝分支且不新增会话: %v", tt.Texts())
	}
}
