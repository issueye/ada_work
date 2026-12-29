package hostui

// UI v2 批3 S1-3 守卫:弹窗协调器单开+排队不丢、破坏性/
// 审批高优先级插队不抢占、普通弹窗防饿死老化;带动作
// toast 延长 TTL 不 6 秒消失。

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestModalCoordinatorSingleOpenQueue(t *testing.T) {
	var coord ModalCoordinator
	opened := []string{}
	grant := func(id string) func() {
		return func() { opened = append(opened, id) }
	}
	if !coord.Request("editor", ModalNormal, grant("editor")) {
		t.Fatal("首个弹窗应立即放行")
	}
	if coord.Request("approval", ModalHigh, grant("approval")) {
		t.Fatal("已有弹窗开着时后来者应排队不叠加")
	}
	if coord.Request("rename", ModalNormal, grant("rename")) {
		t.Fatal("普通弹窗应排队")
	}
	// 同 id 重复申请不重复入队。
	coord.Request("rename", ModalNormal, grant("rename-dup"))
	if got := coord.Queued(); len(got) != 2 {
		t.Fatalf("队列应 2 条,实际 %v", got)
	}
	if len(opened) != 1 || opened[0] != "editor" {
		t.Fatalf("排队弹窗不应提前打开: %v", opened)
	}
	// 当前关闭:高优先级审批先于先申请的普通弹窗。
	if !coord.Release("editor") {
		t.Fatal("关闭当前应放行队首")
	}
	if coord.Active() != "approval" {
		t.Fatalf("审批应优先放行,实际 %q", coord.Active())
	}
	coord.Release("approval")
	if coord.Active() != "rename" {
		t.Fatalf("普通弹窗随后放行不丢,实际 %q", coord.Active())
	}
	coord.Release("rename")
	if coord.Active() != "" || len(coord.Queued()) != 0 {
		t.Fatalf("全部关闭后应空,active=%q queue=%v",
			coord.Active(), coord.Queued())
	}
	if len(opened) != 3 {
		t.Fatalf("三个弹窗应依次打开一次: %v", opened)
	}
}

func TestModalCoordinatorCancelQueued(t *testing.T) {
	var coord ModalCoordinator
	coord.Request("a", ModalNormal, nil)
	coord.Request("b", ModalNormal, nil)
	coord.Request("c", ModalNormal, nil)
	// b 在轮到前被程序关闭:撤申请,c 顶上不卡死。
	coord.Cancel("b")
	coord.Release("a")
	if coord.Active() != "c" {
		t.Fatalf("撤下 b 后应放行 c,实际 %q", coord.Active())
	}
	// Release 排队中的 id 等价 Cancel,不影响当前。
	coord.Request("d", ModalNormal, nil)
	coord.Release("d")
	if coord.Active() != "c" || len(coord.Queued()) != 0 {
		t.Fatalf("Release 排队项不应影响当前,active=%q queue=%v",
			coord.Active(), coord.Queued())
	}
}

func TestModalCoordinatorNormalNotStarved(t *testing.T) {
	var coord ModalCoordinator
	coord.Request("first", ModalNormal, nil)
	coord.Request("normal", ModalNormal, nil)
	// 一串高优先级插队:普通弹窗等满 2 次放行后与新高
	// 优先级同级按序先开,不被无限饿死。
	for _, id := range []string{"h1", "h2", "h3", "h4"} {
		coord.Request(id, ModalHigh, nil)
	}
	coord.Release("first")
	if coord.Active() != "h1" {
		t.Fatalf("高优先级应先行,实际 %q", coord.Active())
	}
	coord.Release("h1")
	coord.Release("h2")
	// normal 已等 2 次(h1/h2 放行),与 h3 同级先申请先开。
	if coord.Active() != "normal" {
		t.Fatalf("普通弹窗等满应先于后续高优先级,实际 %q",
			coord.Active())
	}
}

func TestToastActionLongerTTL(t *testing.T) {
	tt := NewTester(Root{
		Frame: func(c *Context) {},
		Build: func(c *Context) { ui.Text("x") },
	}, 400, 300)
	tt.Frame()
	c := tt.Context()
	ShowToast(c, ToastProps{Title: "普通提示", Type: ToastInfo})
	ShowToast(c, ToastProps{
		Title: "对话已删除", Type: ToastInfo,
		Action: "撤销", OnAction: func() {},
	})
	// 普通提示 6 秒过期,带撤销的仍在。
	tt.Advance(toastTTL + time.Second)
	tt.Frame()
	items := c.Toasts()
	if len(items) != 1 || items[0].Action != "撤销" {
		t.Fatalf("6 秒后应只剩带动作提示,实际 %+v", items)
	}
	// 30 秒后带动作提示也过期,不常驻。
	tt.Advance(toastActionTTL)
	tt.Frame()
	if got := len(c.Toasts()); got != 0 {
		t.Fatalf("动作提示到期应移除,剩 %d 条", got)
	}
}
