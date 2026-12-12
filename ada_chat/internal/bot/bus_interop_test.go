package bot

// 真实 ada 进程 + 真实 supervisor 的 bus 端到端回归:订阅(pull) → 自发自收(allowSelf)
// → 下一轮 llm/request 由 bus-helper 取走并注入。用来守住 ISSUE-1 的核心路径:
// 「消息真的进了队列,并在下一次模型请求里被注入」。未配置互操作环境变量时跳过。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
)

func TestRPCInteropBusPullInjection(t *testing.T) {
	agent := strings.TrimSpace(os.Getenv("ADA_RPC_INTEROP_AGENT"))
	preset := strings.TrimSpace(os.Getenv("ADA_RPC_INTEROP_PRESET"))
	if agent == "" || preset == "" {
		t.Skip("未配置 ADA_RPC_INTEROP_AGENT / ADA_RPC_INTEROP_PRESET")
	}
	if _, err := os.Stat(agent); err != nil {
		t.Fatalf("ada 不存在: %v", err)
	}

	replay := filepath.Join(t.TempDir(), "bus-replay.jsonl")
	script := strings.Join([]string{
		`{"response":{"message":{"role":"assistant","content":[{"kind":"text","text":"订阅 pull 主题"}]},"toolCalls":[{"id":"call-sub","name":"bus_subscribe","args":{"topic":"topic/e2e/pull","mode":"pull","allowSelf":true}}],"finish":"tool_calls"},"deltas":[{"kind":"text","text":"订阅 pull 主题"}]}`,
		`{"response":{"message":{"role":"assistant","content":[{"kind":"text","text":"发布一条"}]},"toolCalls":[{"id":"call-pub","name":"bus_publish","args":{"topic":"topic/e2e/pull","text":"E2E-PULL-1"}}],"finish":"tool_calls"}}`,
		`{"response":{"message":{"role":"assistant","content":[{"kind":"text","text":"完成 E2E"}]},"finish":"stop"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(replay, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	tmpPreset := interopPreset(t, preset, nil, map[string]any{
		"llm-replay": map[string]any{"path": replay},
	})

	restoreState := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restoreState)
	state := &app.App{Prefs: app.Prefs{RuntimePath: agent, AgentPreset: tmpPreset}}
	l := newLockedApp(state)
	state.SetDispatch(l.dispatch)
	sup, err := NewSupervisor(state)
	if err != nil {
		t.Fatal(err)
	}
	state.SetEngine(sup)
	t.Cleanup(func() { _ = sup.Close() })

	var bot *app.Bot
	l.run(func() {
		var addErr error
		bot, addErr = state.AddBot(app.Bot{Name: "bus-e2e", Workspace: t.TempDir()})
		err = addErr
	})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	botID := bot.ID
	deadline := time.Now().Add(20 * time.Second)
	for {
		cur := l.bot(botID)
		if cur.ID != 0 && cur.State == app.BotError {
			t.Fatalf("RPC 进程启动失败: %s", cur.Err)
		}
		if cur.ID != 0 && cur.State == app.BotRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("等待 RPC 进程就绪超时")
		}
		time.Sleep(25 * time.Millisecond)
	}

	var sessionID int
	l.run(func() {
		sess, serr := state.NewBotSession(botID)
		if serr != nil {
			err = serr
			return
		}
		sessionID = sess.ID
		state.SelectSession(sess.ID)
		state.Draft = "跑一条总线端到端"
		state.Send()
	})
	if err != nil {
		t.Fatal(err)
	}

	deadline = time.Now().Add(20 * time.Second)
	for {
		text, streaming, _, ok := l.lastMessage(sessionID)
		if ok && !streaming {
			if !strings.Contains(text, "完成 E2E") {
				t.Fatalf("回放没有跑完: %q", text)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("等待 RPC 回答超时")
		}
		time.Sleep(25 * time.Millisecond)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	s := state.SessionByID(sessionID)
	if s == nil || len(s.Messages) == 0 {
		t.Fatalf("会话不存在: %d", sessionID)
	}
	msg := s.Messages[len(s.Messages)-1]
	injected := false
	for _, p := range msg.Parts {
		if p.Kind == app.PartContext && p.Text == "消息总线" && strings.Contains(p.Detail, "E2E-PULL-1") {
			injected = true
		}
	}
	if !injected {
		t.Fatalf("pull 消息没有注入:「消息总线」过程行缺失 parts=%+v", msg.Parts)
	}
	list := state.BusList(botID, sessionID)
	if len(list.Subscriptions) != 1 || list.Subscriptions[0].Topic != "topic/e2e/pull" || list.Subscriptions[0].Mode != "pull" {
		t.Fatalf("订阅没有建立: %+v", list.Subscriptions)
	}
	if q := list.Subscriptions[0].Queue; q != 0 {
		t.Fatalf("注入后队列应已取空: %+v", list.Subscriptions[0])
	}
}
