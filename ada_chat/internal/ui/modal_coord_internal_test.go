package ui

// UI v2 批3 S1-3 集成守卫:宿主弹窗同开只显一个、排队不
// 丢、当前关闭后依次打开;审批异步置位不叠第二层且排队
// 优先于普通弹窗;插件门申请与宿主弹窗同一队列。

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
)

func TestModalPushSingleOpenQueue(t *testing.T) {
	u := &UI{}
	editorUp, renameUp, approvalUp := true, true, false
	tt := hostui.NewTester(hostui.Root{
		Frame: func(c *hostui.Context) {
			u.modalPush(c, "provider-editor", &editorUp,
				modalSpec{Title: "编辑供应商", Width: 440, NoFooter: true},
				func() { ui.Text("editor-body") }, nil,
				func() { editorUp = false })
			u.modalPush(c, "rename", &renameUp,
				modalSpec{Title: "重命名对话", Width: 440, NoFooter: true},
				func() { ui.Text("rename-body") }, nil,
				func() { renameUp = false })
			u.modalPush(c, "approval", &approvalUp,
				modalSpec{Title: "需要审批", Width: 440, NoFooter: true},
				func() { ui.Text("approval-body") }, nil,
				func() { approvalUp = false })
		},
		Build: func(c *hostui.Context) {
			u.modalMount("provider-editor")
			u.modalMount("rename")
			u.modalMount("approval")
		},
	}, 800, 600)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("editor-body") || tt.HasText("rename-body") {
		t.Fatalf("同开只应显第一个,rename 排队: %q", tt.Texts())
	}
	// 审批异步到达:不叠第二层,排队且优先于 rename。
	approvalUp = true
	tt.Context().Invalidate()
	tt.Frame()
	tt.Frame()
	if tt.HasText("approval-body") || !tt.HasText("editor-body") {
		t.Fatalf("审批不应叠加: %q", tt.Texts())
	}
	// 关当前:审批先于 rename 打开,rename 不丢随后打开。
	editorUp = false
	tt.Context().Invalidate()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("approval-body") || tt.HasText("rename-body") {
		t.Fatalf("关当前后审批应优先打开: %q", tt.Texts())
	}
	approvalUp = false
	tt.Context().Invalidate()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("rename-body") {
		t.Fatalf("rename 排队不丢应随后打开: %q", tt.Texts())
	}
	renameUp = false
	tt.Context().Invalidate()
	tt.Frame()
	if got := u.modalCoord().Active(); got != "" {
		t.Fatalf("全部关闭后协调器应空,实际 %q", got)
	}
}

func TestPluginModalGateSharesQueue(t *testing.T) {
	u := &UI{}
	editorUp := true
	tt := hostui.NewTester(hostui.Root{
		Frame: func(c *hostui.Context) {
			u.modalPush(c, "provider-editor", &editorUp,
				modalSpec{Title: "编辑供应商", Width: 440, NoFooter: true},
				func() { ui.Text("editor-body") }, nil,
				func() { editorUp = false })
		},
		Build: func(c *hostui.Context) {
			u.modalMount("provider-editor")
		},
	}, 800, 600)
	tt.Frame()
	tt.Frame()
	granted := false
	_, release := u.pluginModalGate(1, func() { granted = true })
	if granted {
		t.Fatal("宿主弹窗开着时插件弹窗应排队")
	}
	editorUp = false
	tt.Context().Invalidate()
	tt.Frame()
	if !granted {
		t.Fatal("宿主弹窗关闭后插件弹窗应放行")
	}
	release()
	if got := u.modalCoord().Active(); got != "" {
		t.Fatalf("插件释放后协调器应空,实际 %q", got)
	}
}

// 焦点环统一守卫(UI v2 批3):宿主自绘按钮一律过
// rkit.FocusRing(环收内缘不被裁剪),新增裸 ButtonBase
// 在此拦截。
func TestHostButtonsUseFocusRing(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") ||
			strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		for i := 0; ; {
			j := strings.Index(src[i:], "ui.ButtonBase()")
			if j < 0 {
				break
			}
			at := i + j
			if !strings.HasSuffix(src[:at], "FocusRing(") {
				t.Errorf("%s:%d 裸 ButtonBase 未过 rkit.FocusRing",
					name, strings.Count(src[:at], "\n")+1)
			}
			i = at + len("ui.ButtonBase()")
		}
	}
}
