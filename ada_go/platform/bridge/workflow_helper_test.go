package bridge_test

// 流程编排(workflow-helper):把多步工作写成数据,一次跑完并按步骤回报结果。
//
// 这三个用例守的是「编排语义」而不是渲染:值表替换、when 跳过、重试、续跑。
// 它们同时也是插件与宿主的接缝测试——工具内层调用走同一个 registry
// (scope/guard/审批照常生效),所以这里用真 tools seam + 假工具/假子代理。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// workflowFakeSubagent 记录拿到的 prompt,并回一句「摘要: <prompt>」。
type workflowFakeSubagent struct{ prompts []string }

func (f *workflowFakeSubagent) Name() string { return "workflow-fake" }

func (f *workflowFakeSubagent) Run(_ context.Context, req subagent.Request) (subagent.Result, error) {
	f.prompts = append(f.prompts, req.Prompt)
	return subagent.Result{Status: tools.StatusOK, Summary: "子代理摘要: " + req.Prompt}, nil
}

// workflowEnv 是一次测试用的宿主环境:真 fs + 真 tools + 假工具。
type workflowEnv struct {
	app     *kernel.App
	reg     *tools.Registry
	dir     string
	ctx     context.Context
	sess    session.Session
	sub     *workflowFakeSubagent
	boomOK  bool
	boomRun int
}

func mountWorkflowHelper(t *testing.T) *workflowEnv {
	t.Helper()
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})
	// 子代理只能由工具调用发起:它要求 ctx 里有父会话、CallInfo 里有会话身份,
	// 所以这里把 session seam 也挂上(与真实 agent 执行链一致)。
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountBuiltin(t, app, "seam-subagent", nil)
	mountBuiltin(t, app, "seam-llm", nil)

	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*tools.Registry)

	rawSess, err := app.Root().Service("session")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := rawSess.(*session.Registry).Open(context.Background(), "", session.Meta{Title: "workflow", Workspace: "ws"})
	if err != nil {
		t.Fatalf("开会话失败: %v", err)
	}
	env := &workflowEnv{app: app, reg: reg, dir: dir, sub: &workflowFakeSubagent{},
		ctx: session.WithSession(context.Background(), sess), sess: sess}

	// echo:把 text 参数原样回显,用来验证值表替换真的把前一步结果递了进去。
	if _, err := reg.Register(tools.ToolDef{
		Name: "echo", Summary: "回显 text", Source: "workflow-test",
		Handler: func(_ context.Context, call tools.CallInfo) (tools.Result, error) {
			var args map[string]any
			_ = json.Unmarshal(call.Args, &args)
			return tools.Result{Status: tools.StatusOK,
				Content: []llm.Block{{Kind: llm.BlockText, Text: fmt.Sprint(args["text"])}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Register(tools.ToolDef{
		Name: "whoami", Summary: "回显内层调用看到的会话身份", Source: "workflow-test",
		Handler: func(_ context.Context, call tools.CallInfo) (tools.Result, error) {
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText,
				Text: "session=" + call.SessionID + " turn=" + call.TurnID + " id=" + call.ID}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	// boom:第一次失败、之后成功,用来验证 retry;boomRun 记录被调次数。
	if _, err := reg.Register(tools.ToolDef{
		Name: "boom", Summary: "第一次失败", Source: "workflow-test",
		Handler: func(_ context.Context, _ tools.CallInfo) (tools.Result, error) {
			env.boomRun++
			if env.boomRun == 1 && !env.boomOK {
				return tools.Result{Status: tools.StatusError,
					Content: []llm.Block{{Kind: llm.BlockText, Text: "第一次失败"}}}, nil
			}
			return tools.Result{Status: tools.StatusOK,
				Content: []llm.Block{{Kind: llm.BlockText, Text: "好了"}}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	rawSub, err := app.Root().Service("subagent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawSub.(*subagent.Registry).Register(env.sub); err != nil {
		t.Fatal(err)
	}

	manifest, err := plugin.Load("../../plugins/tool/workflow-helper")
	if err != nil {
		t.Fatalf("读取 workflow-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 workflow-helper 失败: %v", err)
	}
	// 子代理档案名对齐测试里的假后端。
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{"agent": "fake"}))
	if err != nil {
		t.Fatalf("挂载 workflow-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("workflow-helper 未就绪: %v", err)
	}
	return env
}

// writeWorkflow 把定义写进工作区 workflows/<name>.json(定义是数据,测试只写文件)。
func (e *workflowEnv) writeWorkflow(t *testing.T, name, body string) {
	t.Helper()
	dir := filepath.Join(e.dir, "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *workflowEnv) call(t *testing.T, name string, args map[string]any) tools.Result {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	// 与真实执行链一致:ctx 带父会话,CallInfo 带会话/轮次/步骤身份
	// (子代理委派与审批归因都靠这三个字段)。
	res, err := e.reg.Invoke(e.ctx, tools.CallInfo{
		ID: "c-" + name, Name: name, Args: data,
		SessionID: e.sess.ID(), TurnID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	return res
}

func textOf(res tools.Result) string {
	var b strings.Builder
	for _, blk := range res.Content {
		b.WriteString(blk.Text)
	}
	return b.String()
}

// TestJSWorkflowListShowRun 覆盖三步流程:工具 → 条件跳过 → 子代理,
// 并断言值表替换确实把前一步结果递给了下一步。
func TestJSWorkflowListShowRun(t *testing.T) {
	env := mountWorkflowHelper(t)
	env.writeWorkflow(t, "demo", `{
  "workflow": "demo",
  "description": "演示流程",
  "steps": [
    {"id": "read", "tool": "whoami", "args": {}},
    {"id": "skipped", "tool": "echo", "args": {"text": "不该跑"}, "when": "$.read.ok == false"},
    {"id": "think", "tool": "echo", "args": {"text": "$.read.text"}}
  ]
}`)

	list := textOf(env.call(t, "workflow_list", map[string]any{}))
	if !strings.Contains(list, "demo") || !strings.Contains(list, "演示流程") {
		t.Fatalf("workflow_list 没列出流程: %q", list)
	}

	show := textOf(env.call(t, "workflow_show", map[string]any{"name": "demo"}))
	for _, want := range []string{"read", "tool:whoami", "when $.read.ok == false"} {
		if !strings.Contains(show, want) {
			t.Fatalf("workflow_show 缺 %q: %q", want, show)
		}
	}

	res := env.call(t, "workflow_run", map[string]any{"name": "demo"})
	if res.Status != tools.StatusOK {
		t.Fatalf("流程应成功,得到 %s: %s", res.Status, textOf(res))
	}
	text := textOf(res)
	for _, want := range []string{"跑完了", "read(ok)", "skipped(跳过)", "think(ok)", "session="} {
		if !strings.Contains(text, want) {
			t.Fatalf("结果缺 %q:\n%s", want, text)
		}
	}
	// 值表替换:think 的 args 来自 read 的 text。
	if strings.Contains(text, "session= turn=") || !strings.Contains(text, "turn=t1") {
		t.Fatalf("内层工具应看到会话身份:\n%s", text)
	}
	// 被 when 跳过的那一步不能真的执行(否则条件形同虚设)。
	if strings.Contains(text, "不该跑") {
		t.Fatalf("when 为假的步骤被执行了:\n%s", text)
	}
}

// TestJSWorkflowRetryAndFailure 覆盖重试与「失败即停」:退避为 0 时不 sleep,
// 失败步之后的步骤不得执行。
func TestJSWorkflowRetryAndFailure(t *testing.T) {
	env := mountWorkflowHelper(t)
	env.writeWorkflow(t, "retry", `{
  "workflow": "retry",
  "steps": [
    {"id": "flaky", "tool": "boom", "retry": {"max": 1}},
    {"id": "after", "tool": "echo", "args": {"text": "$.flaky.status"}}
  ]
}`)

	res := env.call(t, "workflow_run", map[string]any{"name": "retry"})
	if res.Status != tools.StatusOK {
		t.Fatalf("重试后应成功: %s", textOf(res))
	}
	text := textOf(res)
	if !strings.Contains(text, "flaky(ok)") || !strings.Contains(text, "after(ok)") {
		t.Fatalf("两步都应完成:\n%s", text)
	}
	if env.boomRun != 2 {
		t.Fatalf("boom 应被调 2 次(1 次失败 + 1 次成功),实际 %d", env.boomRun)
	}
	if !strings.Contains(text, "after(ok)\n  ok") {
		t.Fatalf("after 应拿到 flaky 的 status:\n%s", text)
	}
}

// TestJSWorkflowResume 覆盖续跑:同 runId 的检查点跳过已完成步骤,
// 只重跑失败那一步;runId 必须原样回报给模型。
func TestJSWorkflowResume(t *testing.T) {
	env := mountWorkflowHelper(t)
	env.writeWorkflow(t, "resume", `{
  "workflow": "resume",
  "steps": [
    {"id": "one", "tool": "echo", "args": {"text": "a"}},
    {"id": "two", "tool": "boom"}
  ]
}`)
	// boom 第一次必失败,先让这次运行真的失败并留下检查点。
	res := env.call(t, "workflow_run", map[string]any{"name": "resume", "runId": "r1"})
	if res.Status != tools.StatusError {
		t.Fatalf("第一次运行应失败,得到 %s: %s", res.Status, textOf(res))
	}
	if !strings.Contains(textOf(res), "中途失败") || !strings.Contains(textOf(res), "two") {
		t.Fatalf("失败结果应说明哪一步失败:\n%s", textOf(res))
	}

	env.boomOK = true
	res2 := env.call(t, "workflow_run", map[string]any{"name": "resume", "runId": "r1", "resume": true})
	if res2.Status != tools.StatusOK {
		t.Fatalf("续跑应成功: %s", textOf(res2))
	}
	if !strings.Contains(textOf(res2), "one(ok)") || !strings.Contains(textOf(res2), "two(ok)") {
		t.Fatalf("续跑结果应包含已完成的 one 与重跑的 two:\n%s", textOf(res2))
	}
	if env.boomRun != 2 {
		t.Fatalf("one 不应重跑(two 共 2 次调用),实际 boomRun=%d", env.boomRun)
	}
}

// TestJSWorkflowAgentStep 覆盖 agent 步骤:子代理委派要能拿到父会话身份
// (它只能由工具调用发起),因此这里单独跑一条只有子代理步骤的流程。
func TestJSWorkflowAgentStep(t *testing.T) {
	env := mountWorkflowHelper(t)
	env.writeWorkflow(t, "agent", `{
  "workflow": "agent",
  "steps": [
    {"id": "think", "agent": {"prompt": "检查代码"}}
  ]
}`)
	res := env.call(t, "workflow_run", map[string]any{"name": "agent"})
	if res.Status != tools.StatusOK {
		t.Fatalf("子代理步骤应成功: %s", textOf(res))
	}
	if !strings.Contains(textOf(res), "子代理摘要: 检查代码") {
		t.Fatalf("应拿到子代理摘要:\n%s", textOf(res))
	}
	if len(env.sub.prompts) != 1 || env.sub.prompts[0] != "检查代码" {
		t.Fatalf("子代理 prompt 不符: %+v", env.sub.prompts)
	}
}
