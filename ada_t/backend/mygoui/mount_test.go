package mygoui

// retained 测试挂载:Renderer 先收树(pending),Tester view 挂载时对账;
// 更新走 ApplyTree + Frame(模拟 JS 新树到达)。

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/widget"
)

func mountTree(t *testing.T, tree *widget.Node, w, h float32, fire backend.DispatchFunc) (*ui.Tester, *Renderer) {
	t.Helper()
	r := NewRenderer()
	if fire != nil {
		r.SetDispatch(fire)
	}
	r.ApplyTree("w", tree)
	tt := ui.NewTester(func() { r.View("w") }, w, h)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt, r
}

func updateTree(r *Renderer, tt *ui.Tester, tree *widget.Node) {
	r.ApplyTree("w", tree)
	tt.Frame()
}

// TestViewRemountReplaysLatestTree 守住重挂载重放最新树:新树对账
// 还 Post 在旧窗队列里、旧窗不再帧时,换窗挂载必须直接画最新状态,
// 不能停在旧树(桌面宠物展开后换展开尺寸窗仍画收起态)。
func TestViewRemountReplaysLatestTree(t *testing.T) {
	text := func(s string) *widget.Node {
		return &widget.Node{ID: "root", Tag: "Column", Children: []*widget.Node{
			{ID: "label", Tag: "Text", Props: map[string]any{"text": s}},
		}}
	}
	tt, r := mountTree(t, text("收起态"), 320, 200, nil)
	if !tt.HasText("收起态") {
		t.Fatalf("首挂载应画收起态: %v", tt.Texts())
	}
	// 新树到达但旧窗不帧:对账只 Post 进旧 ctx 队列。
	r.ApplyTree("w", text("展开态"))
	et := ui.NewTester(func() { r.View("w") }, 640, 480)
	t.Cleanup(et.Close)
	et.Frame()
	if !et.HasText("展开态") {
		t.Fatalf("重挂载应重放最新树: %v", et.Texts())
	}
}

// slotInput 取测试槽位的输入绑定表(断言 signal 值用)。
func slotInput(r *Renderer) *winInput {
	return r.slot("w").input
}
