package ui

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// 侧栏按主会话/旁聊分组,标题栏标识旁聊;宽窄不挤叠。
func TestMainSideSidebarUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 2,
		Sessions: []*app.Session{
			{ID: 1, BotID: 1, Title: "ftp 改 sftp 主线", Kind: app.SessionKindMain, Updated: now},
			{ID: 2, BotID: 1, Title: "问个小问题", Kind: app.SessionKindSide, Updated: now},
			{ID: 3, BotID: 1, Title: "试个想法", Kind: app.SessionKindSide, Updated: now.Add(-time.Hour)},
		},
	}
	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"main-side-wide.png", 1280, 860}, {"main-side-narrow.png", 700, 860}} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		if _, ok := tt.Find("展开会话"); ok {
			if err := tt.Click("展开会话"); err != nil {
				t.Fatalf("展开机器人会话失败: %v", err)
			}
		}
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"主会话", "旁聊", "ftp 改 sftp 主线", "问个小问题", "试个想法"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
	}
}
