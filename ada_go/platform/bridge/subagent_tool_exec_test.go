package bridge_test

// 子代理常被工具索引隐藏,模型经 tool_exec 调用它。这里守住真实入口的
// 运行期快照:内层 subagent 的进度必须落到外层 tool_exec 卡片上,详情结构
// 与直接调用一致,桌面据此在子代理结束前就能打开只读抽屉。

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountToolHelperForTest(t *testing.T, app *kernaltest.App) {
	t.Helper()
	manifest, err := plugin.Load("../../plugins/tool/tool-helper")
	if err != nil {
		t.Fatalf("读取 tool-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 tool-helper 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 tool-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("tool-helper 未就绪: %v", err)
	}
}

func TestSubagentProgressThroughToolExec(t *testing.T) {
	fake := &fakeSubagent{}
	app, reg, sessions, _ := mountSubagentHelper(t, subagentConfig(), fake)
	mountToolHelperForTest(t, app)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "wrap", Workspace: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var progress []seamtools.Progress
	app.Root().On(seamtools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if p, ok := args[0].(seamtools.Progress); ok {
			mu.Lock()
			progress = append(progress, p)
			mu.Unlock()
		}
		return nil, nil
	})

	ctx := session.WithSession(context.Background(), sess)
	outer := seamtools.CallInfo{
		ID: "call-outer", Name: "tool_exec", SessionID: sess.ID(), TurnID: "t1", StepID: "s1",
		Args: json.RawMessage(`{"name":"subagent","args":{"description":"查 a","prompt":"找 a.go"}}`),
	}
	res, err := reg.Invoke(ctx, outer)
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if res.Status != seamtools.StatusOK {
		t.Fatalf("结果状态不对: %+v", res)
	}
	if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "结论") {
		t.Fatalf("应透传内层摘要: %+v", res.Content)
	}
	if fake.req.ParentToolCallID != outer.ID {
		t.Fatalf("子代理父工具调用 id = %q, 应为外层 %q", fake.req.ParentToolCallID, outer.ID)
	}

	// 最终 details 仍要透传,结束后抽屉切到完整回放。
	var final struct {
		Subagent struct {
			Status string `json:"status"`
			Steps  int    `json:"steps"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(res.Details, &final); err != nil {
		t.Fatalf("最终 details 不是 JSON: %v (%s)", err, res.Details)
	}
	if final.Subagent.Status != "ok" || final.Subagent.Steps != 2 {
		t.Fatalf("最终 details 不对: %+v", final.Subagent)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(progress) == 0 {
		t.Fatal("经 tool_exec 调用的运行中子代理没有进度,前端无法提前查看")
	}
	for _, p := range progress {
		if p.Call.ID != outer.ID || p.Call.SessionID != outer.SessionID ||
			p.Call.TurnID != outer.TurnID || p.Call.StepID != outer.StepID {
			t.Fatalf("进度必须归属外层 tool_exec 卡片: %+v", p.Call)
		}
		if p.Call.Name != "subagent" || p.Call.Origin != "tool_exec" {
			t.Fatalf("内层工具名/来源不对: %+v", p.Call)
		}
	}
	var snap struct {
		Subagent struct {
			Status     string                     `json:"status"`
			Steps      int                        `json:"steps"`
			ToolCalls  int                        `json:"toolCalls"`
			Transcript []subagent.TranscriptEntry `json:"transcript"`
		} `json:"subagent"`
	}
	last := progress[len(progress)-1]
	if err := json.Unmarshal(last.Details, &snap); err != nil {
		t.Fatalf("实时 details 不是 JSON: %v", err)
	}
	if snap.Subagent.Status != "running" || snap.Subagent.Steps != 2 || snap.Subagent.ToolCalls != 1 {
		t.Fatalf("实时快照不对: %+v", snap.Subagent)
	}
	if len(snap.Subagent.Transcript) == 0 || !strings.Contains(last.Text, "子代理运行中") {
		t.Fatalf("实时快照应带摘要与回放: text=%q details=%s", last.Text, last.Details)
	}
}

// gatedSubagent 让每个子代理停在屏障前,直到测试确认所有并发调用都已经进入
// 自己的运行时并上报 running 快照。单 worker 时第二个调用只会排队,无法进入。
type gatedSubagent struct {
	started chan string
	release chan struct{}
}

func (g *gatedSubagent) Name() string { return "fake" }

func (g *gatedSubagent) Run(ctx context.Context, req subagent.Request) (subagent.Result, error) {
	label := req.Description
	started := time.Now().UTC()
	g.started <- label
	if req.OnUpdate != nil {
		req.OnUpdate(subagent.Update{Kind: "start", ChildSessionID: "child-" + label, Model: "fast"})
		req.OnUpdate(subagent.Update{Kind: "user", Text: req.Prompt})
		req.OnUpdate(subagent.Update{Kind: "step", Step: 1})
	}
	select {
	case <-g.release:
	case <-ctx.Done():
		return subagent.Result{
			ChildSessionID: "child-" + label, Status: seamtools.StatusTimeout, Error: ctx.Err().Error(),
			Started: started, Ended: time.Now().UTC(),
		}, ctx.Err()
	}
	if req.OnUpdate != nil {
		req.OnUpdate(subagent.Update{Kind: "assistant", Text: "done " + label})
	}
	return subagent.Result{
		ChildSessionID: "child-" + label, Status: seamtools.StatusOK, Summary: "done " + label,
		Model: "fast", Steps: 1, Started: started, Ended: time.Now().UTC(),
		Transcript: []subagent.TranscriptEntry{
			{Kind: "user", Text: req.Prompt},
			{Kind: "assistant", Text: "done " + label},
		},
	}, nil
}

// TestSubagentProgressThroughConcurrentToolExec 守住并发委派:多个 tool_exec
// 必须各自拿到 worker,不能排在第一个长任务后面直到外层超时;每个外层卡片
// 都应在结束前收到归属自己的 running 快照。
func TestSubagentProgressThroughConcurrentToolExec(t *testing.T) {
	backend := &gatedSubagent{started: make(chan string, 4), release: make(chan struct{})}
	app, reg, sessions, _ := mountSubagentHelperWith(t, subagentConfig(), backend)
	mountToolHelperForTest(t, app)

	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "parallel", Workspace: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	progressCh := make(chan seamtools.Progress, 64)
	app.Root().On(seamtools.EventProgress, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		if p, ok := args[0].(seamtools.Progress); ok {
			select {
			case progressCh <- p:
			default:
			}
		}
		return nil, nil
	})

	ctx, cancel := context.WithTimeout(session.WithSession(context.Background(), sess), 5*time.Second)
	defer cancel()
	type outcome struct {
		label string
		res   seamtools.Result
		err   error
	}
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	labels := []string{"A", "B"}
	for _, label := range labels {
		wg.Add(1)
		go func(label string) {
			defer wg.Done()
			args, _ := json.Marshal(map[string]any{
				"name": "subagent",
				"args": map[string]any{"description": label, "prompt": "任务 " + label},
			})
			res, ierr := reg.Invoke(ctx, seamtools.CallInfo{
				ID: "call-" + label, Name: "tool_exec", SessionID: sess.ID(), TurnID: "t1", StepID: "s1", Args: args,
			})
			results <- outcome{label: label, res: res, err: ierr}
		}(label)
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(backend.release) }) }
	t.Cleanup(func() {
		release()
		wg.Wait()
	})

	started := map[string]bool{}
	startDeadline := time.NewTimer(3 * time.Second)
	defer startDeadline.Stop()
	for len(started) < len(labels) {
		select {
		case label := <-backend.started:
			started[label] = true
		case <-startDeadline.C:
			var early []string
			for {
				select {
				case got := <-results:
					early = append(early, got.label+":"+string(got.res.Status)+":"+fmt.Sprint(got.err))
				default:
					t.Fatalf("并发 tool_exec 未同时启动:已进入 %v,提前结束 %v", started, early)
				}
			}
		}
	}

	progressed := map[string]bool{}
	progressDeadline := time.NewTimer(3 * time.Second)
	defer progressDeadline.Stop()
	for len(progressed) < len(labels) {
		select {
		case p := <-progressCh:
			var snap struct {
				Subagent struct {
					Description string `json:"description"`
					Status      string `json:"status"`
				} `json:"subagent"`
			}
			if err := json.Unmarshal(p.Details, &snap); err != nil {
				t.Fatalf("实时 details 不是 JSON: %v", err)
			}
			label := snap.Subagent.Description
			if p.Call.ID != "call-"+label || p.Call.Name != "subagent" || snap.Subagent.Status != "running" {
				t.Fatalf("并发进度归属或状态不对: call=%+v label=%q status=%q", p.Call, label, snap.Subagent.Status)
			}
			progressed[label] = true
		case <-progressDeadline.C:
			t.Fatalf("并发时应在子代理结束前收到各自进度:已收到 %v,期望 A、B 都有", progressed)
		}
	}

	release()
	wg.Wait()
	close(results)
	for got := range results {
		if got.err != nil {
			t.Fatalf("并发调用 %s 失败: %v", got.label, got.err)
		}
		if got.res.Status != seamtools.StatusOK || len(got.res.Content) == 0 ||
			!strings.Contains(got.res.Content[0].Text, "done "+got.label) {
			t.Fatalf("并发调用 %s 结果不对: %+v", got.label, got.res)
		}
		var final struct {
			Subagent struct {
				Status string `json:"status"`
			} `json:"subagent"`
		}
		if err := json.Unmarshal(got.res.Details, &final); err != nil || final.Subagent.Status != "ok" {
			t.Fatalf("并发调用 %s 最终 details 不对: %s (%v)", got.label, got.res.Details, err)
		}
	}
}

// TestToolExecTimeoutBudget 守住显式 timeoutMs 不会被外层的固定 30s 预算提前截断;
// 缺省 30s 由脚本作为内层预算传入。
func TestToolExecTimeoutBudget(t *testing.T) {
	app, reg, _, _ := mountSubagentHelper(t, subagentConfig(), &fakeSubagent{})
	mountToolHelperForTest(t, app)
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range list {
		if info.Name == "tool_exec" {
			if info.Timeout != 10*time.Minute {
				t.Fatalf("tool_exec 外层预算 = %v, 应允许到 timeoutMs 上限 10m", info.Timeout)
			}
			return
		}
	}
	t.Fatal("未注册 tool_exec")
}

// TestSubagentTimeoutNotMaskedByPostExecute 守住嵌套超时的返回语义:
// 内层子代理到达本次预算后应如实返回 [timeout] 与自己的 details;
// 内层已无上下文的 tools/post-execute 不得把结果覆盖成监听器超时。
func TestSubagentTimeoutNotMaskedByPostExecute(t *testing.T) {
	backend := &gatedSubagent{started: make(chan string, 8), release: make(chan struct{})}
	app, reg, sessions, _ := mountSubagentHelperWith(t, subagentConfig(), backend)
	mountInto(t, app, "../../plugins/policy/tool-result-cap", map[string]any{})
	mountToolHelperForTest(t, app)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "timeout-mask", Workspace: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := session.WithSession(context.Background(), sess)
	type outcome struct {
		label string
		res   seamtools.Result
		err   error
	}
	results := make(chan outcome, 4)
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < 4; i++ {
		label := fmt.Sprintf("T%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			args, _ := json.Marshal(map[string]any{
				"name": "subagent", "timeoutMs": 300,
				"args": map[string]any{"description": label, "prompt": "等一会儿"},
			})
			res, ierr := reg.Invoke(ctx, seamtools.CallInfo{
				ID: "call-" + label, Name: "tool_exec", SessionID: sess.ID(), TurnID: "t1", StepID: "s1", Args: args,
			})
			results <- outcome{label: label, res: res, err: ierr}
		}()
	}
	wg.Wait()
	close(results)
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("四个 300ms 预算的超时应很快返回,实际耗时 %v", elapsed)
	}
	for got := range results {
		if got.err != nil {
			t.Fatalf("%s 返回 Go 错误: %v", got.label, got.err)
		}
		if got.res.Status != seamtools.StatusTimeout {
			t.Fatalf("%s 状态 = %s, want timeout: %+v", got.label, got.res.Status, got.res)
		}
		if len(got.res.Content) == 0 {
			t.Fatalf("%s 超时结果没有正文", got.label)
		}
		text := got.res.Content[0].Text
		if strings.Contains(text, "post-execute") || strings.Contains(text, "waterfall") {
			t.Fatalf("%s 的结果被监听器超时覆盖: %q", got.label, text)
		}
		if !strings.Contains(text, "工具超时") && !strings.Contains(text, "[timeout] explore") {
			t.Fatalf("%s 应返回真实的工具超时结果,实际 %q", got.label, text)
		}
		if len(got.res.Details) == 0 {
			continue // 截止时间先被执行器选中时返回通用 timeout;同样有效且不应被后置处理改写。
		}
		var details struct {
			Subagent struct {
				ChildSessionID string `json:"childSessionId"`
				Status         string `json:"status"`
			} `json:"subagent"`
		}
		if err := json.Unmarshal(got.res.Details, &details); err != nil {
			t.Fatalf("%s 超时 details 不是 JSON: %v (%s)", got.label, err, got.res.Details)
		}
		if details.Subagent.Status != "timeout" || details.Subagent.ChildSessionID != "child-"+got.label {
			t.Fatalf("%s 超时 details 丢失: %+v", got.label, details.Subagent)
		}
	}
}
