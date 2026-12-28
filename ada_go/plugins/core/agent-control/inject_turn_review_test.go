package controlgo_test

// 赵云复核残余批3:session.inject 带 turn 标识核对(防
// TOCTOU 串轮)+ 幂等键去重(歧义失败重试不重复注入)。

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func TestInjectTurnIdentityAndIdempotency(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		return blockingRunner{reg: reg, release: release}
	})
	info, err := c.Create(context.Background(), control.CreateRequest{Title: "inject-turn"})
	kernaltest.NoErr(t, err)
	done := make(chan error, 1)
	go func() {
		_, perr := c.Prompt(context.Background(), control.PromptRequest{
			SessionID: info.ID, Text: "hi", TurnID: "5",
		})
		done <- perr
	}()
	time.Sleep(20 * time.Millisecond)
	// 旧轮标识注入拒绝,不串到当前轮。
	if err := c.Inject(context.Background(), control.InjectRequest{
		SessionID: info.ID, Text: "迟到预算", TurnID: "3",
		IdempotencyKey: "budget:7:3:100:1000",
	}); err == nil || !strings.Contains(err.Error(), "目标轮次已结束") {
		t.Fatalf("旧轮注入应拒绝: %v", err)
	}
	// 本轮注入成功;同幂等键重试(歧义失败)不重复落盘。
	for i := 0; i < 3; i++ {
		if err := c.Inject(context.Background(), control.InjectRequest{
			SessionID: info.ID, Text: "【预算100%】收敛", TurnID: "5",
			IdempotencyKey: "budget:7:5:100:1000",
		}); err != nil {
			t.Fatalf("本轮注入/同键重试应成功: %v", err)
		}
	}
	history, err := c.History(context.Background(), info.ID)
	kernaltest.NoErr(t, err)
	count, late := 0, 0
	for _, u := range history {
		if strings.Contains(string(u.Data), "【预算100%】收敛") {
			count++
		}
		if strings.Contains(string(u.Data), "迟到预算") {
			late++
		}
	}
	if count != 1 || late != 0 {
		t.Fatalf("同键只落一份且旧轮不落: count=%d late=%d", count, late)
	}
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("prompt 失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt 没有结束")
	}
	// 本轮结束后带旧 turn 注入拒绝(下一轮未开始也不落)。
	if err := c.Inject(context.Background(), control.InjectRequest{
		SessionID: info.ID, Text: "收尾后", TurnID: "5",
		IdempotencyKey: "budget:7:5:200:1000",
	}); err == nil {
		t.Fatal("轮次结束后注入应拒绝")
	}
}
