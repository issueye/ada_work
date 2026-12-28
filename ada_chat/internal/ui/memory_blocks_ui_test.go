package ui

// 记忆块区（批 D）：记忆页顶部四块 persona/user/project/task 的
// 容量/审计展示、条目添加/编辑/删除页内展开；宽窄截图。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestMemoryBlocksUI(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "甲", Workspace: t.TempDir(), Icon: "bot", Color: "#62626a"}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: time.Now()}},
	}
	if err := a.WriteBotSoul(1, "# 甲的灵魂\n- 直接、可靠"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(1, app.BlockUser, "用户偏好简体中文沟通", "回顾", 5, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(1, app.BlockProject, "插件系统优先，内核不耦合业务", "机器人", 4, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AppendMemoryBlock(1, app.BlockTask, "当前任务：记忆分层；工作台 data/tasks/session-10", "宿主", 4, "current-task"); err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openMemoryPage()

	for _, tc := range []struct {
		name string
		w, h int
	}{{"memory-blocks-wide.png", 1280, 900}, {"memory-blocks-narrow.png", 700, 900}} {
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{
			"记忆块", "人格 persona", "用户 user", "项目 project", "任务 task",
			"用户偏好简体中文沟通", "插件系统优先", "当前任务：记忆分层",
			"来源 回顾", "来源 机器人", "来源 宿主", "重要度 5",
			"/2000 字", "/3000 字", "保存人格", "添加条目", "统一记忆（可检索）",
		} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 记忆块区应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
	}

	// 添加条目：点开行内输入，保存后落盘并刷新展示。
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	if err := tt.Click("添加条目"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	u.memAddText = "用户时区 Asia/Shanghai"
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("用户时区 Asia/Shanghai") {
		t.Fatalf("添加后应展示新条目: %v", tt.Texts())
	}
	blocks, err := a.MemoryBlocks(1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range blocks {
		for _, e := range b.Entries {
			if e.Text == "用户时区 Asia/Shanghai" && e.Source == "用户" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("添加的条目应落盘且来源记用户")
	}
}
