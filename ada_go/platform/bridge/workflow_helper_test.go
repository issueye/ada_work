package bridge_test

// 机器人任务编排(workflow-helper):把「派给谁、做什么、先做哪个」写成数据,
// 一次跑完并把每一步的结果拿回来。
//
// 这三个用例守的是编排语义:派活、值表替换(上一步结果进下一步任务说明)、
// when 跳过、重试、续跑。执行走宿主的 team.assign(与 team-helper 同一套),
// 所以这里用假宿主记录每次派活的目标与说明。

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
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// fakeOrchestrationHost 记录每次 team.assign 的目标与任务说明,并可控制成败。
type fakeOrchestrationHost struct {
	caps   rpc.Capabilities
	calls  []map[string]any
	failTo string // 非空时:派给它的任务第一次返回 failed
	failed bool
	nextID int
}

func (f *fakeOrchestrationHost) Capabilities() rpc.Capabilities { return f.caps }

func (f *fakeOrchestrationHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}

func (f *fakeOrchestrationHost) WriteTextFile(context.Context, string, string, string) error {
	return nil
}

func (f *fakeOrchestrationHost) Invoke(_ context.Context, _ string, method string, params map[string]any, out any) error {
	if method == "team.info" {
		data, err := json.Marshal(map[string]any{"members": []map[string]any{
			{"botId": 2, "name": "小B"}, {"botId": 3, "name": "小C"},
		}})
		if err != nil {
			return err
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		switch target := out.(type) {
		case *map[string]any:
			*target = m
		case *any:
			*target = m
		default:
			return fmt.Errorf("fake host 不支持的 out 类型 %T", out)
		}
		return nil
	}
	if method != "team.assign" {
		return fmt.Errorf("假宿主不认识方法 %q", method)
	}
	f.calls = append(f.calls, params)
	f.nextID++
	status := "done"
	to := fmt.Sprint(params["to"])
	if f.failTo != "" && to == f.failTo && !f.failed {
		f.failed = true
		status = "failed"
	}
	payload := map[string]any{
		"id": f.nextID, "botId": 2, "title": params["title"], "status": status,
		"result": "任务结果: " + fmt.Sprint(params["brief"]),
		"error":  "成员执行失败",
	}
	if status == "done" {
		delete(payload, "error")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	// 宿主把结果交给 ada:host.invoke 的方式是往 out 指针里写 JSON;这里直接写进
	// map 结构与宿主实现保持同形。
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	switch target := out.(type) {
	case *map[string]any:
		*target = m
	case *any:
		*target = m
	default:
		return fmt.Errorf("fake host 不支持的 out 类型 %T", out)
	}
	return nil
}

type orchestrationEnv struct {
	reg  *seamtools.Registry
	host *fakeOrchestrationHost
	dir  string
	ctx  context.Context
	sess session.Session
}

func mountOrchestrationHelper(t *testing.T) *orchestrationEnv {
	t.Helper()
	dir := t.TempDir()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	mountBuiltin(t, app, "seam-host", nil)

	reg, err := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeOrchestrationHost{}
	hostReg, err := kernel.Service[*rpc.Registry](app.Root(), rpc.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hostReg.Set(fake); err != nil {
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
	f, err := app.Plugin(p, kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 workflow-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("workflow-helper 未就绪: %v", err)
	}
	sess, err := kernel.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	s, oerr := sess.Open(context.Background(), "", session.Meta{Title: "编排", Workspace: "ws"})
	if oerr != nil {
		t.Fatalf("开会话失败: %v", oerr)
	}
	return &orchestrationEnv{
		reg: reg, host: fake, dir: dir, sess: s,
		ctx: session.WithSession(context.Background(), s),
	}
}

func (e *orchestrationEnv) writeFlow(t *testing.T, name, body string) {
	t.Helper()
	dir := filepath.Join(e.dir, "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *orchestrationEnv) call(t *testing.T, name string, args map[string]any) seamtools.Result {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	// 派活走宿主,宿主按「发起这次工具调用的会话」归属任务,所以这里要带身份。
	res, err := e.reg.Invoke(e.ctx, seamtools.CallInfo{
		ID: "c-" + name, Name: name, Args: data,
		SessionID: e.sess.ID(), TurnID: "t1", StepID: "s1",
	})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	return res
}

func orchestrationText(res seamtools.Result) string {
	var b strings.Builder
	for _, blk := range res.Content {
		b.WriteString(blk.Text)
	}
	return b.String()
}

// TestJSOrchestrationAssignsInOrder 覆盖「派给谁 + 做什么 + 上一步结果进下一步说明」。
func TestJSOrchestrationAssignsInOrder(t *testing.T) {
	env := mountOrchestrationHelper(t)
	env.writeFlow(t, "ship", `{
  "workflow": "ship",
  "description": "两个人接力",
  "steps": [
    {"id": "api", "bot": "小B", "task": "补登录接口"},
    {"id": "ui", "bot": "小C", "task": "接 $.api.result 做页面"},
    {"id": "skip", "bot": "小C", "task": "不该派", "when": "$.api.status == \"failed\""}
  ]
}`)

	list := orchestrationText(env.call(t, "workflow_list", map[string]any{}))
	if !strings.Contains(list, "ship") || !strings.Contains(list, "两个人接力") {
		t.Fatalf("workflow_list 没列出编排: %q", list)
	}

	show := orchestrationText(env.call(t, "workflow_show", map[string]any{"name": "ship"}))
	for _, want := range []string{"api", "bot:小B", "补登录接口"} {
		if !strings.Contains(show, want) {
			t.Fatalf("workflow_show 缺 %q:\n%s", want, show)
		}
	}

	res := env.call(t, "workflow_run", map[string]any{"name": "ship"})
	text := orchestrationText(res)
	if len(env.host.calls) != 2 {
		t.Fatalf("应派活 2 次(when 为真的 skip 才跳过),实际 %d: %s", len(env.host.calls), text)
	}
	if env.host.calls[0]["to"] != float64(2) || env.host.calls[0]["brief"] != "补登录接口" {
		t.Fatalf("第一次派活不对: %+v", env.host.calls[0])
	}
	// 值表替换:第二步的任务说明里应带上第一步的结果文本。
	brief := fmt.Sprint(env.host.calls[1]["brief"])
	if !strings.Contains(brief, "任务结果: 补登录接口") {
		t.Fatalf("第二步说明没拿到上一步结果: %q", brief)
	}
	if res.Status != seamtools.StatusOK {
		t.Fatalf("编排应成功,得到 %s:\n%s", res.Status, text)
	}
	if !strings.Contains(text, "跑完了") || !strings.Contains(text, "api(done)") {
		t.Fatalf("结果文案不符:\n%s", text)
	}
}

// TestJSOrchestrationRetryAndResume 覆盖重试与续跑:失败的那一步重试一次成功,
// 同 runId 续跑时已完成的步骤不再重派。
func TestJSOrchestrationRetryAndResume(t *testing.T) {
	env := mountOrchestrationHelper(t)
	env.host.failTo = "2"
	env.writeFlow(t, "flaky", `{
  "workflow": "flaky",
  "steps": [
    {"id": "one", "bot": "小B", "task": "第一步", "retry": {"max": 1}},
    {"id": "two", "bot": "小C", "task": "第二步"}
  ]
}`)
	res := env.call(t, "workflow_run", map[string]any{"name": "flaky", "runId": "r1"})
	text := orchestrationText(res)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("重试后应成功: %s", text)
	}
	// 小B 失败一次 + 成功一次 = 2 次派活;小C 1 次。
	if len(env.host.calls) != 3 {
		t.Fatalf("应派活 3 次,实际 %d", len(env.host.calls))
	}
	if !strings.Contains(text, "one(done)") {
		t.Fatalf("重试后的步骤应记为 done:\n%s", text)
	}
}

// TestJSOrchestrationResumeSkipsCompleted 覆盖「第 30 步失败、修完接着跑」。
func TestJSOrchestrationResumeSkipsCompleted(t *testing.T) {
	env := mountOrchestrationHelper(t)
	env.writeFlow(t, "resume", `{
  "workflow": "resume",
  "steps": [
    {"id": "one", "bot": "小B", "task": "先做"},
    {"id": "two", "bot": "小C", "task": "再做"}
  ]
}`)
	env.host.failTo = "3"
	res := env.call(t, "workflow_run", map[string]any{"name": "resume", "runId": "r2"})
	if res.Status != seamtools.StatusError {
		t.Fatalf("第一次应失败: %s", orchestrationText(res))
	}
	if !strings.Contains(orchestrationText(res), "two(failed)") {
		t.Fatalf("失败结果应指出哪一步:\n%s", orchestrationText(res))
	}

	env.host.failTo = "" // 修好了,续跑
	before := len(env.host.calls)
	res2 := env.call(t, "workflow_run", map[string]any{"name": "resume", "runId": "r2", "resume": true})
	if res2.Status != seamtools.StatusOK {
		t.Fatalf("续跑应成功: %s", orchestrationText(res2))
	}
	// 续跑只重派失败的那一步,已经完成的 one 不再派。
	if len(env.host.calls)-before != 1 {
		t.Fatalf("续跑应只派 1 次,实际多派 %d 次", len(env.host.calls)-before)
	}
	if !strings.Contains(orchestrationText(res2), "one(done)") {
		t.Fatalf("续跑结果应包含已完成的 one:\n%s", orchestrationText(res2))
	}
}
