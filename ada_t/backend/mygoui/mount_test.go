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

// slotInput 取测试槽位的输入绑定表(断言 signal 值用)。
func slotInput(r *Renderer) *winInput {
	return r.slot("w").input
}
