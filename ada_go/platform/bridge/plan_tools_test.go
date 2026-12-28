package bridge_test

// plan 工具已迁到 TS(plugins/core/plan/plugin.ts):参数、文本与事件语义
// 必须和旧 Go 实现一致。这里守住 set/update/show、边界错误与「无会话上下文拒绝」。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestJSPlanTools(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountOK(t, app, session.Plugin(), nil)
	mountOK(t, app, memory.Plugin(), nil)
	mountOK(t, app, seamtools.Plugin(), nil)

	manifest, err := plugin.Load("../../plugins/core/plan")
	if err != nil {
		t.Fatalf("读取 plan 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	bp, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 plan 插件失败: %v", err)
	}
	mountReadyOK(t, app, bp, nil)

	reg := kernaltest.Service[*seamtools.Registry](t, app, "tools")
	sessions := kernaltest.Service[*session.Registry](t, app, "session")
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "plan-ts"})
	kernaltest.NoErr(t, err)
	ctx := session.WithSession(context.Background(), sess)

	call := func(name, args string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{
			Name: name, SessionID: sess.ID(), Args: json.RawMessage(args),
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

	// 还没有计划时,show 给一句明确文案而不是错误。
	if got := text(call("plan_show", `{}`)); got != "当前没有计划" {
		t.Fatalf("空计划 show 文案不对: %q", got)
	}

	res := call("plan_set", `{"title":"发布","steps":[{"content":"写代码","briefRefs":["a1","D1"]},{"content":"跑测试","priority":"high","briefRefs":["A2"]}]}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("plan_set 失败: %+v", res)
	}
	got := text(res)
	for _, want := range []string{"# 当前计划: 发布", "1. [ ] 写代码", "契约: A1,D1", "id: s1", "2. [ ] 跑测试 (high)", "契约: A2", "id: s2"} {
		if !strings.Contains(got, want) {
			t.Fatalf("plan_set 文本缺少 %q:\n%s", want, got)
		}
	}

	res = call("plan_update", `{"index":1,"status":"completed"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "1. [x] 写代码") {
		t.Fatalf("plan_update 结果不对: %+v", res)
	}

	// 批C:按稳定 id 更新(重排后仍准);不存在的 id 明确报错。
	res = call("plan_set", `{"title":"发布","steps":[{"content":"跑测试","briefRefs":["A2"]},{"content":"写代码","status":"completed","briefRefs":["A1","D1"]}]}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "1. [ ] 跑测试") ||
		!strings.Contains(text(res), "id: s2") || !strings.Contains(text(res), "id: s1") {
		t.Fatalf("重排后步 id 应按内容继承: %+v %s", res, text(res))
	}
	res = call("plan_update", `{"id":"s2","status":"completed","evidence":"go test 通过"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "1. [x] 跑测试") ||
		!strings.Contains(text(res), "证据: go test 通过") {
		t.Fatalf("按 id 更新结果不对: %+v %s", res, text(res))
	}
	res = call("plan_update", `{"id":"s9","status":"completed"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "s9") {
		t.Fatalf("不存在的 id 应报错: %+v %s", res, text(res))
	}

	// show 返回同一份计划。
	if got := text(call("plan_show", `{}`)); !strings.Contains(got, "1. [x] 跑测试") {
		t.Fatalf("plan_show 没有读到最新计划:\n%s", got)
	}

	// 边界:越界 index 是工具错误;非法 status 在 schema 层就被拒(与旧 Go 版同一份
	// schema,枚举校验先于 handler)。
	res = call("plan_update", `{"index":9,"status":"pending"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "index 超出范围: 9(共 2 步)") {
		t.Fatalf("越界 index 应报错: %+v", res)
	}
	res = call("plan_update", `{"index":1,"status":"bogus"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(strings.ToLower(text(res)), "status") {
		t.Fatalf("非法 status 应被拒绝: %+v", res)
	}

	// 没有会话上下文时必须拒绝,不能写到任意会话。
	res, err = reg.Invoke(context.Background(), seamtools.CallInfo{Name: "plan_show", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "会话") {
		t.Fatalf("缺少会话上下文应失败: %+v", res)
	}

	// brief_amend(批 G):无契约会话报错;带契约投影的会话可
	// supersede,新 id 返回给模型改关联,事件落 plugin:brief/amended。
	res = call("brief_amend", `{"section":"acceptance","text":"新验收","reason":"补充"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(text(res), "没有任务契约") {
		t.Fatalf("无契约 brief_amend 应报错: %+v %s", res, text(res))
	}
	briefSess, err := sessions.Open(context.Background(), "", session.Meta{
		Title: "brief", ExecMode: "robot",
		Brief: &session.BriefInfo{Goal: "修托盘", Kind: "change",
			Acceptance: []session.BriefItem{{ID: "A1", Text: "覆盖目标"}, {ID: "A2", Text: "测试通过", Kind: "validation"}}},
	})
	kernaltest.NoErr(t, err)
	bctx := session.WithSession(context.Background(), briefSess)
	res, err = reg.Invoke(bctx, seamtools.CallInfo{Name: "brief_amend", SessionID: briefSess.ID(),
		Args: json.RawMessage(`{"section":"acceptance","text":"ada_chat 测试通过","supersedes":"A2","reason":"收窄范围"}`)})
	if err != nil || res.Status != seamtools.StatusOK ||
		!strings.Contains(text(res), "新增 A3") || !strings.Contains(text(res), "取代 A2") {
		t.Fatalf("brief_amend 应成功并返回新 id: %+v %s err=%v", res, text(res), err)
	}
	res, err = reg.Invoke(bctx, seamtools.CallInfo{Name: "brief_amend", SessionID: briefSess.ID(),
		Args: json.RawMessage(`{"section":"acceptance","text":"","supersedes":"A1","reason":"删验收"}`)})
	if err != nil || res.Status != seamtools.StatusError {
		t.Fatalf("删验收式修订应被拒: %+v %s err=%v", res, text(res), err)
	}
	bevents, err := briefSess.Events(0, 0)
	kernaltest.NoErr(t, err)
	amendEvents, rejectedEvents := 0, 0
	for _, ev := range bevents {
		if ev.Type != session.EventBriefAmended {
			continue
		}
		amendEvents++
		if ev.Source != session.BriefAmendSource {
			t.Fatalf("修订事件来源应为 %s: %+v", session.BriefAmendSource, ev)
		}
		var rec session.BriefAmendment
		if json.Unmarshal(ev.Data, &rec) == nil && rec.Rejected != "" {
			rejectedEvents++
		}
	}
	// 成功修订 1 条 + 被拒尝试留痕 1 条(评审中 8:删验收式
	// 修订报错且写 Rejected 事件进汇报风险)。
	if amendEvents != 2 || rejectedEvents != 1 {
		t.Fatalf("修订事件应为成功+被拒留痕各一条: 共 %d 被拒 %d", amendEvents, rejectedEvents)
	}

	// 每次 set/update 各写一条计划事件(与旧实现一致):set、按序号
	// update、重排 set、按 id update 共四条,失败的按 id 更新不写。
	events, err := sess.Events(0, 0)
	kernaltest.NoErr(t, err)
	planEvents := 0
	for _, ev := range events {
		if ev.Type == planseam.EventUpdated {
			planEvents++
		}
	}
	if planEvents != 4 {
		t.Fatalf("set/update 应各写一条计划事件,实际 %d", planEvents)
	}
}
