package ada

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestLiveAgent 是可选的端到端联调:设置 ADA_LIVE_ADDR(以及 ADA_LIVE_TOKEN)
// 指向一个真实运行的 `ada rpc --preset examples/rpc/rpc.preset.json -listen ...`。
// 默认跳过,不影响 `go test ./...`。
func TestLiveAgent(t *testing.T) {
	addr := os.Getenv("ADA_LIVE_ADDR")
	if addr == "" {
		t.Skip("设置 ADA_LIVE_ADDR/ADA_LIVE_TOKEN 后运行真实 ada 联调")
	}
	token := os.Getenv("ADA_LIVE_TOKEN")
	var lastKind string
	cli, err := Dial(context.Background(), addr, token, func(u control.Update) {
		if u.SessionID != "" {
			lastKind = u.Kind
		}
	})
	if err != nil {
		t.Fatalf("连接真实 ada 失败: %v", err)
	}
	defer cli.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rep, err := cli.Hello(ctx)
	if err != nil || rep.Server != "ada" {
		t.Fatalf("hello 失败: %+v err=%v", rep, err)
	}
	if len(rep.Caps.Tools) == 0 {
		t.Fatalf("hello 应报告工具清单: %+v", rep.Caps)
	}
	info, err := cli.CreateSession(ctx, 1, "live-mobile", "")
	if err != nil || info.ID == "" {
		t.Fatalf("session.create 失败: %+v err=%v", info, err)
	}
	list, err := cli.ListSessions(ctx)
	if err != nil || len(list) == 0 {
		t.Fatalf("session.list 失败: %+v err=%v", list, err)
	}
	res, err := cli.Prompt(ctx, info.ID, "你好，移动端来联调")
	if err != nil {
		t.Fatalf("session.prompt 失败: %v", err)
	}
	t.Logf("prompt 完成: stop=%s text=%q usage=%+v lastUpdate=%s", res.StopReason, res.Text, res.Usage, lastKind)
	if strings.TrimSpace(res.Text) == "" && strings.TrimSpace(string(mustJSON(t, res))) == "" {
		t.Fatal("prompt 没有任何返回内容")
	}
	// 历史回放:session.load(history=true) 应带回本轮的 user/assistant 事件。
	load, err := cli.LoadSession(ctx, info.ID)
	if err != nil || len(load.Updates) == 0 {
		t.Fatalf("session.load history 为空: %+v err=%v", load, err)
	}
	sawUser, sawAssistant := false, false
	for _, u := range load.Updates {
		switch u.Kind {
		case "user/message":
			sawUser = true
		case "assistant/message":
			sawAssistant = true
		}
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("历史里应同时有用户与助手消息: user=%v assistant=%v (%d 条更新)", sawUser, sawAssistant, len(load.Updates))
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
