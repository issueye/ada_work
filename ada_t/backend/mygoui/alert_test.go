package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

// TestAlertDialogActionAndDismiss 守住 AlertDialog 两端:按钮点击
// 回传 action {index,label} + change {value:false};Esc 关闭回传
// dismiss + change。JS 的 open 是权威值,下发 false 不回传。
func TestAlertDialogActionAndDismiss(t *testing.T) {
	var events []string
	var payloads []any
	fire := func(_ string, hid string, payload any) {
		events = append(events, hid)
		payloads = append(payloads, payload)
	}
	tree := &widget.Node{
		ID: "ad", Tag: "AlertDialog", Model: "state.ad",
		Props:  map[string]any{"open": true, "title": "删除?", "message": "不可恢复", "buttons": "取消,删除"},
		Events: map[string]string{"action": "act", "dismiss": "dis", "change": "chg"},
	}
	tt, r := mountTree(t, tree, 600, 400, fire)
	if !tt.HasText("删除?") || !tt.HasText("不可恢复") {
		t.Fatalf("AlertDialog 未画出: %v", tt.Texts())
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(events) != 2 || events[0] != "act" || events[1] != "chg" {
		t.Fatalf("按钮事件 = %v", events)
	}
	if m, ok := payloads[0].(map[string]any); !ok || m["index"] != float64(1) || m["label"] != "删除" {
		t.Fatalf("action payload = %#v", payloads[0])
	}
	if tt.HasText("删除?") {
		t.Fatal("点击后应关闭")
	}

	// JS 重新打开后 Esc 关闭:dismiss + change。
	tree.Props["open"] = false
	updateTree(r, tt, tree)
	if len(events) != 2 {
		t.Fatalf("JS 下发 open=false 不应回传: %v", events)
	}
	tree.Props["open"] = true
	updateTree(r, tt, tree)
	if !tt.HasText("删除?") {
		t.Fatalf("重新打开未画出: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(events) != 4 || events[2] != "dis" || events[3] != "chg" {
		t.Fatalf("Esc 事件 = %v", events)
	}
}
