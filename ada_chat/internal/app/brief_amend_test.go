package app

// 批 G 契约修订（append-only brief_amend）宿主侧验收：只能新增/
// supersede、不能删改已有验收；修订留痕、汇报明示、被取代条目
// 核对口径明示；inheritBrief 深拷贝不串改上一轮；run 日志
// brief/amended 重放折回契约真相。

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestBriefAmendAppendOnly 守住修订语义：新增续号、supersede 保留
// 原文并标注、新条目一律 custom 不继承旧 Kind（新文案自拟，
// 继承客观类别可借任意文案自证完成，只认 plan 证据佐证），
// 删改类尝试（空文本/无原因/取代不存在/跨段/重复取代/同文）全拒
// 且契约不变。
func TestBriefAmendAppendOnly(t *testing.T) {
	b := newTaskBrief("修托盘退出")
	if b == nil || len(b.Acceptance) != 3 {
		t.Fatalf("前置契约不符: %+v", b)
	}
	// 纯新增验收：续号 A4、custom、留痕。
	rec, err := applyBriefAmendment(b, BriefAmendment{
		Section: "acceptance", Text: "退出后无残留进程", Reason: "用户补充要求", RunID: 7,
	})
	if err != nil || rec.ID != "A4" || len(b.Acceptance) != 4 ||
		b.Acceptance[3].Kind != BriefItemCustom || len(b.Amendments) != 1 {
		t.Fatalf("新增修订不符: rec=%+v err=%v brief=%+v", rec, err, b)
	}
	// supersede 验证条目 A2：原文保留标 SupersededBy，新条目 A5
	// 降 custom——核对只认关联 plan 步证据+宿主验证佐证，
	// 不因有任意验证通过就按新文案自证完成。
	rec, err = applyBriefAmendment(b, BriefAmendment{
		Section: "acceptance", Text: "ada_chat 相关测试/vet 通过", Supersedes: "a2",
		Reason: "全量验证改受影响包", RunID: 7,
	})
	if err != nil || rec.ID != "A5" || b.Acceptance[1].SupersededBy != "A5" ||
		b.Acceptance[1].Text != "相关测试/vet 通过" ||
		b.Acceptance[4].Kind != BriefItemCustom {
		t.Fatalf("supersede 不符: rec=%+v err=%v acc=%+v", rec, err, b.Acceptance)
	}
	// 拒绝矩阵：每条都报错且条目/留痕不增（被拒留痕由调用方记）。
	before := len(b.Acceptance) + len(b.Amendments)
	for _, bad := range []BriefAmendment{
		{Section: "acceptance", Text: "", Reason: "删掉验收", Supersedes: "A1"},
		{Section: "acceptance", Text: "新口径", Reason: ""},
		{Section: "acceptance", Text: "新口径", Reason: "r", Supersedes: "A99"},
		{Section: "deliverable", Text: "新口径", Reason: "r", Supersedes: "A1"},
		{Section: "acceptance", Text: "再改一次", Reason: "r", Supersedes: "A2"},
		{Section: "acceptance", Text: "退出后无残留进程", Reason: "r"},
		{Section: "goal", Text: "换目标", Reason: "r"},
		{Section: "acceptance", Text: strings.Repeat("长", 201), Reason: "r"},
	} {
		if _, err := applyBriefAmendment(b, bad); err == nil {
			t.Fatalf("非法修订应被拒: %+v", bad)
		}
	}
	if len(b.Acceptance)+len(b.Amendments) != before {
		t.Fatalf("被拒修订不应改契约: %+v", b)
	}
	// preamble 明示被取代口径与 brief_amend 用法；ack 只认现行条目。
	pre := briefPreamble(b, RobotPolicyStatus{Dispatch: RobotPolicyPresent, ToolFace: RobotPolicyPresent, CompletionAudit: RobotPolicyPresent, Source: "caps"})
	if !strings.Contains(pre, "已被 A5 取代") || !strings.Contains(pre, "brief_amend") ||
		!strings.Contains(pre, "不能删改已有验收") {
		t.Fatalf("preamble 应明示修订口径: %s", pre)
	}
	if ack := briefAck(b); strings.Contains(ack, "、相关测试/vet 通过、") ||
		!strings.Contains(ack, "ada_chat 相关测试/vet 通过") {
		t.Fatalf("ack 应只认现行验收: %s", ack)
	}
}

// TestInheritBriefDeepCopy 守住批 G 深拷贝：续跑轮次修订契约不串改
// 上一轮消息的契约（条目/修订留痕/边界全隔离）。
func TestInheritBriefDeepCopy(t *testing.T) {
	brief := newTaskBrief("修托盘退出")
	s := &Session{Messages: []*Message{{ID: 1, Role: RoleAssistant, Brief: brief}}}
	got := inheritBrief(s, "继续上一轮未完成的部分")
	if got == nil || got == brief {
		t.Fatalf("inherit 应返回深拷贝而非同一指针: %p vs %p", got, brief)
	}
	if _, err := applyBriefAmendment(got, BriefAmendment{
		Section: "acceptance", Text: "新验收", Reason: "续跑补充", RunID: 2,
	}); err != nil {
		t.Fatal(err)
	}
	got.Boundaries[0] = "改过的边界"
	if len(brief.Acceptance) != 3 || len(brief.Amendments) != 0 ||
		strings.Contains(brief.Boundaries[0], "改过") {
		t.Fatalf("续跑修订串改了上一轮契约: %+v", brief)
	}
}

// TestBriefAmendReportChecks 守住汇报口径：被取代条目 State=
// superseded 明示口径且不进未完成/分母，新条目带本轮修订明示，
// 被拒修订进风险，plan 关联旧条目明示改关联；桌面/移动共用
// BriefCheckLines 与 ChecksFoldSummary 同口径。
func TestBriefAmendReportChecks(t *testing.T) {
	b := newTaskBrief("修托盘退出")
	m := &Message{ID: 7, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Brief: b, Text: "已修好托盘退出。"}
	if _, err := applyBriefAmendment(b, BriefAmendment{
		Section: "acceptance", Text: "ada_chat 相关测试/vet 通过",
		Supersedes: "A2", Reason: "验证范围收窄到受影响包", RunID: 7,
	}); err != nil {
		t.Fatal(err)
	}
	// 被拒尝试留痕（BotBriefAmend 同口径）。
	b.Amendments = append(b.Amendments, BriefAmendment{
		Section: "acceptance", Text: "", Supersedes: "A1", Reason: "删验收",
		RunID: 7, Rejected: "brief_amend 的 text 不能为空：修订只能新增条目，不能删改已有验收",
	})
	s := &Session{ID: 1, BotID: 1, Messages: []*Message{m}}
	r := buildExecReport(s, m, "")
	var a2, a4 *BriefCheck
	for i := range r.Checks {
		switch r.Checks[i].ID {
		case "A2":
			a2 = &r.Checks[i]
		case "A4":
			a4 = &r.Checks[i]
		}
	}
	if a2 == nil || a2.State != "superseded" || a2.Done ||
		!strings.Contains(a2.Evidence, "已被 A4 取代") ||
		!strings.Contains(a2.Amendment, "验证范围收窄") {
		t.Fatalf("被取代条目核对口径不符: %+v", a2)
	}
	if a4 == nil || !strings.Contains(a4.Amendment, "本轮修订：取代 A2") {
		t.Fatalf("新条目应明示本轮修订: %+v", a4)
	}
	for _, u := range r.Unfinished {
		if strings.Contains(u, "A2") {
			t.Fatalf("被取代条目不应进未完成: %v", r.Unfinished)
		}
	}
	joinedRisks := strings.Join(r.Risks, "\n")
	if !strings.Contains(joinedRisks, "契约修订被拒（口径未变）") {
		t.Fatalf("被拒修订应进风险明示: %v", r.Risks)
	}
	summary, _ := ChecksFoldSummary(r)
	if !strings.Contains(summary, "1 项已被修订取代") {
		t.Fatalf("折叠摘要应明示取代数: %s", summary)
	}
	lines := strings.Join(BriefCheckLines(r), "\n")
	if !strings.Contains(lines, "已取代 A2") || !strings.Contains(lines, "本轮修订：取代 A2") {
		t.Fatalf("核对行应明示取代关系: %s", lines)
	}
	// 模式感知投影带修订留痕与 SupersededBy，三处口径一致。
	p := BriefInfoOf(b)
	if len(p.Amendments) != 2 || p.Acceptance[1].SupersededBy != "A4" ||
		p.Amendments[0].Supersedes != "A2" || p.Amendments[1].Rejected == "" {
		t.Fatalf("投影修订留痕不符: %+v", p)
	}
}

// TestBotBriefAmendRunLogReplay 守住端到端落盘：BotBriefAmend 修订
// 本轮契约并落 brief/amended 事件；丢弃内存重放 run 日志，契约
// 真相含修订（成功+被拒），对账修复口径靠它。
func TestBotBriefAmendRunLogReplay(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	m := s.Messages[1]
	if m.Brief == nil {
		t.Fatal("前置：机器人轮次应有契约")
	}
	a.BotBriefAmend(1, turn, BriefAmendment{
		Section: "acceptance", Text: "登录失败有明确提示", Reason: "执行中发现", RunID: 999,
	})
	a.BotBriefAmend(1, turn, BriefAmendment{
		Section: "acceptance", Text: "", Supersedes: "A1", Reason: "想删验收",
	})
	if len(m.Brief.Amendments) != 2 || m.Brief.Amendments[0].ID == "" ||
		m.Brief.Amendments[0].RunID != turn || m.Brief.Amendments[1].Rejected == "" {
		t.Fatalf("BotBriefAmend 落契约不符: %+v", m.Brief.Amendments)
	}
	// 重放日志：run/start 契约 + brief/amended 折回同一修订口径。
	states, _, corrupt := loadRunLog(a.runLogPath(1, s.ID))
	st := states[turn]
	if corrupt != 0 || st == nil || st.Brief == nil ||
		len(st.Brief.Amendments) != 2 ||
		len(st.Brief.Acceptance) != len(m.Brief.Acceptance) {
		t.Fatalf("run 日志重放契约不符: corrupt=%d st=%+v", corrupt, st)
	}
	// 重复折同一记录幂等，不重复追加条目。
	recordBriefAmendment(st.Brief, st.Brief.Amendments[0])
	if len(st.Brief.Amendments) != 2 {
		t.Fatalf("重复折入应幂等: %+v", st.Brief.Amendments)
	}
}

// TestBotBriefAmendRejectedTraceAndIDMismatch 守住评审中 8 宿主侧：
// agent 侧被拒留痕事件原样落契约进汇报风险；agent 分配 id 与
// 宿主复核不一致时拒绝并留痕，不静默改号报假 id。
func TestBotBriefAmendRejectedTraceAndIDMismatch(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	m := s.Messages[1]
	if m.Brief == nil {
		t.Fatal("前置：机器人轮次应有契约")
	}
	before := len(m.Brief.Acceptance)
	// agent 侧被拒留痕（Rejected 预置）：落痕不应用。
	a.BotBriefAmend(1, turn, BriefAmendment{
		Section: "acceptance", Text: "", Supersedes: "A1", Reason: "删验收",
		Rejected: "brief_amend 的 text 不能为空：修订只能新增条目，不能删改已有验收",
	})
	if len(m.Brief.Acceptance) != before || len(m.Brief.Amendments) != 1 ||
		m.Brief.Amendments[0].Rejected == "" || m.Brief.Amendments[0].RunID != turn {
		t.Fatalf("被拒留痕应落契约不应用: %+v", m.Brief.Amendments)
	}
	// id 不一致：agent 报 A99，宿主复核应分配续号——拒绝留痕，
	// 契约条目不变，不改号应用。
	a.BotBriefAmend(1, turn, BriefAmendment{
		ID: "A99", Section: "acceptance", Text: "新验收", Reason: "补充",
	})
	if len(m.Brief.Acceptance) != before || len(m.Brief.Amendments) != 2 ||
		!strings.Contains(m.Brief.Amendments[1].Rejected, "不一致") {
		t.Fatalf("id 不一致应拒绝留痕不改号: acc=%d amendments=%+v",
			len(m.Brief.Acceptance), m.Brief.Amendments)
	}
	// id 一致正常应用（续号分配与 agent 侧同口径）。
	wantID := nextBriefItemID(m.Brief.Acceptance, "A")
	a.BotBriefAmend(1, turn, BriefAmendment{
		ID: wantID, Section: "acceptance", Text: "新验收", Reason: "补充",
	})
	if len(m.Brief.Acceptance) != before+1 ||
		m.Brief.Acceptance[len(m.Brief.Acceptance)-1].ID != wantID {
		t.Fatalf("id 一致应正常应用: %+v", m.Brief.Acceptance)
	}
	// 汇报风险含被拒留痕（正常路径被拒不静默）。
	r := buildExecReport(s, m, "")
	if !strings.Contains(strings.Join(r.Risks, "\n"), "契约修订被拒") {
		t.Fatalf("汇报风险应明示被拒修订: %v", r.Risks)
	}
}
