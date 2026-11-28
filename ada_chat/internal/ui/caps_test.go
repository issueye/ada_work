package ui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// capsWorkspace 造一个带两个技能的工作区。
func capsWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	for _, s := range []struct{ id, name, desc string }{
		{"github-trending", "GitHub Trending", "抓取趋势榜并生成中文报告"},
		{"weather", "天气查询", "按城市查询天气"},
	} {
		dir := filepath.Join(ws, "skills", s.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		head := "---\nname: " + s.name + "\ndescription: " + s.desc + "\n---\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(head), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

// TestCapsPanelShowsCountsAndLists 守住右上角悬浮能力面板:工具/插件来自 agent
// 报告的能力清单,技能来自工作区扫描;每个类目可以展开名字列表,面板可以收缩成
// 一条窄条再点开。
func TestCapsPanelShowsCountsAndLists(t *testing.T) {
	a := baseApp(t)
	ws := capsWorkspace(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", Workspace: ws, State: app.BotRunning,
		Caps: &app.Capabilities{
			Tools:   []string{"read_file", "shell_exec", "skill_list"},
			Plugins: []string{"fs-local", "text-helper", "skill-helper", "agent-control"},
		},
	}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	for _, want := range []string{"能力", "工具", "技能", "插件", "3", "4", "2"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("能力面板缺少 %q", want)
		}
	}
	// 名字列表默认收起:技能名还看不到。
	if tt.HasText("GitHub Trending") {
		t.Fatal("列表默认应收起")
	}
	shot(t, tt, "caps-panel.png")

	// 展开「技能」:能看到工作区里的两个技能。
	if err := tt.Click("技能"); err != nil {
		t.Fatalf("点技能类目失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"GitHub Trending", "天气查询"} {
		if !tt.HasText(want) {
			t.Fatalf("展开技能后缺少 %q", want)
		}
	}
	shot(t, tt, "caps-panel-skills.png")

	// 收缩成窄条:数字仍在,标题行与刷新按钮消失。
	if err := tt.Click("收起面板"); err != nil {
		t.Fatalf("点收起失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"工具 3", "技能 2", "插件 4"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("收缩条缺少 %q", want)
		}
	}
	if _, ok := tt.Find("重新扫描技能"); ok {
		t.Fatal("收缩后不应再有刷新按钮")
	}
	shot(t, tt, "caps-panel-collapsed.png")

	// 点窄条恢复完整面板。
	if err := tt.Click("能力"); err != nil {
		t.Fatalf("点收缩条失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("收起面板"); !ok {
		t.Fatal("点窄条后应恢复面板")
	}
}

// TestCapsPanelUnknownWithoutAgent 守住「对端没报告能力」的显示:没有 Caps 时
// 工具与插件显示「—」,不假装 0;技能仍然可以统计(它是工作区数据)。
func TestCapsPanelUnknownWithoutAgent(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: capsWorkspace(t), State: app.BotStopped}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	if _, ok := tt.Find("—"); !ok {
		t.Fatal("没有能力清单时工具/插件应显示「—」")
	}
	if _, ok := tt.Find("2"); !ok {
		t.Fatal("技能来自工作区,离线时也应统计")
	}
}
