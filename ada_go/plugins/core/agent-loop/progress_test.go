package agentloop_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync"
	"testing"

	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// progressProvider 模拟模型连续调查到阈值才写入，之后收尾；记录每次请求以检查临时提醒。
type progressProvider struct {
	mu   sync.Mutex
	reqs []llm.Request
}

func (p *progressProvider) Name() string { return "progress" }
func (p *progressProvider) Version() int { return 1 }
func (p *progressProvider) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "progress", ContextWindow: 8192}}, nil
}

func (p *progressProvider) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	return p.next(), nil
}

func (p *progressProvider) Stream(_ context.Context, req llm.Request, _ func(llm.Delta) error) (llm.Response, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	return p.next(), nil
}

func (p *progressProvider) next() llm.Response {
	p.mu.Lock()
	defer p.mu.Unlock()
	call := len(p.reqs)
	name, text := "read_file", ""
	if call == 9 {
		name = "write_file"
	} else if call >= 10 {
		name, text = "", "done"
	}
	resp := llm.Response{Message: llm.Message{Role: llm.RoleAssistant}, Finish: llm.FinishStop}
	if name != "" {
		calls := []llm.ToolCall{{ID: "call-" + name, Name: name}}
		resp.Message.ToolCalls = calls
		resp.ToolCalls = calls
		resp.Finish = llm.FinishToolCalls
	} else {
		resp.Message.Content = []llm.Block{{Kind: llm.BlockText, Text: text}}
	}
	return resp
}

func (p *progressProvider) request(i int) llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reqs[i]
}

func hasProgressReminder(req llm.Request) bool {
	for _, m := range req.Messages {
		for _, b := range m.Content {
			if m.Role == llm.RoleSystem && strings.Contains(b.Text, "【推进提醒】") {
				return true
			}
		}
	}
	return false
}

// TestProgressReminderBreaksReadOnlyLoops 守住只读调查空转的软提醒：连续 8 个工具步骤
// 未见写文件时，只在第 9 次模型请求末尾附临时系统提醒；写入后清零并不写入会话历史。
func TestProgressReminderBreaksReadOnlyLoops(t *testing.T) {
	ctx := context.Background()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(ctx) })
	mount := func(p contract.Plugin) {
		t.Helper()
		f, err := app.Plugin(p, contract.NewConfig(nil))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		if err := f.Ready(ctx); err != nil {
			t.Fatalf("%s 未就绪: %v", p.Name(), err)
		}
	}
	mount(session.Plugin())
	mount(memory.Plugin())
	mount(prompts.Plugin())
	mount(llm.Plugin())
	mount(tools.Plugin())
	mount(agentloop.Plugin())

	rawLLM, err := app.Root().Service("llm")
	if err != nil {
		t.Fatal(err)
	}
	provider := &progressProvider{}
	if _, err := rawLLM.(*llm.Registry).Register(provider); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"read_file", "write_file"} {
		if _, err := reg.Register(tools.ToolDef{
			Name: name,
			Handler: func(context.Context, tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := app.Root().Service("agent")
	if err != nil {
		t.Fatal(err)
	}
	ag := raw.(*agentloop.Agent)
	sess, err := ag.Open(ctx, session.Meta{Title: "progress"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.Run(ctx, sess, "直接完成并落盘")
	if err != nil || res.Text != "done" {
		t.Fatalf("运行结果不符: res=%+v err=%v", res, err)
	}
	if res.Steps != 10 || res.ToolCalls != 9 {
		t.Fatalf("应 8 次调查 + 1 次写入 + 最终答复: %+v", res)
	}
	for i := 0; i < 8; i++ {
		if hasProgressReminder(provider.request(i)) {
			t.Fatalf("第 %d 步不应提前提醒", i+1)
		}
	}
	ninth := provider.request(8)
	if !hasProgressReminder(ninth) || !strings.Contains(ninth.Messages[len(ninth.Messages)-1].Content[0].Text, "连续 8 个") {
		t.Fatalf("第 9 次请求尾部应带推进提醒: %+v", ninth.Messages[len(ninth.Messages)-1])
	}
	if hasProgressReminder(provider.request(9)) {
		t.Fatal("write_file 后应清零，下一次请求不应残留提醒")
	}
	events, err := sess.Events(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.Contains(string(e.Data), "【推进提醒】") {
			t.Fatalf("临时提醒不应写入会话历史: %+v", e)
		}
	}
}
