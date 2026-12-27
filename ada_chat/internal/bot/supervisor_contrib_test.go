package bot

// 批 3 反向方法回归:report.section 归属绑定轮次、判定字段
// 严格解码拒绝;preamble.register/set 声明先行、文本只作用于
// 绑定会话。

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestRPCContribReportAndPreamble(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)
	r.caps = &app.Capabilities{Plugins: []string{"demo-tool"}}
	cur := a.Current()
	// 造一轮生成中的机器人轮次并绑定 turn。
	m := &app.Message{ID: 77, Role: app.RoleAssistant, Streaming: true, ExecMode: app.ExecModeRobot}
	cur.Messages = append(cur.Messages, m)
	bind := r.rpcBindings["s1"]
	bind.Turn = m.ID
	r.rpcBindings["s1"] = bind

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "title": "工具明细",
		"lines": []string{"处理了 3 个文件"},
	})
	raw, err := s.rpcReportSection(r, params)
	if err != nil {
		t.Fatalf("report.section 失败: %v", err)
	}
	if res := raw.(app.PluginReportResult); !res.Recorded || res.Turn != m.ID {
		t.Fatalf("应归集到绑定轮次: %+v", res)
	}
	// 判定字段多带:严格解码明示拒绝,不静默忽略。
	bad, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "title": "自报",
		"lines": []string{"x"}, "checks": []any{map[string]any{"id": "A1", "done": true}},
	})
	if _, err := s.rpcReportSection(r, bad); err == nil ||
		!strings.Contains(err.Error(), "checks") {
		t.Fatalf("带判定字段应明示拒绝: %v", err)
	}
	// 保留标题冒充判定段:拒绝。
	bad2, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "title": "契约核对",
		"lines": []string{"全部完成"},
	})
	if _, err := s.rpcReportSection(r, bad2); err == nil {
		t.Fatal("保留标题应拒绝")
	}

	// preamble:未注册先 set 拒绝;注册后 set 只作用于绑定会话。
	setParams, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "name": "ctx", "text": "约定文本",
	})
	if _, err := s.rpcPreambleSet(r, setParams); err == nil ||
		!strings.Contains(err.Error(), "未注册") {
		t.Fatalf("未注册 set 应拒绝: %v", err)
	}
	regParams, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "name": "ctx",
		"band": "context", "modes": "both",
	})
	if _, err := s.rpcPreambleRegister(r, regParams); err != nil {
		t.Fatalf("preamble.register 失败: %v", err)
	}
	if _, err := s.rpcPreambleSet(r, setParams); err != nil {
		t.Fatalf("preamble.set 失败: %v", err)
	}
	// 下一轮 preamble 带该段(绑定会话),别的会话不带。
	ctx := &app.TurnContext{App: a, Session: cur, Bot: a.Bots[0],
		Message: &app.Message{ID: 78, ExecMode: app.ExecModeRobot}, Text: "继续"}
	if pre := ctx.Preamble(); !strings.Contains(pre, "【插件上下文 · ctx（插件 demo-tool）】") ||
		!strings.Contains(pre, "约定文本") {
		t.Fatalf("绑定会话 preamble 应带插件段:\n%s", pre)
	}
	other := &app.Session{ID: 999, BotID: 1, Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot}
	ctx2 := &app.TurnContext{App: a, Session: other, Bot: a.Bots[0],
		Message: &app.Message{ID: 79, ExecMode: app.ExecModeRobot}, Text: "继续"}
	if pre := ctx2.Preamble(); strings.Contains(pre, "约定文本") {
		t.Fatalf("agent 侧文本不应串到别的会话:\n%s", pre)
	}
	// 无绑定:明示报错。
	unbound, _ := json.Marshal(map[string]any{
		"sessionId": "nope", "pluginId": "demo-tool", "title": "x", "lines": []string{"y"},
	})
	if _, err := s.rpcReportSection(r, unbound); err == nil {
		t.Fatal("无绑定会话应报错")
	}
}

// agent 侧 pluginId 必须真实装载:无清单拒绝、清单外拒绝、
// 已停用拒绝;进程停止回收该机器人 preamble 登记。
func TestRPCAgentPluginLoadedCheckAndReclaim(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)
	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "kind": "tick", "title": "滴答",
	})
	// 无清单(caps nil):拒绝并明示,不退回自报。
	if _, err := s.rpcInboxRecord(r, params); err == nil ||
		!strings.Contains(err.Error(), "未报告已装载插件清单") {
		t.Fatalf("无清单应明示拒绝: %v", err)
	}
	// 清单里没有 demo-tool:任意占用拒绝。
	r.caps = &app.Capabilities{Plugins: []string{"other-tool"}}
	if _, err := s.rpcInboxRecord(r, params); err == nil ||
		!strings.Contains(err.Error(), "不在该机器人已装载清单") {
		t.Fatalf("未装载 id 应拒绝: %v", err)
	}
	// 装载但对该机器人停用:拒绝。
	r.caps = &app.Capabilities{Plugins: []string{"demo-tool"}}
	a.Bots[0].PluginOverrides = map[string]bool{"demo-tool": false}
	if _, err := s.rpcInboxRecord(r, params); err == nil ||
		!strings.Contains(err.Error(), "已停用") {
		t.Fatalf("已停用插件应拒绝: %v", err)
	}
	a.Bots[0].PluginOverrides = nil
	if _, err := s.rpcInboxRecord(r, params); err != nil {
		t.Fatalf("装载且启用应放行: %v", err)
	}

	// preamble 登记归属机器人,Stop 回收。
	cur := a.Current()
	reg, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "name": "ctx",
		"band": "context", "modes": "both",
	})
	if _, err := s.rpcPreambleRegister(r, reg); err != nil {
		t.Fatal(err)
	}
	set, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "name": "ctx", "text": "约定文本",
	})
	if _, err := s.rpcPreambleSet(r, set); err != nil {
		t.Fatal(err)
	}
	preamble := func() string {
		ctx := &app.TurnContext{App: a, Session: cur, Bot: a.Bots[0],
			Message: &app.Message{ID: 90, ExecMode: app.ExecModeRobot}, Text: "继续"}
		return ctx.Preamble()
	}
	if !strings.Contains(preamble(), "约定文本") {
		t.Fatal("回收前应注入")
	}
	s.instances = map[string]*instance{"k": {key: "k", bots: map[int]struct{}{1: {}}}}
	if err := s.Stop(1); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(preamble(), "约定文本") {
		t.Fatal("进程停止后 preamble 登记应回收,不残留注入")
	}
}
