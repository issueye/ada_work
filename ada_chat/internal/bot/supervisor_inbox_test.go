package bot

// inbox.record 反向方法回归（批 2）：归属会话绑定机器人、
// kind 命名空间化、去重、非法明示报错（不学 notify 静默丢弃）。

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func TestRPCInboxRecord(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)
	r.caps = &app.Capabilities{Plugins: []string{"demo-tool"}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "kind": "export-done",
		"key": "job-1", "title": "导出完成", "detail": "共 3 个文件",
	})
	raw, err := s.rpcInboxRecord(r, params)
	if err != nil {
		t.Fatalf("inbox.record 失败: %v", err)
	}
	res, ok := raw.(app.PluginInboxResult)
	if !ok || !res.Recorded || res.Kind != "plugin:demo-tool/export-done" {
		t.Fatalf("结果应命名空间化: %#v", raw)
	}
	if len(a.Inbox) != 1 || a.Inbox[0].BotID != 1 {
		t.Fatalf("条目应归绑定机器人: %+v", a.Inbox)
	}

	// 同 Key 去重。
	raw, err = s.rpcInboxRecord(r, params)
	if err != nil {
		t.Fatal(err)
	}
	if res := raw.(app.PluginInboxResult); res.Recorded || len(a.Inbox) != 1 {
		t.Fatalf("同 Key 应去重: %+v inbox=%d", res, len(a.Inbox))
	}

	// 非法 kind / 无绑定：明示报错，不静默。
	bad, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "pluginId": "demo-tool", "kind": "plugin:demo-tool/done", "title": "冒充",
	})
	if _, err := s.rpcInboxRecord(r, bad); err == nil || !strings.Contains(err.Error(), "kind") {
		t.Fatalf("带命名空间 kind 应明示拒绝: %v", err)
	}
	unbound, _ := json.Marshal(map[string]any{
		"sessionId": "nope", "pluginId": "demo-tool", "kind": "done", "title": "x",
	})
	if _, err := s.rpcInboxRecord(r, unbound); err == nil {
		t.Fatal("无绑定会话应报错")
	}
	if len(a.Inbox) != 1 {
		t.Fatalf("拒绝的里程碑不应落条目: %d", len(a.Inbox))
	}
}
