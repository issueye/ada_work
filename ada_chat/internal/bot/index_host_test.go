package bot

// index.* 反向 handler 测试:root 只认会话绑定,模型自带 root 被拒,
// 未配置工作区被拒,index-helper 停用/进程缺失报带回退提示的错误。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

func indexTestSupervisor(t *testing.T, bot *app.Bot) (*Supervisor, *instance) {
	t.Helper()
	a := &app.App{Bots: []*app.Bot{bot}}
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{
		"sess-1": {BotID: bot.ID},
	}}
	return s, r
}

func indexHandlers(t *testing.T, s *Supervisor, r *instance) map[string]func(context.Context, json.RawMessage) (any, error) {
	t.Helper()
	out := map[string]func(context.Context, json.RawMessage) (any, error){}
	s.handleIndexDesktop(r, fakeRegistrar{out: out})
	return out
}

type fakeRegistrar struct {
	out map[string]func(context.Context, json.RawMessage) (any, error)
}

func (f fakeRegistrar) Handle(method string, h client.Handler) {
	f.out[method] = h
}

// TestIndexHandlerRejectsModelRoot 守住模型自带 root 一律拒绝,
// 哪怕它恰好等于工作区——root 的唯一来源是会话绑定。
func TestIndexHandlerRejectsModelRoot(t *testing.T) {
	ws := t.TempDir()
	s, r := indexTestSupervisor(t, &app.Bot{ID: 1, Workspace: ws})
	handlers := indexHandlers(t, s, r)
	for _, root := range []string{"/etc", ws, "../outside"} {
		params, _ := json.Marshal(map[string]any{
			"sessionId": "sess-1", "root": root, "query": "foo",
		})
		_, err := handlers["index.search"](context.Background(), params)
		if err == nil || !strings.Contains(err.Error(), "不接受模型自带 root") {
			t.Fatalf("root=%q 应被拒,实际 err=%v", root, err)
		}
	}
}

// TestIndexHandlerUnconfiguredWorkspace 守住未配置工作区被拒:
// 机器人没有工作区、会话未绑定、机器人不存在都明确报错。
func TestIndexHandlerUnconfiguredWorkspace(t *testing.T) {
	s, r := indexTestSupervisor(t, &app.Bot{ID: 1}) // 无工作区
	handlers := indexHandlers(t, s, r)
	params := json.RawMessage(`{"sessionId":"sess-1","query":"foo"}`)
	if _, err := handlers["index.search"](context.Background(), params); err == nil ||
		!strings.Contains(err.Error(), "没有绑定机器人的工作区") {
		t.Fatalf("无工作区应被拒,实际 err=%v", err)
	}
	// 未绑定会话。
	params = json.RawMessage(`{"sessionId":"nope","query":"foo"}`)
	if _, err := handlers["index.search"](context.Background(), params); err == nil {
		t.Fatal("未绑定会话应被拒")
	}
	// 缺 sessionId。
	params = json.RawMessage(`{"query":"foo"}`)
	if _, err := handlers["index.search"](context.Background(), params); err == nil {
		t.Fatal("缺 sessionId 应被拒")
	}
	// 网关规格工作区不在已配置集合内(机器人工作区已改)。
	ws := t.TempDir()
	s2, _ := indexTestSupervisor(t, &app.Bot{ID: 2, Workspace: ws})
	if _, err := s2.rpcIndex(context.Background(), 2, t.TempDir(), "index.status",
		json.RawMessage(`{"sessionId":"sess-1"}`)); err == nil ||
		!strings.Contains(err.Error(), "不在已配置工作区内") {
		t.Fatalf("未配置工作区应被拒,实际 err=%v", err)
	}
}

// TestIndexHandlerDisabledAndMissingProcess 守住两类明确错误:
// index-helper 被三态覆盖关掉、ada_index 进程未配置,都提示回退
// search_files。
func TestIndexHandlerDisabledAndMissingProcess(t *testing.T) {
	ws := t.TempDir()
	bot := &app.Bot{ID: 1, Workspace: ws,
		PluginOverrides: map[string]bool{app.IndexHelperPluginID: false}}
	s, r := indexTestSupervisor(t, bot)
	s.terminal.Store(&plugins.Host{})
	handlers := indexHandlers(t, s, r)
	params := json.RawMessage(`{"sessionId":"sess-1","query":"foo"}`)
	if _, err := handlers["index.search"](context.Background(), params); err == nil ||
		!strings.Contains(err.Error(), "已停用") || !strings.Contains(err.Error(), "search_files") {
		t.Fatalf("每机器人关应报停用+回退,实际 err=%v", err)
	}

	// 全局停用同样。
	bot.PluginOverrides = nil
	s.app.Prefs.DisabledPlugins = []string{app.IndexHelperPluginID}
	if _, err := handlers["index.search"](context.Background(), params); err == nil ||
		!strings.Contains(err.Error(), "已停用") {
		t.Fatalf("全局关应报停用,实际 err=%v", err)
	}

	// 启用但进程未配置:明确错误带回退提示,不是空结果。
	s.app.Prefs.DisabledPlugins = nil
	if _, err := handlers["index.search"](context.Background(), params); err == nil ||
		!strings.Contains(err.Error(), "search_files") {
		t.Fatalf("进程缺失应报回退 search_files,实际 err=%v", err)
	}
	// 宿主未就绪同样。
	s.terminal.Store(nil)
	if _, err := handlers["index.status"](context.Background(),
		json.RawMessage(`{"sessionId":"sess-1"}`)); err == nil ||
		!strings.Contains(err.Error(), "search_files") {
		t.Fatalf("宿主未就绪应报回退,实际 err=%v", err)
	}
}

// TestIndexTouchPaths 守住 touch 路径收敛:虚拟 /workspace/ 前缀、
// 相对、root 内绝对都转相对;工作区外路径静默丢弃;空清单报错。
func TestIndexTouchPaths(t *testing.T) {
	root := t.TempDir()
	got, err := indexTouchPaths(root, []string{"/workspace/a/b.go", "c.go", root + "/d.go"})
	if err != nil || len(got) != 3 || got[0] != "a/b.go" || got[1] != "c.go" || got[2] != "d.go" {
		t.Fatalf("touch 路径归一不对: %v err=%v", got, err)
	}
	for _, paths := range [][]string{
		{"../outside.go"}, {"/etc/passwd"}, {"/workspace"}, {"."}, {"/bots/1/data/x.json"},
	} {
		got, err := indexTouchPaths(root, paths)
		if err != nil || len(got) != 0 {
			t.Fatalf("paths=%v 应静默丢弃,实际 %v err=%v", paths, got, err)
		}
	}
	if _, err := indexTouchPaths(root, nil); err == nil {
		t.Fatal("空 paths 应报错")
	}
}

// TestIndexHandlerChildSessionInheritsBot 守住子代理会话的
// search_code 继承父机器人绑定:子会话不在 rpcBindings 里,
// 按父卡片归属反查后应走到工作区/进程校验,而不是
// 「会话没有绑定机器人」。
func TestIndexHandlerChildSessionInheritsBot(t *testing.T) {
	ws := t.TempDir()
	s, r := indexTestSupervisor(t, &app.Bot{ID: 1, Workspace: ws})
	s.app.Sessions = []*app.Session{{
		ID: 7, BotID: 1,
		Messages: []*app.Message{{
			ID: 3,
			Tools: []*app.ToolCall{{
				Name:    "subagent",
				Details: `{"subagent":{"childSessionId":"sess-child"}}`,
			}},
		}},
	}}
	handlers := indexHandlers(t, s, r)
	_, err := handlers["index.search"](context.Background(),
		json.RawMessage(`{"sessionId":"sess-child","query":"foo"}`))
	if err == nil || strings.Contains(err.Error(), "没有绑定机器人") {
		t.Fatalf("子会话应继承父绑定走到进程校验,实际 err=%v", err)
	}
	if !strings.Contains(err.Error(), "search_files") {
		t.Fatalf("进程未就绪应提示回退 search_files,实际 err=%v", err)
	}
	if bind, ok := r.rpcBindings["sess-child"]; !ok || bind.BotID != 1 || !bind.Child {
		t.Fatalf("子会话身份绑定未登记: %+v ok=%v", bind, ok)
	}
	// 真无绑定:错误可操作明示,不只报一句没有绑定。
	_, err = handlers["index.search"](context.Background(),
		json.RawMessage(`{"sessionId":"sess-unknown","query":"foo"}`))
	if err == nil || !strings.Contains(err.Error(), "没有绑定机器人") ||
		!strings.Contains(err.Error(), "search_files") {
		t.Fatalf("无绑定错误应可操作明示,实际 err=%v", err)
	}
}
