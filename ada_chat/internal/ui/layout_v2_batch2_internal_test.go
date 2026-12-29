package ui

// UI v2 批2(布局/信息架构)守卫:会话弹窗几何;浮卡默认
// 收缩条;看板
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

func TestPanelGeometryModal(t *testing.T) {
	// 会话弹窗几何:宽窗 880×760 定宽,窄窗 ≤760 全屏化。
	if w, h, narrow := panelGeometry(1600, 900); w != 880 || h != 760 || narrow {
		t.Fatalf("宽窗弹窗应 880x760: %v %v %v", w, h, narrow)
	}
	if w, h, narrow := panelGeometry(700, 900); w != 700 || h != 900 || !narrow {
		t.Fatalf("窄窗弹窗应全屏: %v %v %v", w, h, narrow)
	}
	if w, _, _ := panelGeometry(900, 900); w != 844 {
		t.Fatalf("中窗弹窗应留边距 844,实际 %v", w)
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
	// 分段不占行:看板入口不在 header 行上,任务入口仍在。
	if _, ok := tt.Find("看板"); ok {
		t.Fatalf("窄窗看板应收进溢出菜单: %v", tt.Texts())
	}
	if _, ok := tt.Find("任务"); !ok {
		t.Fatalf("窄窗任务入口应保留: %v", tt.Texts())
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
