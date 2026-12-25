package bot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestRPCBotTaskInfo 守住 bot.task.info:leader 看自己编排快照;
// 不在任何名单的机器人报错,不猜。
func TestRPCBotTaskInfo(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.OpenLeaderChat(tm.LeaderID)
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, SessionID: a.Current().ID}}}

	raw, err := s.rpcBotTaskInfo(r, mustJSON(t, map[string]string{"sessionId": "s1"}))
	if err != nil {
		t.Fatalf("bot.task.info 失败: %v", err)
	}
	info, ok := raw.(app.BotTaskInfo)
	if !ok || info.Name != "小A" || info.LeaderID != 1 || len(info.Members) != 2 ||
		info.Self.BotID != 1 || info.Workspace != tm.Workspace {
		t.Fatalf("bot.task.info 结果不符: %#v", raw)
	}

	// 成员(只在一个名单)看得到同一份快照。
	rMember := &instance{rpcBindings: map[string]rpcBinding{"s2": {BotID: 2, SessionID: 1}}}
	raw, err = s.rpcBotTaskInfo(rMember, mustJSON(t, map[string]string{"sessionId": "s2"}))
	if err != nil {
		t.Fatalf("成员 bot.task.info 失败: %v", err)
	}
	if info, ok := raw.(app.BotTaskInfo); !ok || info.LeaderID != 1 || info.Self.BotID != 2 {
		t.Fatalf("成员看到的快照不符: %#v", raw)
	}

	// 不在任何名单不能拿到编排。
	other := &app.Bot{ID: 3, Name: "小C", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, other)
	r2 := &instance{rpcBindings: map[string]rpcBinding{"s3": {BotID: 3, SessionID: 1}}}
	raw, err = s.rpcBotTaskInfo(r2, mustJSON(t, map[string]string{"sessionId": "s3"}))
	if err == nil {
		t.Fatalf("名单外应报错: %#v", raw)
	}
}

// TestRPCBotTaskCreate 守住 bot.task.create:会话绑定决定 leader、
// 新目录可自动创建、重复调用是更新而不是报错。
func TestRPCBotTaskCreate(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
	}}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, SessionID: 1}}}

	newDir := filepath.Join(t.TempDir(), "ada_kaki")
	raw, err := s.rpcBotTaskCreate(r, mustJSON(t, map[string]any{
		"sessionId": "s1", "workspace": newDir, "createWorkspace": true,
	}))
	if err != nil {
		t.Fatalf("bot.task.create 失败: %v", err)
	}
	info, ok := raw.(app.BotTaskInfo)
	if !ok || info.LeaderID != 1 || info.Workspace != newDir {
		t.Fatalf("bot.task.create 结果不符: %#v", raw)
	}
	if info.Self.BotID != 1 || info.Self.Role != "leader" {
		t.Fatalf("创建者应成为 leader: %+v", info.Self)
	}
	if _, statErr := os.Stat(newDir); statErr != nil {
		t.Fatalf("createWorkspace 应建出目录: %v", statErr)
	}

	// 再次调用是更新基准,不报错、不产生第二份编排。
	raw, err = s.rpcBotTaskCreate(r, mustJSON(t, map[string]any{
		"sessionId": "s1", "workspace": newDir, "isolation": "shared",
	}))
	if err != nil {
		t.Fatalf("重复 create 应更新: %v", err)
	}
	if info, ok := raw.(app.BotTaskInfo); !ok || info.Isolation != app.IsolationShared {
		t.Fatalf("更新隔离模式应生效: %#v", raw)
	}

	// 目录不存在且没传 createWorkspace:报错并给出提示。
	other := &app.Bot{ID: 2, Name: "小B", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, other)
	r2 := &instance{rpcBindings: map[string]rpcBinding{"s2": {BotID: 2, SessionID: 2}}}
	if _, err := s.rpcBotTaskCreate(r2, mustJSON(t, map[string]any{
		"sessionId": "s2", "workspace": filepath.Join(t.TempDir(), "nope"),
	})); err == nil || !strings.Contains(err.Error(), "createWorkspace") {
		t.Fatalf("目录不存在时应提示 createWorkspace: %v", err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRPCBotTaskInfoRequiresBinding(t *testing.T) {
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A"}}}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{}}
	if _, err := s.rpcBotTaskInfo(r, mustJSON(t, map[string]string{"sessionId": "s1"})); err == nil ||
		!strings.Contains(err.Error(), "没有绑定") {
		t.Fatalf("未绑定会话应报错: %v", err)
	}
}
