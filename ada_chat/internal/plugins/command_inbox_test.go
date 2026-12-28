package plugins

// 批 2 回归:command 槽位接线(声明即进指令面板条目、选中回调
// onEvent("plugin.<id>.command"))与 host.inbox.record(里程碑进收件箱、
// 去重、未装载冒充拒绝、非法 kind 明示报错)。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// writeCommandPlugin 写一个带 command 指令的纯 UI 插件:指令被
// 选中时把 component 与会话模式写进当前会话(host.chat.append),
// 测试据此断言回调真的到达插件。
func writeCommandPlugin(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "cmd-demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "cmd-demo", "name": "指令示例", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 2, "dir": ".", "entry": "CmdEntry", "components": ["CmdEntry"],
         "slots": [{"slot": "command", "component": "CmdEntry", "title": "示例指令",
                    "description": "把一条标记写进当前会话", "order": 5}],
         "capabilities": ["host.chat.append", "host.inbox.record"]}
}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	tsx := `import { host, onEvent } from "mygo/go";
export default function CmdEntry() {
  onEvent("plugin.cmd-demo.command", (payload) => {
    const mode = payload && payload.session ? payload.session.execMode : "";
    host.dispatch("host.chat.append", "指令回调:" + payload.component + ":" + mode);
  });
  return null;
}
`
	if err := os.WriteFile(filepath.Join(dir, "CmdEntry.tsx"), []byte(tsx), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func commandHost(t *testing.T) (*app.App, *Host) {
	t.Helper()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", State: app.BotRunning}},
		ActiveID: 10,
		Sessions: []*app.Session{
			{ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot},
		},
	}
	a.Prefs.HomeRoot = t.TempDir()
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	h.Publish(a)
	return a, h
}

func TestCommandSlotWiredAndInboxRecord(t *testing.T) {
	a, h := commandHost(t)
	dir := writeCommandPlugin(t, t.TempDir())
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载指令插件: %v", err)
	}

	// 指令条目:标题/说明/来源齐全,宿主面板据此统一画。
	entries := h.CommandEntries()
	if len(entries) != 1 || entries[0].PluginID != "cmd-demo" ||
		entries[0].Label != "示例指令" || entries[0].Desc != "把一条标记写进当前会话" {
		t.Fatalf("command 槽位应产出指令条目: %+v", entries)
	}

	// 真实界面每帧画 dialog.layer,command 占位组件随之挂载并注册
	// onEvent;无头测试画一帧模拟(不画则回调无订阅者)。
	page := hostui.NewTester(hostui.Root{Build: func(c *hostui.Context) { h.DrawRetained(SlotDialogLayer) }}, 400, 300)
	defer page.Close()
	page.Frame()

	// 选中回调:插件收到 component 与当前会话模式投影。
	if err := h.ActivateCommand(entries[0]); err != nil {
		t.Fatalf("ActivateCommand: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	found := false
	for time.Now().Before(deadline) && !found {
		for _, m := range a.Sessions[0].Messages {
			if m != nil && strings.Contains(m.Text, "指令回调:CmdEntry:robot") {
				found = true
			}
		}
		if !found {
			page.Frame()
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !found {
		t.Fatalf("插件应收到 command 回调并写回会话: %+v", a.Sessions[0].Messages)
	}

	// 未装载插件的指令触发必须报错,不静默。
	if err := h.ActivateCommand(CommandEntry{PluginID: "nope", Component: "X"}); err == nil {
		t.Fatal("未装载插件 ActivateCommand 应报错")
	}

	// host.inbox.record:进收件箱、命名空间化、去重。
	res, err := h.inboxRecord("cmd-demo", InboxRecordInput{
		PluginID: "cmd-demo", Kind: "export-done", Key: "job-1",
		Title: "导出完成", Detail: "共 3 个文件",
	})
	if err != nil || !res.Recorded || res.Kind != "plugin:cmd-demo/export-done" {
		t.Fatalf("inbox.record 应记录: %+v err=%v", res, err)
	}
	if len(a.Inbox) != 1 || a.Inbox[0].BotID != 1 || a.Inbox[0].SessionID != 10 {
		t.Fatalf("条目应归当前会话机器人: %+v", a.Inbox)
	}
	res, err = h.inboxRecord("cmd-demo", InboxRecordInput{
		PluginID: "cmd-demo", Kind: "export-done", Key: "job-1", Title: "导出完成",
	})
	if err != nil || res.Recorded || len(a.Inbox) != 1 {
		t.Fatalf("同 Key 应去重: %+v inbox=%d err=%v", res, len(a.Inbox), err)
	}
	// 冒充未装载插件、冒充已装载的别的插件、非法 kind:明示拒绝。
	if _, err := h.inboxRecord("ghost", InboxRecordInput{
		PluginID: "ghost", Kind: "done", Title: "冒充",
	}); err == nil {
		t.Fatal("未装载插件报里程碑应拒绝")
	}
	if _, err := h.inboxRecord("cmd-demo", InboxRecordInput{
		PluginID: "bus-panel", Kind: "done", Title: "冒充已装载插件",
	}); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("payload 与 caller 不一致应拒绝: %v", err)
	}
	if _, err := h.inboxRecord("", InboxRecordInput{
		PluginID: "cmd-demo", Kind: "done", Title: "无分发身份",
	}); err == nil {
		t.Fatal("无 caller 身份不应退回自报口径")
	}
	if _, err := h.inboxRecord("cmd-demo", InboxRecordInput{
		PluginID: "cmd-demo", Kind: "plugin:cmd-demo/done", Title: "冒充宿主 kind",
	}); err == nil {
		t.Fatal("带命名空间的 kind 应拒绝(只报本地 kind)")
	}
	if len(a.Inbox) != 1 {
		t.Fatalf("拒绝的里程碑不应落条目: %d", len(a.Inbox))
	}
}
