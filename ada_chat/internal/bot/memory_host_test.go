package bot

// host.memory.* 的身份与所有权:身份只认会话绑定,写入只能落到自己的 bot 作用域。

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
	"ada_chat/internal/memory"
)

// memoryHostFixture 造一个带两个机器人、一份编排与一个本地记忆实现的 Supervisor。
func memoryHostFixture(t *testing.T) (*Supervisor, *app.App) {
	t.Helper()
	dir := t.TempDir()
	restoreState := app.SetStatePath(filepath.Join(dir, "state.json"))
	t.Cleanup(restoreState)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "甲", Workspace: t.TempDir()},
		{ID: 2, Name: "乙", Workspace: t.TempDir()},
	}}
	if _, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}}); err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	a.SetMemoryStore(memory.NewLocal(filepath.Join(dir, "memory.json"), nil))
	s := &Supervisor{app: a, instances: map[string]*instance{
		"w1": {rpcBindings: map[string]rpcBinding{"sess-1": {BotID: 1}, "sess-2": {BotID: 2}}},
	}}
	return s, a
}

func mustMemJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestMemoryHostWriteSearchOwnership 守住:写入落 bot 作用域、同组可读、
// 别组不能改/删、未知会话拒绝。
func TestMemoryHostWriteSearchOwnership(t *testing.T) {
	s, a := memoryHostFixture(t)

	res, err := s.rpcMemoryWrite(mustMemJSON(t, memWriteParams{
		SessionID: "sess-1", Text: "用户偏好中文回答", Tags: []string{"preference"}, Importance: 4,
	}), 0)
	if err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	rec := res.(map[string]any)["record"].(memory.Record)
	if rec.Scope != memory.BotScope(1) {
		t.Fatalf("写入应落在 bot:1,得到 %s", rec.Scope)
	}
	if _, err := s.rpcMemoryWrite(mustMemJSON(t, memWriteParams{
		SessionID: "sess-1", Text: "x", Scope: "global",
	}), 0); err == nil {
		t.Fatal("agent 不应能写 global")
	}

	// agent 写入的是 bot 私有作用域:乙看不到甲的 bot:1 记忆。
	out, err := s.rpcMemorySearch(mustMemJSON(t, memSearchParams{SessionID: "sess-2", Query: "中文"}), 0)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if got := out.([]memory.Record); len(got) != 0 {
		t.Fatalf("乙不该看到甲的 bot 记忆: %+v", got)
	}
	// leader 用 scope="leader" 写共享记忆,名单成员都看得到。
	sharedRes, err := s.rpcMemoryWrite(mustMemJSON(t, memWriteParams{
		SessionID: "sess-1", Text: "组约定:先写测试", Scope: "leader",
	}), 0)
	if err != nil {
		t.Fatalf("leader 写共享记忆失败: %v", err)
	}
	shared := sharedRes.(map[string]any)["record"].(memory.Record)
	if shared.Scope != memory.LeaderScope(1) {
		t.Fatalf("共享记忆应落在 leader:1,得到 %s", shared.Scope)
	}
	if out, err := s.rpcMemorySearch(mustMemJSON(t, memSearchParams{SessionID: "sess-2", Query: "先写测试"}), 0); err != nil {
		t.Fatalf("检索失败: %v", err)
	} else if got := out.([]memory.Record); len(got) != 1 {
		t.Fatalf("乙应看到共享记忆: %+v", got)
	}
	// 成员也能写自己所在名单的共享记忆;旧 orch 作用域非法。
	if _, err := s.rpcMemoryWrite(mustMemJSON(t, memWriteParams{
		SessionID: "sess-2", Text: "成员补充的约定", Scope: "leader:1",
	}), 0); err != nil {
		t.Fatalf("成员写共享记忆失败: %v", err)
	}
	if _, err := s.rpcMemoryWrite(mustMemJSON(t, memWriteParams{
		SessionID: "sess-1", Text: "旧约定", Scope: "orch",
	}), 0); err == nil {
		t.Fatal("旧 orch 作用域应拒绝")
	}
	// 共享记忆只有作者或 leader 可删:乙删不了甲写的。
	if _, err := s.rpcMemoryForget(mustMemJSON(t, memIDParams{SessionID: "sess-2", ID: shared.ID}), 0); err == nil {
		t.Fatal("成员不应能删 leader 写的共享记忆")
	}
	// 乙不能删甲的记忆(leader 作用域可见但不可改)。
	if _, err := s.rpcMemoryForget(mustMemJSON(t, memIDParams{SessionID: "sess-2", ID: rec.ID}), 0); err == nil {
		t.Fatal("不应能删除别的机器人的记忆")
	}
	// 未知会话拒绝。
	if _, err := s.rpcMemorySearch(mustMemJSON(t, memSearchParams{SessionID: "nope", Query: "x"}), 0); err == nil {
		t.Fatal("未知会话应被拒绝")
	}
	if a.Memory() == nil {
		t.Fatal("记忆服务应可用")
	}
}

// TestMemoryGatewayBotOverride 守住网关接线:网关会话不在桌面绑定表里,
// 身份按连接绑定的机器人解析,写入落该机器人作用域;空 sessionId 仍拒绝。
// hello 必须声明 memory,否则插件误判宿主没有统一记忆。
func TestMemoryGatewayBotOverride(t *testing.T) {
	s, _ := memoryHostFixture(t)
	found := false
	for _, ext := range helloExtensionNames(sideGateway) {
		if ext == "memory" {
			found = true
		}
	}
	if !found {
		t.Fatalf("网关 hello 未声明 memory: %v", helloExtensionNames(sideGateway))
	}
	res, err := s.rpcMemoryWrite(mustMemJSON(t, memWriteParams{
		SessionID: "sess-gateway-unknown", Text: "网关会话记住的事", Importance: 3,
	}), 2)
	if err != nil {
		t.Fatalf("网关身份写入失败: %v", err)
	}
	if rec := res.(map[string]any)["record"].(memory.Record); rec.Scope != memory.BotScope(2) {
		t.Fatalf("应落在绑定机器人 bot:2,得到 %s", rec.Scope)
	}
	out, err := s.rpcMemorySearch(mustMemJSON(t, memSearchParams{SessionID: "sess-gateway-unknown", Query: "网关会话"}), 2)
	if err != nil {
		t.Fatalf("网关身份检索失败: %v", err)
	}
	if got := out.([]memory.Record); len(got) != 1 {
		t.Fatalf("应检索到刚写入的记忆: %+v", got)
	}
	if _, err := s.rpcMemorySearch(mustMemJSON(t, memSearchParams{Query: "x"}), 2); err == nil {
		t.Fatal("空 sessionId 应被拒绝")
	}
}
