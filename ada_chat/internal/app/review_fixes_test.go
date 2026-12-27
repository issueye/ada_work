package app

import (
	"strings"
	"testing"
	"time"
)

func boolPtrReview(v bool) *bool { return &v }

// 评审 2:插件自报 validation 标来源、不判契约完成、不抑制无
// 验证风险、不清先前失败;宿主观察验证才作数。
func TestSelfReportedValidationNotTrusted(t *testing.T) {
	brief := newTaskBrief("修托盘退出")
	m := &Message{ExecMode: ExecModeRobot, Text: "做完了。", Brief: brief, Tools: []*ToolCall{
		{Name: "edit_file", Args: `{"path":"a.go"}`, State: ToolDone},
		{Name: "acme_verify", Tags: []string{"validation"}, Source: "acme-plugin",
			ReadOnly: boolPtrReview(false), Args: `{"command":"acme verify"}`, State: ToolDone, Result: "ok"},
	}}
	r := buildExecReport(nil, m, "")
	joined := strings.Join(r.Validation, "\n")
	if !strings.Contains(joined, "插件自报·来源 acme-plugin") {
		t.Fatalf("自报验证应标来源插件: %+v", r.Validation)
	}
	for _, ck := range r.Checks {
		if (ck.ID == "D2" || ck.ID == "A2") && ck.Done {
			t.Fatalf("自报 validation 不应判 %s 完成: %+v", ck.ID, ck)
		}
	}
	if !strings.Contains(strings.Join(r.Risks, "\n"), "无验证记录") ||
		!strings.Contains(strings.Join(r.Risks, "\n"), "插件自报") {
		t.Fatalf("自报验证不应抑制无验证风险且应明示: %+v", r.Risks)
	}

	// 先宿主观察失败、后自报通过:失败不清,验证条目未完成。
	m.Tools = []*ToolCall{
		{Name: "run_shell", Args: `{"command":"go test ./..."}`, State: ToolFailed, Result: "FAIL"},
		{Name: "acme_verify", Tags: []string{"validation"}, Source: "acme-plugin",
			State: ToolDone, Result: "ok"},
	}
	r = buildExecReport(nil, m, "")
	if !strings.Contains(strings.Join(r.Risks, "\n"), "验证失败") {
		t.Fatalf("自报通过不应清先前验证失败: %+v", r.Risks)
	}
	for _, ck := range r.Checks {
		if ck.ID == "A2" && ck.State != "unfinished" {
			t.Fatalf("验证失败后自报通过 A2 应未完成: %+v", ck)
		}
	}

	// plan 步关联验证条目 + 自报工具完成:仍不算佐证。
	now := time.Now()
	m.At = now
	m.Tools = []*ToolCall{
		{Name: "acme_verify", Tags: []string{"validation"}, Source: "acme-plugin",
			State: ToolDone, Result: "ok"},
	}
	s := &Session{Todo: &Todo{Steps: []TodoStep{
		{Content: "跑验证", Status: "completed", Evidence: "acme_verify ok",
			BriefRefs: []string{"A2"}, UpdatedAt: now},
	}}}
	r = buildExecReport(s, m, "")
	for _, ck := range r.Checks {
		if ck.ID == "A2" && ck.Done {
			t.Fatalf("plan+自报不应判 A2 完成: %+v", ck)
		}
	}
}

// 评审 2 副作用:声明非 write 但 readOnly=false 保守记副作用,
// 中断进 UnknownWrites;readOnly=true/未知不进。
func TestConservativeSideEffectReadOnly(t *testing.T) {
	declared := &ToolCall{Name: "acme_verify", Tags: []string{"validation"},
		ReadOnly: boolPtrReview(false), Source: "acme-plugin"}
	if !sideEffectTool(declared) || !unknownSideEffectTool(declared) {
		t.Fatal("声明非 write 但 readOnly=false 应保守记副作用/未知")
	}
	ro := &ToolCall{Name: "acme_verify", Tags: []string{"validation"}, ReadOnly: boolPtrReview(true)}
	if sideEffectTool(ro) || unknownSideEffectTool(ro) {
		t.Fatal("readOnly=true 不应记副作用")
	}
	unknown := &ToolCall{Name: "acme_verify", Tags: []string{"validation"}}
	if sideEffectTool(unknown) || unknownSideEffectTool(unknown) {
		t.Fatal("readOnly 未知(旧记录)不应猜副作用")
	}
	// run 日志重放:tool/start 带 readOnly=false 快照,未等到结果
	// 进 UnknownWrites;旧日志无快照不进。
	states := map[int]*RunState{}
	applyRunEvent(states, RunEvent{Type: RunEventToolStart, RunID: 1, ToolID: "t1",
		Tool: "acme_verify", Tags: []string{"validation"}, ReadOnly: boolPtrReview(false),
		Source: "acme-plugin", SideEffect: true})
	applyRunEvent(states, RunEvent{Type: RunEventToolStart, RunID: 1, ToolID: "t2",
		Tool: "acme_old", Tags: []string{"validation"}, SideEffect: false})
	st := states[1]
	if len(st.UnknownWrites) != 1 || st.UnknownWrites[0] != "t1" {
		t.Fatalf("保守副作用中断应进 UnknownWrites: %+v", st.UnknownWrites)
	}
}

// 评审 9:brief 投影只取最近一轮,无契约轮不展示旧契约;
// TurnModeProjection 找不到轮次不借旧契约;Kind 枚举净化。
func TestBriefProjectionLatestTurnOnly(t *testing.T) {
	old := &TaskBrief{Goal: "旧任务", Kind: "change"}
	s := &Session{ID: 5, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot,
		Messages: []*Message{
			{ID: 100, Role: RoleAssistant, ExecMode: ExecModeRobot, Brief: old},
			{ID: 101, Role: RoleUser, Text: "继续聊聊"},
			{ID: 102, Role: RoleAssistant, ExecMode: ExecModeAgent},
		}}
	a := &App{Bots: []*Bot{{ID: 1}}, Sessions: []*Session{s}}
	if p := a.SessionModeProjection(s); p.Brief != nil {
		t.Fatalf("最近一轮无契约不应展示旧契约: %+v", p.Brief)
	}
	if p := a.TurnModeProjection(5, 999); p.Brief != nil {
		t.Fatalf("找不到轮次不应借旧契约: %+v", p.Brief)
	}
	if p := a.TurnModeProjection(5, 100); p.Brief == nil || p.Brief.Goal != "旧任务" {
		t.Fatalf("指定轮次应取该轮契约: %+v", p.Brief)
	}
	// 最近一轮是机器人契约轮:正常展示。
	s.Messages = s.Messages[:1]
	if p := a.SessionModeProjection(s); p.Brief == nil || p.Brief.Goal != "旧任务" {
		t.Fatalf("最近一轮契约应展示: %+v", p.Brief)
	}
	// 非法 Kind/条目 Kind 净化不透出原文。
	bad := BriefInfoOf(&TaskBrief{Goal: "x", Kind: strings.Repeat("k", 500),
		Deliverables: []BriefItem{{ID: strings.Repeat("i", 100), Text: "t", Kind: "evil-kind"}}})
	if bad.Kind != "" || bad.Deliverables[0].Kind != BriefItemCustom ||
		len([]rune(bad.Deliverables[0].ID)) > 33 {
		t.Fatalf("投影 Kind/id 应净化限长: %+v", bad)
	}
}
