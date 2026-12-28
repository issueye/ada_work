package ui

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 宽侧栏按主会话/旁聊分组,标题栏标识旁聊;窄窗收成图标轨,
// 会话标题不进轨,主区不挤叠。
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
		name   string
		w, h   int
		narrow bool
	}{{"main-side-wide.png", 1280, 860, false}, {"main-side-narrow.png", 700, 860, true}} {
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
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
		if tc.narrow {
			// 图标轨:机器人入口在,完整侧栏的分组与会话标题不在;
			// 标题栏仍标识当前旁聊。
			if _, ok := tt.Access("程序员"); !ok {
				t.Fatalf("%s 图标轨应有机器人入口,实际: %q", tc.name, texts)
			}
			for _, gone := range []string{"主会话", "ftp 改 sftp 主线", "试个想法"} {
				for _, s := range tt.Texts() {
					if s == gone {
						t.Fatalf("%s 窄窗不应显示完整侧栏 %q,实际: %q", tc.name, gone, texts)
					}
				}
			}
			if !strings.Contains(texts, "旁聊") {
				t.Fatalf("%s 标题栏应标识旁聊,实际: %q", tc.name, texts)
			}
		} else {
			for _, want := range []string{"主会话", "旁聊", "ftp 改 sftp 主线", "问个小问题", "试个想法"} {
				if !strings.Contains(texts, want) {
					t.Fatalf("%s 应显示 %q,实际: %q", tc.name, want, texts)
				}
			}
		}
		uiShot(t, tt, tc.name)
	}
}
