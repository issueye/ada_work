package bridge_test

// background-helper 已迁到 TS:ada:jobs 在宿主侧跑后台命令(仍走 shell seam),
// 脚本负责配置、工具文案与完成结果注入。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	shelllocal "github.com/issueye/ada_go_v2/plugins/provider/shell-local"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/shell"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestJSBackgroundHelper(t *testing.T) {
	dir := t.TempDir()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountOK(t, app, session.Plugin(), nil)
	mountOK(t, app, memory.Plugin(), nil)
	mountOK(t, app, shell.Plugin(), nil)
	mountOK(t, app, shelllocal.Plugin(), map[string]any{"workspace": dir})
	mountOK(t, app, seamtools.Plugin(), nil)

	manifest, err := plugin.Load("../../plugins/tool/background-helper")
	if err != nil {
		t.Fatalf("读取 background-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 background-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, nil)
	reg := kernaltest.Service[*seamtools.Registry](t, app, "tools")
	sessions := kernaltest.Service[*session.Registry](t, app, "session")
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "bg"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)

	call := func(name, args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			ID: "call-" + name, Name: name, SessionID: sess.ID(), Args: json.RawMessage(args),
		})
		if err != nil {
			t.Fatalf("调用 %s 失败: %v", name, err)
		}
		return res
	}
	text := func(res seamtools.Result) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].Text
	}
	argJSON := func(v map[string]any) string {
		body, _ := json.Marshal(v)
		return string(body)
	}

	// 启动、等待、查询一个短命令。
	res := call("background_run", argJSON(map[string]any{"command": "echo hello", "label": "冒烟", "timeoutSeconds": 60}))
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "已启动后台任务 job-1") {
		t.Fatalf("background_run 结果不对: %+v", res)
	}
	res = call("background_wait", argJSON(map[string]any{"id": "job-1", "timeoutSeconds": 30}))
	if res.Status != seamtools.StatusOK {
		t.Fatalf("background_wait 失败: %+v", res)
	}
	if got := text(res); !strings.Contains(got, "completed") || !strings.Contains(got, "hello") {
		t.Fatalf("等待结果不对:\n%s", got)
	}
	res = call("background_status", argJSON(map[string]any{"id": "job-1"}))
	if !strings.Contains(text(res), "completed") || !strings.Contains(text(res), "hello") {
		t.Fatalf("状态结果不对:\n%s", text(res))
	}
	res = call("background_list", argJSON(map[string]any{"includeDone": true}))
	if !strings.Contains(text(res), "job-1") {
		t.Fatalf("列表缺少完成任务:\n%s", text(res))
	}

	// 取消一个长任务:状态最终应为 canceled。
	longCmd := "sleep 20"
	if runtime.GOOS == "windows" {
		longCmd = "ping -n 20 127.0.0.1 >nul"
	}
	res = call("background_run", argJSON(map[string]any{"command": longCmd, "timeoutSeconds": 60}))
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "job-2") {
		t.Fatalf("长任务启动失败: %+v", res)
	}
	res = call("background_cancel", argJSON(map[string]any{"id": "job-2"}))
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "已请求取消") {
		t.Fatalf("取消请求失败: %+v", res)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		res = call("background_status", argJSON(map[string]any{"id": "job-2"}))
		if strings.Contains(text(res), "canceled") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("长任务没有在取消后结束:\n%s", text(res))
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 完成结果注入:不经过 status/wait 的任务应在下一次 llm/request 进入 system 消息。
	nonce := "inject-" + time.Now().Format("150405.000")
	res = call("background_run", argJSON(map[string]any{"command": "echo " + nonce, "timeoutSeconds": 60}))
	if !strings.Contains(text(res), "job-3") {
		t.Fatalf("注入任务启动失败: %+v", res)
	}
	deadline = time.Now().Add(20 * time.Second)
	for {
		res = call("background_list", argJSON(map[string]any{"includeDone": true}))
		if jobLineDone(text(res), "job-3") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("注入任务没有完成:\n%s", text(res))
		}
		time.Sleep(50 * time.Millisecond)
	}
	// 回归(批2):复刻 memory-helper 自动召回(priority=120、post-next
	// 取 lastUserText 作 query)。background-helper(150)若在 next 前
	// 先追加完成结果,召回 query 会变成后台结果文本而非用户原话。
	var recallQuery string
	app.Root().OnWaterfall(seamllm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
		out, err := next(input)
		if err != nil {
			return out, err
		}
		if r, ok := out.(*seamllm.Request); ok && r != nil {
			for i := len(r.Messages) - 1; i >= 0; i-- {
				if r.Messages[i].Role != seamllm.RoleUser {
					continue
				}
				if txt := strings.TrimSpace(r.Messages[i].Text()); txt != "" {
					recallQuery = txt
					break
				}
			}
		}
		return out, nil
	}, contract.WithPriority(120))
	req := &seamllm.Request{
		SessionID: sess.ID(),
		Messages: []seamllm.Message{
			{Role: seamllm.RoleSystem, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "base"}}},
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
		},
	}
	out, err := app.Root().Waterfall(ctx, seamllm.EventRequest, req)
	if err != nil {
		t.Fatalf("llm/request waterfall 失败: %v", err)
	}
	injected := out.(*seamllm.Request)
	// 后台结果是「这次才有的新事实」,每轮都可能变,所以必须排在**最末尾**
	// (整段历史对话留在缓存前缀里);排在前面会让每分钟一次的变动废掉整段对话。
	lastIdx := len(injected.Messages) - 1
	body := ""
	for _, b := range injected.Messages[lastIdx].Content {
		body += b.Text
	}
	if injected.Messages[lastIdx].Role != seamllm.RoleUser ||
		!strings.Contains(body, "【后台任务完成】") || !strings.Contains(body, nonce) {
		t.Fatalf("完成结果应作为最后一条 user 注入(尾部 system 会被网关合并提起): %+v", injected.Messages)
	}
	if recallQuery != "hi" {
		t.Fatalf("召回 query 应为用户原话,实际 %q(后台结果污染了 lastUserText)", recallQuery)
	}

	// 只投递一次:再请求一次不应重复注入。
	req2 := &seamllm.Request{
		SessionID: sess.ID(),
		Messages:  []seamllm.Message{{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "again"}}}},
	}
	out2, err := app.Root().Waterfall(ctx, seamllm.EventRequest, req2)
	if err != nil {
		t.Fatalf("第二次 waterfall 失败: %v", err)
	}
	for _, m := range out2.(*seamllm.Request).Messages {
		for _, b := range m.Content {
			if strings.Contains(b.Text, "【后台任务完成】") {
				t.Fatalf("完成结果不应重复注入: %+v", out2)
			}
		}
	}
	_ = filepath.Join(dir)
}

// jobLineDone 判断列表文本里某个 job 行是否已完成(行内含 id 与 completed)。
func jobLineDone(text, id string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, id) && strings.Contains(line, "completed") {
			return true
		}
	}
	return false
}
