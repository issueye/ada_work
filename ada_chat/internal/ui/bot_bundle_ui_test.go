package ui_test

// 机器人右键菜单里的导出入口。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

func TestBotMenuHasBundleExport(t *testing.T) {
	a := botApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	menuFrame(t, tt, "小助手")
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("导出机器人…"); !ok {
		t.Fatalf("机器人菜单应有导出入口: %v", tt.Texts())
	}
}
