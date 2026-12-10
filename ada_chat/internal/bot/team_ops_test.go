package bot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestACPTeamInfoAndMemory(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	sess := a.OpenTeamChat(tm.ID)
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{"s1": {BotID: 1, SessionID: sess.ID}}}

	params, _ := json.Marshal(map[string]string{"sessionId": "s1"})
	raw, err := s.acpTeamInfo(r, params)
	if err != nil {
		t.Fatalf("team/info 失败: %v", err)
	}
	info, ok := raw.(app.TeamOpsInfo)
	if !ok || info.Name != "前端组" || info.LeaderID != 1 || len(info.Members) != 2 ||
		info.Self.BotID != 1 || info.Workspace != tm.Workspace {
		t.Fatalf("team/info 结果不符: %#v", raw)
	}

	addParams, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "text": "登录页错误码统一用 4xxx", "tags": []string{"决策"}, "pinned": true,
	})
	raw, err = s.acpTeamMemoryAdd(r, addParams)
	if err != nil {
		t.Fatalf("team/memory/add 失败: %v", err)
	}
	rec, ok := raw.(*app.TeamMemoryRecord)
	if !ok || rec.ID == "" || rec.BotID != 1 || rec.Text == "" {
		t.Fatalf("memory add 结果不符: %#v", raw)
	}

	listParams, _ := json.Marshal(map[string]any{"sessionId": "s1", "query": "4xxx", "limit": 5})
	raw, err = s.acpTeamMemoryList(r, listParams, true)
	if err != nil {
		t.Fatalf("team/memory/search 失败: %v", err)
	}
	list, ok := raw.(app.TeamMemoryInfo)
	if !ok || len(list.Records) != 1 || list.Records[0].ID != rec.ID {
		t.Fatalf("memory search 结果不符: %#v", raw)
	}

	forgetParams, _ := json.Marshal(map[string]any{"sessionId": "s1", "id": rec.ID})
	if _, err := s.acpTeamMemoryForget(r, forgetParams); err != nil {
		t.Fatalf("memory forget 失败: %v", err)
	}
	if info, _ := a.TeamMemoryList(tm.ID, "", 10); info.Count != 0 {
		t.Fatalf("删除后应清空: %+v", info)
	}

	// 非成员不能通过 team/info 拿到项目组。
	other := &app.Bot{ID: 3, Name: "小C", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, other)
	r2 := &instance{acpBindings: map[string]acpBinding{"s2": {BotID: 3, SessionID: 1}}}
	raw, err = s.acpTeamInfo(r2, mustJSON(t, map[string]string{"sessionId": "s2"}))
	if err == nil {
		t.Fatalf("非成员应报错: %#v", raw)
	}
}

// TestACPTeamCreate 守住 team/create 三件事:
// 会话绑定自动决定 leader、新目录可自动创建、已在组里的机器人不能被再建一次。
func TestACPTeamCreate(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
	}}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{"s1": {BotID: 1, SessionID: 1}}}

	// 目标目录不存在 + createWorkspace:应把目录建出来再建组。
	newDir := filepath.Join(t.TempDir(), "ada_kaki")
	raw, err := s.acpTeamCreate(r, mustJSON(t, map[string]any{
		"sessionId": "s1", "name": "mcp项目组", "workspace": newDir, "createWorkspace": true,
	}))
	if err != nil {
		t.Fatalf("team/create 失败: %v", err)
	}
	info, ok := raw.(app.TeamOpsInfo)
	if !ok || info.Name != "mcp项目组" || info.LeaderID != 1 || info.Workspace != newDir {
		t.Fatalf("team/create 结果不符: %#v", raw)
	}
	if info.Self.BotID != 1 || info.Self.Role != "leader" {
		t.Fatalf("创建者应成为 leader: %+v", info.Self)
	}
	if _, statErr := os.Stat(newDir); statErr != nil {
		t.Fatalf("createWorkspace 应建出目录: %v", statErr)
	}

	// 同一个机器人不能再建第二个组(会破坏「基准工作区」的唯一性)。
	if _, err := s.acpTeamCreate(r, mustJSON(t, map[string]any{
		"sessionId": "s1", "name": "第二个组", "workspace": newDir,
	})); err == nil || !strings.Contains(err.Error(), "已在项目组") {
		t.Fatalf("已在组里应报错: %v", err)
	}

	// 目录不存在且没传 createWorkspace:报错并给出提示,而不是静默失败。
	other := &app.Bot{ID: 2, Name: "小B", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, other)
	r2 := &instance{acpBindings: map[string]acpBinding{"s2": {BotID: 2, SessionID: 2}}}
	if _, err := s.acpTeamCreate(r2, mustJSON(t, map[string]any{
		"sessionId": "s2", "name": "临时组", "workspace": filepath.Join(t.TempDir(), "nope"),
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

func TestACPTeamMemoryRequiresBinding(t *testing.T) {
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A"}}}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{}}
	if _, err := s.acpTeamInfo(r, mustJSON(t, map[string]string{"sessionId": "s1"})); err == nil ||
		!strings.Contains(err.Error(), "没有绑定") {
		t.Fatalf("未绑定会话应报错: %v", err)
	}
}
