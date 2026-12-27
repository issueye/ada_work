package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

// 指令面板：附件旁「+」点开单层浮层，首个指令「摘要（压缩当前会话）」；
// 键盘上下/回车/Esc 可达，窄窗不挤叠；执行在当前会话压缩，不新开旁聊，
// 生成中卡明示替换/保留口径，完成后可查看原文与撤销。
func TestCommandPanelUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	msgs := []*app.Message{}
	for i, text := range []string{"较早问题一", "较早回答一", "较早问题二", "较早回答二",
		"最近问题一", "最近回答一", "最近问题二", "最近回答二"} {
		role := app.RoleUser
		if i%2 == 1 {
			role = app.RoleAssistant
		}
		msgs = append(msgs, &app.Message{ID: -2 - i, Role: role, Text: text, At: now})
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2", State: app.BotRunning}},
		ActiveID: -1,
		Engine:   &contextEngine{},
		Sessions: []*app.Session{{
			ID: -1, BotID: 1, Title: "分析 ada_kaki", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now, Messages: msgs,
		}},
	}
	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"cmd-panel-wide.png", 1280, 860}, {"cmd-panel-narrow.png", 700, 860}} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		if err := tt.Click("指令"); err != nil {
			t.Fatalf("%s 点 +: %v", tc.name, err)
		}
		tt.Frame()
		if !u.cmdPanelUp {
			t.Fatalf("%s 面板应打开", tc.name)
		}
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"指令", "摘要（压缩当前会话）", "把较早历史压缩成摘要，保留最近消息与 plan", "Enter 执行"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 面板应显示 %q，实际：%q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
		// Esc 关闭。
		tt.Key(0, mui.KeyEscape)
		tt.Frame()
		if u.cmdPanelUp {
			t.Fatalf("%s Esc 应关闭面板", tc.name)
		}
	}

	// 键盘：打开后上下不越界，回车执行摘要——当前会话压缩，不切旁聊。
	tt := mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	if err := tt.Click("指令"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, mui.KeyDown)
	tt.Frame()
	tt.Key(0, mui.KeyUp)
	tt.Frame()
	if u.cmdSel != 0 {
		t.Fatalf("单指令上下不应越界，sel=%d", u.cmdSel)
	}
	tt.Key(0, mui.KeyEnter)
	tt.Frame()
	if u.cmdPanelUp {
		t.Fatal("回车执行后面板应关闭")
	}
	if a.ActiveID != -1 || len(a.Sessions) != 1 {
		t.Fatalf("压缩应在当前会话，不新开旁聊：active=%d sessions=%d", a.ActiveID, len(a.Sessions))
	}
	s := a.Current()
	if len(s.Messages) != 9 || s.Messages[0].Text != "较早问题一" {
		t.Fatalf("生成中原文应不动：msgs=%d", len(s.Messages))
	}
	card := s.Messages[len(s.Messages)-1]
	if card.Compact == nil || card.Compact.State != app.CompactRunning {
		t.Fatalf("末尾应是生成中的摘要卡：%+v", card.Compact)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "生成中") || !strings.Contains(texts, "生成成功前原文不动") {
		t.Fatalf("生成中卡应明示口径，实际：%q", texts)
	}
	uiShot(t, tt, "cmd-compact-running.png")

	// 生成完成：摘要+最近 4 条，卡上可查看原文/撤销。
	a.BotTurnDone(1, card.ID, "目标与进展的摘要正文。")
	tt.Frame()
	if len(s.Messages) != 5 || s.Messages[0] != card || s.Messages[1].Text != "最近问题一" {
		t.Fatalf("压缩后应为摘要+最近 4 条：msgs=%d", len(s.Messages))
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已压缩", "摘要正文", "查看原文（4 条）", "撤销压缩"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("完成卡应显示 %q，实际：%q", want, texts)
		}
	}
	tt.Frame()
	uiShot(t, tt, "cmd-compact-done.png")
	if err := tt.Click("查看原文（4 条）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "较早问题一") || !strings.Contains(texts, "收起原文") {
		t.Fatalf("展开应看到被压缩原文，实际：%q", texts)
	}
	if err := tt.Click("撤销压缩"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(s.Messages) != 8 || s.Messages[0].Text != "较早问题一" {
		t.Fatalf("撤销应恢复 8 条原文：msgs=%d", len(s.Messages))
	}
}

// 插件指令(批 2):command 槽位声明的指令与内置摘要同面板出现
// (带来源插件说明),键盘上下选中、回车回调插件;宽窄窗截图。
func TestCommandPanelPluginCommand(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2", State: app.BotRunning}},
		ActiveID: -1,
		Engine:   &contextEngine{},
		Sessions: []*app.Session{{
			ID: -1, BotID: 1, Title: "分析 ada_kaki", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{{ID: -2, Role: app.RoleUser, Text: "问题", At: now}},
		}},
	}
	dir := filepath.Join(t.TempDir(), "cmd-demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "cmd-demo", "name": "指令示例", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 1, "dir": ".", "entry": "CmdEntry", "components": ["CmdEntry"],
         "slots": [{"slot": "command", "component": "CmdEntry", "title": "示例指令",
                    "description": "把一条标记写进当前会话"}],
         "capabilities": ["host.chat.append"]}
}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	tsx := "export default {\n  name: 'CmdEntry',\n  setup(props, ctx) {\n" +
		"    ctx.on('command', function (payload) {\n" +
		"      ctx.api.call('host', 'chat.append', '插件指令已执行:' + payload.component)\n" +
		"    })\n    return { theme: ctx.theme() }\n  },\n}\n" +
		"export const template = (<Text>指令占位</Text>)\n"
	if err := os.WriteFile(filepath.Join(dir, "CmdEntry.tsx"), []byte(tsx), 0o644); err != nil {
		t.Fatal(err)
	}
	host, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	host.Start()
	t.Cleanup(host.Stop)
	if _, err := host.LoadDir(dir); err != nil {
		t.Fatalf("装载指令插件: %v", err)
	}
	u := New(a)
	u.SetPlugins(host)

	for _, tc := range []struct {
		name string
		w, h int
	}{{"cmd-panel-plugin-wide.png", 1280, 860}, {"cmd-panel-plugin-narrow.png", 700, 860}} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		if err := tt.Click("指令"); err != nil {
			t.Fatalf("%s 点 +: %v", tc.name, err)
		}
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"摘要（压缩当前会话）", "示例指令", "把一条标记写进当前会话 · 插件 cmd-demo"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 面板应显示 %q，实际：%q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
		tt.Key(0, mui.KeyEscape)
		tt.Frame()
		if u.cmdPanelUp {
			t.Fatalf("%s Esc 应关闭面板", tc.name)
		}
	}

	// 键盘:下移选中插件指令,回车回调插件,结果写回当前会话。
	tt := mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	if err := tt.Click("指令"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, mui.KeyDown)
	tt.Frame()
	if u.cmdSel != 1 {
		t.Fatalf("下移应选中插件指令 sel=%d", u.cmdSel)
	}
	tt.Key(0, mui.KeyEnter)
	tt.Frame()
	if u.cmdPanelUp {
		t.Fatal("回车执行后面板应关闭")
	}
	deadline := time.Now().Add(5 * time.Second)
	found := false
	for time.Now().Before(deadline) && !found {
		for _, m := range a.Sessions[0].Messages {
			if m != nil && strings.Contains(m.Text, "插件指令已执行:CmdEntry") {
				found = true
			}
		}
		if !found {
			time.Sleep(20 * time.Millisecond)
			tt.Frame()
		}
	}
	if !found {
		t.Fatalf("插件指令回调应写回会话: %+v", a.Sessions[0].Messages)
	}
}
