package ui

// UI v2 批2(布局/信息架构)守卫:抽屉钳制保对话列 360 且
// <1240 覆盖、钳制不覆盖记住宽;浮卡默认收缩条;看板
// chips 更多/行级项目键/运行标记;设置断点非死代码;
// 窄窗 header 次要入口收进溢出菜单。

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestInspectorDrawerClampKeepsConversation(t *testing.T) {
	u := &UI{sidebarOpen: true, sidebarWidth: 240,
		inspectorDrawerW: 720}
	for _, tc := range []struct {
		winW, want float32
		overlay    bool
	}{
		{1440, 720, false}, // 宽窗记住宽全显
		{1240, 640, false}, // 入流下限:1240-240-360
		{1239, 639, true},  // <1240 覆盖
		{1100, 500, true},
		{1000, 400, true},
		{900, 300, true}, // 900 恰宽侧栏 240:900-240-360
		{899, 483, true}, // <900 图标轨 56:899-56-360
		{700, 284, true},
		{640, 224, true}, // 最小窗保底优先
	} {
		if got := u.inspectorDrawerEffectiveW(tc.winW); got != tc.want {
			t.Fatalf("winW=%v 显示宽应 %v,实际 %v", tc.winW, tc.want, got)
		}
		if got := inspectorOverlay(tc.winW); got != tc.overlay {
			t.Fatalf("winW=%v overlay 应 %v,实际 %v", tc.winW, tc.overlay, got)
		}
		// 对话列保底:侧栏+抽屉+360 不超窗宽(最小窗公式
		// 恰好相等)。
		if u.sidebarEffectiveW(tc.winW)+tc.want+conversationMinWidth > tc.winW {
			t.Fatalf("winW=%v 对话列未保底 360", tc.winW)
		}
	}
	// 钳制只影响显示:记住宽不被写回,窗口变宽恢复。
	if u.inspectorDrawerW != 720 {
		t.Fatalf("记住宽被钳制覆盖: %v", u.inspectorDrawerW)
	}
	if got := u.inspectorDrawerEffectiveW(1440); got != 720 {
		t.Fatalf("变宽应恢复记住宽 720,实际 %v", got)
	}
	// 侧栏关/宽侧栏都按实际占宽钳制。
	u.sidebarOpen = false
	if got := u.inspectorDrawerEffectiveW(1000); got != 640 {
		t.Fatalf("侧栏关时 1000 窗应 640,实际 %v", got)
	}
	u.sidebarOpen, u.sidebarWidth = true, 360
	if got := u.inspectorDrawerEffectiveW(1240); got != 520 {
		t.Fatalf("侧栏 360 时 1240 窗应 520,实际 %v", got)
	}
}

func TestFloatCardDefaultCollapsed(t *testing.T) {
	if !taskCardCollapsed(nil) {
		t.Fatal("未设置应默认收缩")
	}
	expanded, collapsed := false, true
	if taskCardCollapsed(&expanded) {
		t.Fatal("显式展开应记住")
	}
	if !taskCardCollapsed(&collapsed) {
		t.Fatal("显式收缩应记住")
	}
}

func TestSettingsBreakpointReachable(t *testing.T) {
	// 窗口最小宽 640,断点必须高于它分类选择器才不是死
	// 代码;取窄窗设计宽 760。
	if settingsWideWidth != 760 || settingsWideWidth <= 640 {
		t.Fatalf("设置断点应 760 且 > 最小窗 640,实际 %v",
			settingsWideWidth)
	}
}

func TestBoardChipsMoreAndRunning(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "程序员", Workspace: t.TempDir()},
	}}
	for i := 1; i <= 7; i++ {
		sess := &app.Session{
			ID: i, BotID: 1, Title: "会话" + strconv.Itoa(i),
			Updated: now.Add(-time.Duration(i) * time.Minute),
		}
		if i == 1 {
			sess.Messages = []*app.Message{
				{ID: 1, Role: app.RoleAssistant, Streaming: true, At: now},
			}
		}
		a.Sessions = append(a.Sessions, sess)
	}
	u := New(a)
	snap := u.boardSnapshotOf(now, a.Bots[0], false)
	if !snap.Running {
		t.Fatal("有会话运行中应标记 Running 排 1 秒刷新")
	}
	// 全部 + 前 4 + 更多 3 个,不静默截断。
	if len(snap.Chips) != 6 ||
		snap.Chips[len(snap.Chips)-1].Label != "更多 3 个" {
		t.Fatalf("chips 应全部+4+更多: %+v", snap.Chips)
	}
	u.boardChipsExpanded = true
	snap = u.boardSnapshotOf(now, a.Bots[0], false)
	if len(snap.Chips) != 9 ||
		snap.Chips[len(snap.Chips)-1].Label != "收起" {
		t.Fatalf("展开后应全部+7+收起: %+v", snap.Chips)
	}
	// 选中 4 名外会话自动展开保证选中可见。
	u.boardChipsExpanded = false
	u.boardSelSession = snap.Chips[6].SessionID
	snap = u.boardSnapshotOf(now, a.Bots[0], false)
	found := false
	for _, ch := range snap.Chips {
		if ch.Selected && ch.SessionID == u.boardSelSession {
			found = true
		}
	}
	if !found {
		t.Fatalf("选中会话 chip 应可见: %+v", snap.Chips)
	}
}

func TestBoardBodyItemsRowKeys(t *testing.T) {
	snap := &boardSnapshot{
		Detail: &boardDetail{
			SessionID: 1, Title: "主线", Running: true,
			Sections: []boardPlanSection{
				{Head: "进行中 1", Steps: []boardStep{
					{Key: "1/s1", ID: "s1", Content: "改造",
						Status: "in_progress"},
				}},
			},
			Subagents: []SubagentView{
				{Key: "c1", Description: "评审", Status: SubagentRunning},
			},
		},
		Others: []boardCompact{
			{SessionID: 2, Title: "旁聊"},
			{SessionID: 3, Title: "旁聊2"},
			{SessionID: 4, Title: "旁聊3"},
			{SessionID: 5, Title: "旁聊4"},
			{SessionID: 6, Title: "旁聊5"},
		},
	}
	items := boardBodyItems(snap)
	var keys []string
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	want := "detail:1,head:进行中 1,step:1/s1,head:sub,sub:c1," +
		"head:others,compact:2,compact:3,compact:4,compact:5,more"
	if strings.Join(keys, ",") != want {
		t.Fatalf("行项目键不符:\n实际 %s\n期望 %s",
			strings.Join(keys, ","), want)
	}
	if items[len(items)-1].MoreLabel != "展开其余 1 个会话" {
		t.Fatalf("展开行文案不符: %+v", items[len(items)-1])
	}
	// 同快照两次扁平化键序一致(行级复用前提)。
	again := boardBodyItems(snap)
	if len(again) != len(items) {
		t.Fatal("扁平化不稳定")
	}
	for i := range items {
		if again[i].Key != items[i].Key || again[i].Kind != items[i].Kind {
			t.Fatalf("行 %d 键不稳定: %+v vs %+v", i, again[i], items[i])
		}
	}
}

func TestHeaderNarrowOverflowMenu(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	u := New(a)
	tt := hostui.NewTester(u.Root(), 700, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if head := u.chatHeaderRetained.snap(); head == nil || !head.Narrow {
		t.Fatalf("700 窗 header 应窄窗形态: %+v", head)
	}
	// 分段不占行:看板入口不在 header 行上,检查器仍在。
	if _, ok := tt.Find("看板"); ok {
		t.Fatalf("窄窗看板应收进溢出菜单: %v", tt.Texts())
	}
	if _, ok := tt.Find("检查器"); !ok {
		t.Fatalf("窄窗检查器开关应保留: %v", tt.Texts())
	}
	if err := tt.Click("对话操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("看板"); !ok {
		t.Fatalf("溢出菜单应含看板入口: %v", tt.Texts())
	}
	if err := tt.Click("看板"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !u.boardPage {
		t.Fatal("溢出菜单看板应进看板页")
	}
}
