package robotdispatch

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// fakeControl 模拟 agent-control 的 session.list 只读查询。
type fakeControl struct {
	mu       sync.Mutex
	sessions []control.SessionInfo
	calls    int
}

func (f *fakeControl) Invoke(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	if method != control.MethodSessionList {
		return nil, control.Unimplemented("fakeControl 不支持 " + method)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return json.Marshal(f.sessions)
}

func (f *fakeControl) setMode(sessionID, execMode, kind string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.sessions {
		if f.sessions[i].ID == sessionID {
			f.sessions[i].ExecMode = execMode
			f.sessions[i].Kind = kind
		}
	}
}

func mountDispatch(t *testing.T, cfg map[string]any, infos []control.SessionInfo, withControl bool) (*kernaltest.App, *fakeControl) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	ctx := context.Background()
	fc := &fakeControl{sessions: infos}
	if withControl {
		prov := contract.Func("fake-control-provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			_, err := ctx.Provide("control", control.Invoker(fc))
			return nil, err
		}).WithProvide("control")
		kernaltest.MountReady(t, ctx, app, prov, nil)
	}
	kernaltest.MountReady(t, ctx, app, Plugin(), cfg)
	return app, fc
}

func emitWaterfallRequest(t *testing.T, app *kernaltest.App, sessionID, turnID string) *llm.Request {
	t.Helper()
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "system-head"}}},
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "用户问题"}}},
	}
	req := &llm.Request{
		Model: "test-model", SessionID: sessionID, TurnID: turnID, StepID: turnID + "/step-1",
		Messages: msgs, Tools: []llm.ToolSchema{{Name: "declare_short_task"}, {Name: "subagent"}, {Name: "read_file"}},
	}
	v, err := app.Root().Waterfall(context.Background(), llm.EventRequest, req)
	if err != nil {
		t.Fatalf("llm/request waterfall 失败: %v", err)
	}
	got, ok := v.(*llm.Request)
	if !ok || got == nil {
		t.Fatalf("waterfall 返回类型异常: %T", v)
	}
	return got
}

func lastMessageText(req *llm.Request) string {
	if req == nil || len(req.Messages) == 0 {
		return ""
	}
	m := req.Messages[len(req.Messages)-1]
	var b strings.Builder
	for _, blk := range m.Content {
		b.WriteString(blk.Text)
	}
	return b.String()
}

func emitToolDone(app *kernaltest.App, sessionID, turnID, callID, name string) {
	app.Root().EmitContext(context.Background(), tools.EventResult, map[string]any{
		"call":   tools.CallInfo{ID: callID, Name: name, SessionID: sessionID, TurnID: turnID},
		"result": tools.Result{Status: tools.StatusOK},
	})
}

func collectReports(app *kernaltest.App) func() []control.Update {
	var mu sync.Mutex
	list := []control.Update{}
	app.Root().On(control.EventUpdate, func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) > 0 {
			if u, ok := args[0].(control.Update); ok {
				mu.Lock()
				list = append(list, u)
				mu.Unlock()
			}
		}
		return nil, nil
	})
	return func() []control.Update {
		mu.Lock()
		defer mu.Unlock()
		return append([]control.Update(nil), list...)
	}
}

func TestGuidanceInjectedOnlyForRobotMainAndSide(t *testing.T) {
	infos := []control.SessionInfo{
		{ID: "s-main", ExecMode: "robot", Kind: "main"},
		{ID: "s-side", ExecMode: "robot", Kind: "side"},
		{ID: "s-agent", ExecMode: "agent", Kind: "main"},
		{ID: "s-task", ExecMode: "robot", Kind: "task"},
		{ID: "s-sub", ExecMode: "", Kind: ""},
	}
	app, _ := mountDispatch(t, nil, infos, true)
	for _, sid := range []string{"s-main", "s-side"} {
		req := emitWaterfallRequest(t, app, sid, "turn-1")
		tail := lastMessageText(req)
		for _, want := range []string{
			"【主会话快速派发纪律】", "只做任务管理与派发", "简单问答", "async=true",
			"先给出计划和方向", "不要等计划", "派发失败不要自己下场", "不编造计划",
			"派发前最多 2 个只读工具摸现状", "超过即派发", "把未知写进派发 prompt 让子代理摸", "探索本身就是子代理的活",
			"默认工具面只有派发/计划/问答汇报/只读速查", "写文件/shell/tool_exec 不在默认面",
			"declare_short_task", "展开只限本轮", "本轮已展开直做", "3 步", "20 秒",
		} {
			if !strings.Contains(tail, want) {
				t.Fatalf("会话 %s 派发纪律缺要点 %q:\n%s", sid, want, tail)
			}
		}
		// 前缀与 system/tools 不动。
		if req.Messages[0].Content[0].Text != "system-head" || req.Messages[1].Content[0].Text != "用户问题" || len(req.Tools) != 3 {
			t.Fatalf("会话 %s 原消息前缀或 tools 被改写: %+v", sid, req.Messages)
		}
	}
	for _, sid := range []string{"s-agent", "s-task", "s-sub"} {
		req := emitWaterfallRequest(t, app, sid, "turn-1")
		if len(req.Messages) != 2 {
			t.Fatalf("非机器人主轮会话 %s 不应注入纪律,消息数=%d", sid, len(req.Messages))
		}
	}
	// injectGuidance 关闭时不注入常驻纪律。
	app2, _ := mountDispatch(t, map[string]any{"injectGuidance": false}, infos, true)
	if req := emitWaterfallRequest(t, app2, "s-main", "turn-1"); len(req.Messages) != 2 {
		t.Fatal("injectGuidance=false 不应注入纪律文本")
	}
}

func TestSoftGateStepThresholdCountingAndCap(t *testing.T) {
	infos := []control.SessionInfo{{ID: "s1", ExecMode: "robot", Kind: "main"}}
	app, _ := mountDispatch(t, nil, infos, true)
	reports := collectReports(app)

	// 2 个普通工具 + 派发 + 声明展开 + 重复 callId:非子代理工具仍只有 2 个。
	emitToolDone(app, "s1", "turn-1", "c1", "read_file")
	emitToolDone(app, "s1", "turn-1", "c1", "read_file") // 重复 id 去重
	emitToolDone(app, "s1", "turn-1", "c2", "grep")
	emitToolDone(app, "s1", "turn-1", "sub1", "subagent")
	emitToolDone(app, "s1", "turn-1", "decl1", "declare_short_task")
	r1 := emitWaterfallRequest(t, app, "s1", "turn-1")
	if strings.Contains(lastMessageText(r1), "【转后台】") || len(reports()) != 0 {
		t.Fatalf("未达 3 步不应触发转后台: reports=%d tail=%s", len(reports()), lastMessageText(r1))
	}

	// 第 3 个非子代理工具触发第 1 档。
	emitToolDone(app, "s1", "turn-1", "c3", "read_file")
	r2 := emitWaterfallRequest(t, app, "s1", "turn-1")
	tail := lastMessageText(r2)
	for _, want := range []string{"【转后台】", "已跑 3 个非子代理工具", "async=true", "短任务直做", "declare_short_task"} {
		if !strings.Contains(tail, want) {
			t.Fatalf("第 1 档提醒缺 %q: %s", want, tail)
		}
	}
	for _, banned := range []string{"剩余只是收尾", "就直接收尾"} {
		if strings.Contains(tail, banned) {
			t.Fatalf("提醒不应留收尾台阶 %q: %s", banned, tail)
		}
	}
	rep := reports()
	if len(rep) != 1 || rep[0].Kind != control.UpdateContext || rep[0].SessionID != "s1" {
		t.Fatalf("应上报一次 context/injected: %+v", rep)
	}
	var in control.ContextInjected
	if err := json.Unmarshal(rep[0].Data, &in); err != nil || in.Source != "转后台" || !strings.Contains(in.Text, "已跑 3 个非子代理工具") {
		t.Fatalf("上报载荷不符: %+v err=%v", in, err)
	}

	// 下一步没有新增工具:提醒仍在请求里,但不重复上报界面。
	r3 := emitWaterfallRequest(t, app, "s1", "turn-1")
	if !strings.Contains(lastMessageText(r3), "【转后台】") || len(reports()) != 1 {
		t.Fatalf("后续步应继续带提醒但不重复上报: reports=%d", len(reports()))
	}

	// 达 6 步触发第 2 档强提醒;继续堆步数也不超过 2 档上限。
	for i := 4; i <= 6; i++ {
		emitToolDone(app, "s1", "turn-1", string(rune('a'+i)), "read_file")
	}
	r4 := emitWaterfallRequest(t, app, "s1", "turn-1")
	if tail := lastMessageText(r4); !strings.Contains(tail, "【转后台 · 再次提醒】") {
		t.Fatalf("6 步应触发再次提醒: %s", tail)
	}
	for i := 7; i <= 12; i++ {
		emitToolDone(app, "s1", "turn-1", string(rune('a'+i)), "read_file")
	}
	emitWaterfallRequest(t, app, "s1", "turn-1")
	if got := len(reports()); got != 2 {
		t.Fatalf("同一轮软提醒最多 2 次上报,实际 %d", got)
	}

	// 任务会话即便工具多也不触发软闸(它的 Meta.ExecMode 被钉 agent,即便 robot 也排除)。
	infos = append(infos, control.SessionInfo{ID: "s-task", ExecMode: "robot", Kind: "task"})
	app2, _ := mountDispatch(t, nil, infos, true)
	reports2 := collectReports(app2)
	for i := 0; i < 10; i++ {
		emitToolDone(app2, "s-task", "turn-9", string(rune('a'+i)), "run_shell")
	}
	if req := emitWaterfallRequest(t, app2, "s-task", "turn-9"); strings.Contains(lastMessageText(req), "转后台") || len(reports2()) != 0 {
		t.Fatal("任务会话不应注入转后台提醒")
	}

	// turn-end 后新一轮状态重置:同会话新 turnId 不继承上轮步数与提醒。
	app.Root().EmitContext(context.Background(), seamagent.EventTurnEnd, seamagent.TurnEndEvent{SessionID: "s1", TurnID: "turn-1", State: "done"})
	rNew := emitWaterfallRequest(t, app, "s1", "turn-2")
	if strings.Contains(lastMessageText(rNew), "【转后台】") {
		t.Fatalf("新轮不应继承上一轮提醒: %s", lastMessageText(rNew))
	}
}

func TestTimeGateTiersAndDisabledGates(t *testing.T) {
	clock := time.Unix(1000, 0)
	now := func() time.Time { return clock }
	tr := newTracker(config{StepThreshold: -1, TimeThresholdSeconds: 20}, now)
	var reported []string
	tr.onRemind = func(_, _, text string) { reported = append(reported, text) }

	// 首步请求在轮次开始即刻到达，建立本轮计时起点。
	tr.prepareRequest("s", "t1", true)
	clock = clock.Add(19 * time.Second)
	if txt := tr.prepareRequest("s", "t1", true); strings.Contains(txt, "【转后台】") {
		t.Fatalf("19 秒未达 20 秒闸: %s", txt)
	}
	clock = clock.Add(1 * time.Second) // 20 秒
	if txt := tr.prepareRequest("s", "t1", true); !strings.Contains(txt, "本轮已跑 0 个非子代理工具、已用时约 20 秒") {
		t.Fatalf("20 秒应触发第 1 档并点名时长: %s", txt)
	}
	clock = clock.Add(20 * time.Second) // 40 秒
	if txt := tr.prepareRequest("s", "t1", true); !strings.Contains(txt, "【转后台 · 再次提醒】") {
		t.Fatalf("40 秒应触发第 2 档: %s", txt)
	}
	clock = clock.Add(120 * time.Second)
	tr.prepareRequest("s", "t1", true)
	if len(reported) != 2 {
		t.Fatalf("纯时长闸同样最多 2 次提醒,实际 %d", len(reported))
	}

	// 软提醒整体关闭(maxReminders<0)或两闸皆关:只给纪律文本。
	clock = time.Unix(2000, 0)
	tr2 := newTracker(config{StepThreshold: 1, TimeThresholdSeconds: 1, MaxReminders: -1}, now)
	for i := 0; i < 5; i++ {
		tr2.observeTool("s", "t", string(rune('a'+i)), "run_shell")
	}
	clock = clock.Add(time.Minute)
	if txt := tr2.prepareRequest("s", "t", true); strings.Contains(txt, "【转后台】") || !strings.Contains(txt, "【主会话快速派发纪律】") {
		t.Fatalf("maxReminders<0 应只给纪律不给软提醒: %s", txt)
	}
	tr3 := newTracker(config{StepThreshold: -1, TimeThresholdSeconds: -1}, now)
	for i := 0; i < 20; i++ {
		tr3.observeTool("s", "t", string(rune('a'+i%26)), "run_shell")
	}
	if txt := tr3.prepareRequest("s", "t", true); strings.Contains(txt, "【转后台】") {
		t.Fatalf("两闸皆负应关闭软提醒: %s", txt)
	}
}

func TestModeCachePerTurnAndNoControlFallback(t *testing.T) {
	infos := []control.SessionInfo{{ID: "s1", ExecMode: "robot", Kind: "main"}}
	app, fc := mountDispatch(t, nil, infos, true)
	emitWaterfallRequest(t, app, "s1", "turn-1")
	emitToolDone(app, "s1", "turn-1", "c1", "read_file")
	emitWaterfallRequest(t, app, "s1", "turn-1")
	fc.mu.Lock()
	callsAfterOneTurn := fc.calls
	fc.mu.Unlock()
	if callsAfterOneTurn != 1 {
		t.Fatalf("同一 agent 轮内只应查一次 session.list,实际 %d", callsAfterOneTurn)
	}
	// 下一轮模式改为 agent:重新查表生效,不再注入。
	fc.setMode("s1", "agent", "main")
	if req := emitWaterfallRequest(t, app, "s1", "turn-2"); len(req.Messages) != 2 {
		t.Fatal("模式缓存应按轮失效,AGENT 新轮不应注入")
	}
	fc.mu.Lock()
	callsAfterSecond := fc.calls
	fc.mu.Unlock()
	if callsAfterSecond != 2 {
		t.Fatalf("新一轮应重查 session.list,累计 %d", callsAfterSecond)
	}

	// 无 control 服务:安静不注入,不报错不影响轮次。
	appNoCtl, _ := mountDispatch(t, nil, infos, false)
	if req := emitWaterfallRequest(t, appNoCtl, "s1", "turn-1"); len(req.Messages) != 2 {
		t.Fatal("无 control 服务时不应猜模式注入")
	}
}

func TestCrossJumpReportsLatestOnce(t *testing.T) {
	conf := config{StepThreshold: 1, TimeThresholdSeconds: 1, MaxReminders: 5}.normalize()
	now := time.Unix(100, 0)
	tr := newTracker(conf, func() time.Time { return now })
	var reported []string
	tr.onRemind = func(_, _, text string) { reported = append(reported, text) }
	// 首步请求建立计时起点后，一个长工具把时间一下推到 3 倍阈值:补齐第 1、2、3 档文本,但只上报最新一条。
	tr.prepareRequest("s", "t", true)
	now = now.Add(3 * time.Second)
	txt := tr.prepareRequest("s", "t", true)
	if !strings.Contains(txt, "【转后台】") || !strings.Contains(txt, "【转后台 · 再次提醒】") {
		t.Fatalf("跨档应带齐已达档位文本: %s", txt)
	}
	if len(reported) != 1 || reported[0] == "" || !strings.Contains(txt, reported[0]) {
		t.Fatalf("跨档只应上报最新一条提醒且与请求文本一致,实际 %+v", reported)
	}
}

// TestDispatchDoesNotPolluteMemoryRecallQuery 回归：memory-helper 以
// priority=120、post-next 语义取 lastUserText 作自动召回 query。dispatch
// 纪律若先于它追加为最后一条 user 消息，召回 query 会变成纪律样板文。
// 两种注册顺序下（优先级决定链序、与装配顺序无关）query 都必须是用户
// 原话，且纪律仍是最终请求的最后一条消息、召回块排在纪律之前。
func TestDispatchDoesNotPolluteMemoryRecallQuery(t *testing.T) {
	for _, memoryFirst := range []bool{false, true} {
		app := kernaltest.NewApp(t, kernaltest.Options{})
		ctx := context.Background()
		fc := &fakeControl{sessions: []control.SessionInfo{{ID: "s1", ExecMode: "robot", Kind: "main"}}}
		prov := contract.Func("fake-control-provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			_, err := ctx.Provide("control", control.Invoker(fc))
			return nil, err
		}).WithProvide("control")
		kernaltest.MountReady(t, ctx, app, prov, nil)

		var recallQuery string
		mountMemory := func() {
			// 复刻 memory-helper applyAutoRecall：post-next 后取最后一条
			// user 文本作 query，再把召回块追加到尾部。
			app.Root().OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
				out, err := next(input)
				if err != nil {
					return out, err
				}
				req, ok := out.(*llm.Request)
				if !ok || req == nil {
					return out, nil
				}
				for i := len(req.Messages) - 1; i >= 0; i-- {
					if req.Messages[i].Role != llm.RoleUser {
						continue
					}
					if txt := strings.TrimSpace(req.Messages[i].Text()); txt != "" {
						recallQuery = txt
						break
					}
				}
				req.Messages = append(req.Messages, llm.Message{
					Role:    llm.RoleUser,
					Content: []llm.Block{{Kind: llm.BlockText, Text: "【长期记忆】召回块"}},
				})
				return out, nil
			}, contract.WithPriority(120))
		}
		if memoryFirst {
			mountMemory()
			kernaltest.MountReady(t, ctx, app, Plugin(), nil)
		} else {
			kernaltest.MountReady(t, ctx, app, Plugin(), nil)
			mountMemory()
		}

		req := emitWaterfallRequest(t, app, "s1", "turn-1")
		if recallQuery != "用户问题" {
			t.Fatalf("memoryFirst=%v: 召回 query 应为用户原话,实际 %q", memoryFirst, recallQuery)
		}
		if tail := lastMessageText(req); !strings.Contains(tail, "【主会话快速派发纪律】") {
			t.Fatalf("memoryFirst=%v: 纪律仍应是最后一条消息: %s", memoryFirst, tail)
		}
		if n := len(req.Messages); n < 2 || !strings.Contains(req.Messages[n-2].Text(), "【长期记忆】") {
			t.Fatalf("memoryFirst=%v: 召回块应排在纪律之前: %+v", memoryFirst, req.Messages)
		}
	}
}

// TestDispatchGuidanceFaceMissingProjection 回归(批2):只停用
// robot-tool-face 时,派发纪律与转后台提醒不宣称不存在的收窄面、
// 不要求调不存在的 declare_short_task,明示降级改走正文说明;
// face 在场时文本与下沉前逐字一致。
func TestDispatchGuidanceFaceMissingProjection(t *testing.T) {
	conf := config{}.normalize()
	if got := conf.guidanceText(true); !strings.Contains(got, dispatchGuidance) {
		t.Fatalf("face 在场纪律应含原文:%s", got)
	}
	missing := conf.guidanceText(false)
	for _, want := range []string{
		"工具面未收窄", "robot-tool-face 未装载/已停用", "没有 declare_short_task",
		"不要调用不存在的工具", "先在正文说明为什么短",
	} {
		if !strings.Contains(missing, want) {
			t.Fatalf("face 缺失纪律缺 %q:%s", want, missing)
		}
	}
	for _, banned := range []string{
		"默认工具面只有派发/计划/问答汇报/只读速查",
		"写文件/shell/tool_exec 不在默认面",
		"先调 declare_short_task",
	} {
		if strings.Contains(missing, banned) {
			t.Fatalf("face 缺失纪律不应含 %q:%s", banned, missing)
		}
	}
	for tier := 1; tier <= 2; tier++ {
		r := reminderText(tier, 3, 20, conf, false)
		if strings.Contains(r, "先调 declare_short_task") ||
			!strings.Contains(r, "没有 declare_short_task") ||
			!strings.Contains(r, "正文说明") {
			t.Fatalf("tier=%d face 缺失提醒投影不对:%s", tier, r)
		}
		rp := reminderText(tier, 3, 20, conf, true)
		if !strings.Contains(rp, "declare_short_task") || strings.Contains(rp, "没有 declare_short_task") {
			t.Fatalf("tier=%d face 在场提醒应保留 declare 台阶:%s", tier, rp)
		}
	}
	// 判定只认请求工具面里的 declare_short_task。
	if facePresentInRequest(nil) || facePresentInRequest(&llm.Request{}) {
		t.Fatal("无工具面不应判 face 在场")
	}
	req := &llm.Request{Tools: []llm.ToolSchema{{Name: "read_file"}, {Name: "declare_short_task"}}}
	if !facePresentInRequest(req) {
		t.Fatal("工具面含 declare_short_task 应判 face 在场")
	}
	req.Tools = []llm.ToolSchema{{Name: "read_file"}, {Name: "write_file"}}
	if facePresentInRequest(req) {
		t.Fatal("完整面无 declare 不应判 face 在场")
	}
}

// TestExemptConsumeAndWrapupTurns 回归(批3):信箱消费轮(不要为汇报
// 开新任务)与到限收尾轮(不要调 subagent)不注入派发纪律、不计步、
// 不发转后台提醒;普通机器人轮照常注入。
func TestExemptConsumeAndWrapupTurns(t *testing.T) {
	infos := []control.SessionInfo{{ID: "s1", ExecMode: "robot", Kind: "main"}}
	app, _ := mountDispatch(t, nil, infos, true)
	reports := collectReports(app)
	prompts := map[string]string{
		"turn-consume": "【常驻记忆】块\n\n【信箱消费轮 · 核对汇报】后台结果已到达,全部核对汇报完就结束本轮,不要为汇报再开新任务。",
		"turn-wrapup":  "【收尾轮】上一轮已达单轮时长上限,现在强制收尾:不要调用任何探索/写入/shell/subagent 工具,只允许 plan_update 同步进度。",
	}
	for turnID, prompt := range prompts {
		req := &llm.Request{
			Model: "test-model", SessionID: "s1", TurnID: turnID,
			Messages: []llm.Message{
				{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "system-head"}}},
				{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: prompt}}},
			},
			Tools: []llm.ToolSchema{{Name: "declare_short_task"}, {Name: "subagent"}},
		}
		v, err := app.Root().Waterfall(context.Background(), llm.EventRequest, req)
		if err != nil {
			t.Fatalf("%s waterfall 失败: %v", turnID, err)
		}
		got := v.(*llm.Request)
		if len(got.Messages) != 2 || strings.Contains(lastMessageText(got), "快速派发纪律") {
			t.Fatalf("%s 豁免轮不应注入派发纪律: %v", turnID, got.Messages)
		}
		// 豁免轮跑再多工具也不触发转后台。
		for i := 0; i < 6; i++ {
			emitToolDone(app, "s1", turnID, string(rune('a'+i)), "read_file")
		}
		req2 := &llm.Request{
			Model: "test-model", SessionID: "s1", TurnID: turnID,
			Messages: []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: prompt}}},
				{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "核对中"}}},
			},
			Tools: []llm.ToolSchema{{Name: "declare_short_task"}, {Name: "subagent"}},
		}
		v, err = app.Root().Waterfall(context.Background(), llm.EventRequest, req2)
		if err != nil {
			t.Fatalf("%s 第二步 waterfall 失败: %v", turnID, err)
		}
		if tail := lastMessageText(v.(*llm.Request)); strings.Contains(tail, "转后台") || strings.Contains(tail, "快速派发纪律") {
			t.Fatalf("%s 豁免轮后续步不应注入纪律/提醒: %s", turnID, tail)
		}
	}
	if len(reports()) != 0 {
		t.Fatalf("豁免轮不应上报转后台: %+v", reports())
	}
	// 普通轮不受影响。
	if tail := lastMessageText(emitWaterfallRequest(t, app, "s1", "turn-normal")); !strings.Contains(tail, "【主会话快速派发纪律】") {
		t.Fatalf("普通机器人轮应照常注入纪律: %s", tail)
	}
}

// TestModeLookupUnknownRetriesNextStep 回归(批3):模式查询首次失败
// (会话不在表内/控制服务暂不可用)不把整轮判死——未知不缓存,
// 会话出现后下一步恢复注入。
func TestModeLookupUnknownRetriesNextStep(t *testing.T) {
	app, fc := mountDispatch(t, nil, nil, true)
	if req := emitWaterfallRequest(t, app, "s-late", "turn-1"); len(req.Messages) != 2 {
		t.Fatal("会话不在表内时不应猜模式注入")
	}
	fc.mu.Lock()
	fc.sessions = append(fc.sessions, control.SessionInfo{ID: "s-late", ExecMode: "robot", Kind: "main"})
	fc.mu.Unlock()
	if tail := lastMessageText(emitWaterfallRequest(t, app, "s-late", "turn-1")); !strings.Contains(tail, "【主会话快速派发纪律】") {
		t.Fatalf("未知判定不应缓存整轮,会话出现后应恢复注入: %s", tail)
	}
}

// TestObserveToolStepDedupKey 回归(批3):去重键 callID+stepID——
// tool_exec 内外层同键只计一步,后续步复用 callID 照常计。
func TestObserveToolStepDedupKey(t *testing.T) {
	tr := newTracker(config{}, nil)
	tr.observeToolStep("s", "t", "c1", "t/step-1", "write_file")
	tr.observeToolStep("s", "t", "c1", "t/step-1", "tool_exec") // 内外层同键
	tr.observeToolStep("s", "t", "c1", "t/step-2", "write_file")
	tr.observeToolStep("s", "t", "c1", "t/step-3", "write_file")
	if txt := tr.prepareRequest("s", "t", true); !strings.Contains(txt, "已跑 3 个非子代理工具") {
		t.Fatalf("同键去重、跨步复用照常计应为 3 步: %s", txt)
	}
}

// 模型分工提示(下沉批A1):env 配置时机器人主轮尾部带【模型分工】,
// 文案与原宿主 preamble 逐字一致;未配置不注入;AGENT 轮不注入;
// 关 injectGuidance 不连带关分工(配置事实独立于纪律开关)。
func TestModelRolesFromEnv(t *testing.T) {
	t.Setenv(control.BotEnvPlannerModel, "strong")
	t.Setenv(control.BotEnvExecutorModel, "fast")
	app, _ := mountDispatch(t, nil, []control.SessionInfo{
		{ID: "s-robot", ExecMode: control.ExecModeRobot},
		{ID: "s-agent", ExecMode: control.ExecModeAgent},
	}, true)
	tail := lastMessageText(emitWaterfallRequest(t, app, "s-robot", "t1"))
	want := "【模型分工】规划/审查类子任务用 subagent role=\"planner\"(模型 strong);" +
		"批量执行类子任务用 subagent agent=\"execute\" role=\"executor\"(模型 fast;executor 是 role 不是档案名)。" +
		"主会话负责理解、规划与收敛汇报,不要把批量执行堆在主上下文;汇报会按模型汇总用量。"
	if !strings.Contains(tail, want) {
		t.Fatalf("机器人主轮应带模型分工提示:\n%s", tail)
	}
	if got := lastMessageText(emitWaterfallRequest(t, app, "s-agent", "t2")); strings.Contains(got, "【模型分工】") {
		t.Fatalf("AGENT 轮不应带模型分工提示:%s", got)
	}
	// 关纪律仍带分工。
	app2, _ := mountDispatch(t, map[string]any{"injectGuidance": false}, []control.SessionInfo{
		{ID: "s-robot", ExecMode: control.ExecModeRobot},
	}, true)
	tail2 := lastMessageText(emitWaterfallRequest(t, app2, "s-robot", "t1"))
	if strings.Contains(tail2, "快速派发纪律") || !strings.Contains(tail2, want) {
		t.Fatalf("关 injectGuidance 应只关纪律不关分工:%s", tail2)
	}
}

func TestModelRolesUnsetAndPartial(t *testing.T) {
	if got := modelRolesText("", ""); got != "" {
		t.Fatalf("未配置分工应为空:%q", got)
	}
	if got := modelRolesText(" strong ", ""); !strings.Contains(got, `role="planner"(模型 strong)`) ||
		strings.Contains(got, "executor") {
		t.Fatalf("只配规划模型应只带规划段:%q", got)
	}
	t.Setenv(control.BotEnvPlannerModel, "")
	t.Setenv(control.BotEnvExecutorModel, "")
	app, _ := mountDispatch(t, nil, []control.SessionInfo{
		{ID: "s-robot", ExecMode: control.ExecModeRobot},
	}, true)
	if tail := lastMessageText(emitWaterfallRequest(t, app, "s-robot", "t1")); strings.Contains(tail, "【模型分工】") {
		t.Fatalf("未配置分工不应注入:%s", tail)
	}
}

// 轮内软注入三件(下沉批A2):异步派发释放每轮一次、派发失败
// 不下场每卡一次、后台验证释放每卡一次;文本随下一次请求尾部
// 带上并经 context/injected 上报来源标签;AGENT 轮不触发。
func TestSoftInjections(t *testing.T) {
	app, _ := mountDispatch(t, nil, []control.SessionInfo{
		{ID: "s-robot", ExecMode: control.ExecModeRobot},
		{ID: "s-agent", ExecMode: control.ExecModeAgent},
	}, true)
	reports := collectReports(app)
	emit := func(sessionID, turnID string, call tools.CallInfo, res tools.Result) {
		call.SessionID, call.TurnID = sessionID, turnID
		app.Root().EmitContext(context.Background(), tools.EventResult, map[string]any{
			"call": call, "result": res,
		})
	}
	asyncOK := tools.Result{Status: tools.StatusOK,
		Details: []byte(`{"subagent":{"async":true,"status":"running","description":"前端分析"}}`)}
	emit("s-robot", "t1", tools.CallInfo{ID: "c1", Name: "subagent",
		Args: []byte(`{"agent":"explore","description":"前端分析"}`)}, asyncOK)
	// 并行第二派:释放指令每轮只一次。
	emit("s-robot", "t1", tools.CallInfo{ID: "c2", Name: "subagent",
		Args: []byte(`{"agent":"execute","description":"后端修复"}`)}, asyncOK)
	// 派发失败:每卡一次,重复事件不重复。
	fail := tools.Result{Status: tools.StatusError}
	emit("s-robot", "t1", tools.CallInfo{ID: "c3", Name: "subagent",
		Args: []byte(`{"agent":"executor"}`)}, fail)
	emit("s-robot", "t1", tools.CallInfo{ID: "c3", Name: "subagent",
		Args: []byte(`{"agent":"executor"}`)}, fail)
	// 后台验证:已知验证命令+job id 才触发;非验证不触发。
	emit("s-robot", "t1", tools.CallInfo{ID: "bg1", Name: "background_run",
		Args: []byte(`{"command":"go vet ./... && go test ./..."}`)},
		tools.Result{Status: tools.StatusOK, Content: []llm.Block{
			{Kind: llm.BlockText, Text: "已启动后台任务 job-1\n命令: go vet ./... && go test ./..."}}})
	emit("s-robot", "t1", tools.CallInfo{ID: "bg2", Name: "background_run",
		Args: []byte(`{"command":"sleep 600"}`)},
		tools.Result{Status: tools.StatusOK, Content: []llm.Block{
			{Kind: llm.BlockText, Text: "已启动后台任务 job-2"}}})
	// AGENT 轮同信号不触发。
	emit("s-agent", "t9", tools.CallInfo{ID: "c9", Name: "subagent",
		Args: []byte(`{"description":"x"}`)}, asyncOK)

	tail := lastMessageText(emitWaterfallRequest(t, app, "s-robot", "t1"))
	for _, want := range []string{
		"【已派发·释放主轮】子代理「前端分析」已异步派发后台运行。不要等它的计划和方向",
		"【派发失败·不要下场】子代理「executor 子任务」派发失败。派发失败不要自己下场补位执行长任务",
		"换档案重派",
		"【验证已后台·释放主轮】后台验证 job-1 已启动。不要用 background_wait",
	} {
		if !strings.Contains(tail, want) {
			t.Fatalf("尾部缺软注入 %q:\n%s", want, tail)
		}
	}
	if strings.Count(tail, "【已派发·释放主轮】") != 1 ||
		strings.Count(tail, "【派发失败·不要下场】") != 1 ||
		strings.Count(tail, "【验证已后台·释放主轮】") != 1 {
		t.Fatalf("软注入应各一次:\n%s", tail)
	}
	// 上报:三条来源标签各一;再次请求不重复上报但文本仍带。
	sources := map[string]int{}
	for _, u := range reports() {
		var d control.ContextInjected
		if json.Unmarshal(u.Data, &d) == nil {
			sources[d.Source]++
		}
	}
	if sources["已派发"] != 1 || sources["派发失败"] != 1 || sources["验证后台"] != 1 {
		t.Fatalf("软注入上报来源应各一:%v", sources)
	}
	tail2 := lastMessageText(emitWaterfallRequest(t, app, "s-robot", "t1"))
	if !strings.Contains(tail2, "【已派发·释放主轮】") {
		t.Fatalf("后续步仍应带软注入文本:\n%s", tail2)
	}
	if got := len(reports()); got != 3 {
		t.Fatalf("再次请求不应重复上报:%d", got)
	}
	agentTail := lastMessageText(emitWaterfallRequest(t, app, "s-agent", "t9"))
	if strings.Contains(agentTail, "释放主轮") || strings.Contains(agentTail, "不要下场") {
		t.Fatalf("AGENT 轮不应带软注入:%s", agentTail)
	}
}

// 同步子任务成功/终态 details 不触发释放;掩盖退出码的后台
// 命令严格口径不触发验证释放(宿主汇报未回标记兜底)。
func TestSoftInjectionNonTriggers(t *testing.T) {
	app, _ := mountDispatch(t, nil, []control.SessionInfo{
		{ID: "s-robot", ExecMode: control.ExecModeRobot},
	}, true)
	emit := func(call tools.CallInfo, res tools.Result) {
		call.SessionID, call.TurnID = "s-robot", "t1"
		app.Root().EmitContext(context.Background(), tools.EventResult, map[string]any{
			"call": call, "result": res,
		})
	}
	emit(tools.CallInfo{ID: "c1", Name: "subagent", Args: []byte(`{"description":"同步"}`)},
		tools.Result{Status: tools.StatusOK,
			Details: []byte(`{"subagent":{"status":"ok","summary":"done"}}`)})
	emit(tools.CallInfo{ID: "bg1", Name: "background_run",
		Args: []byte(`{"command":"go test ./... | Select-Object -Last 5"}`)},
		tools.Result{Status: tools.StatusOK, Content: []llm.Block{
			{Kind: llm.BlockText, Text: "已启动后台任务 job-9"}}})
	tail := lastMessageText(emitWaterfallRequest(t, app, "s-robot", "t1"))
	if strings.Contains(tail, "释放主轮") {
		t.Fatalf("同步完成/掩盖命令不应触发释放:\n%s", tail)
	}
}
