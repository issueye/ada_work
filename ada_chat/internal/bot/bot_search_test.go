package bot

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
)

// context_find 的宿主侧：bot/search 只读会话快照，身份由会话绑定确定。
func TestACPBotSearch(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: t.TempDir()},
			{ID: 2, Name: "小李", Workspace: t.TempDir()},
		},
		Sessions: []*app.Session{
			{ID: 1, BotID: 1, Title: "骨架", Updated: now, Messages: []*app.Message{
				{ID: 10, Role: app.RoleUser, Text: "把骨架写进 docs/tech", At: now},
			}},
			{ID: 2, BotID: 2, Title: "评审", Updated: now, Messages: []*app.Message{
				{ID: 20, Role: app.RoleAssistant, Text: "骨架里 internal/ 的理由", At: now.Add(time.Minute)},
			}},
		},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{"s1": {BotID: 1, SessionID: 1}}}

	params, _ := json.Marshal(map[string]any{"sessionId": "s1", "query": "骨架"})
	raw, err := s.acpBotSearch(r, params)
	if err != nil {
		t.Fatalf("bot/search 失败: %v", err)
	}
	res, ok := raw.(app.BotContextResult)
	if !ok || res.Total != 2 || len(res.Hits) != 2 {
		t.Fatalf("搜索结果不符: %#v", raw)
	}
	// 跨机器人：小李会话里的命中也返回。
	if res.Hits[0].BotName != "小李" {
		t.Fatalf("应按时间倒序并包含其它机器人: %+v", res.Hits)
	}

	// 按 to 过滤。
	params, _ = json.Marshal(map[string]any{"sessionId": "s1", "query": "骨架", "to": "小张"})
	raw, err = s.acpBotSearch(r, params)
	if err != nil {
		t.Fatalf("bot/search 过滤失败: %v", err)
	}
	filtered, ok := raw.(app.BotContextResult)
	if !ok || filtered.Total != 1 || filtered.Hits[0].BotID != 1 {
		t.Fatalf("按机器人过滤不对: %#v", raw)
	}

	// 参数与身份校验。
	if _, err := s.acpBotSearch(r, mustJSON(t, map[string]any{"sessionId": "s1"})); err == nil ||
		!strings.Contains(err.Error(), "query") {
		t.Fatalf("缺 query 应报错: %v", err)
	}
	unbound := &instance{acpBindings: map[string]acpBinding{}}
	if _, err := s.acpBotSearch(unbound, mustJSON(t, map[string]any{
		"sessionId": "s9", "query": "骨架",
	})); err == nil {
		t.Fatal("未绑定会话应报错")
	}
}
