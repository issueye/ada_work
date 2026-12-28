package app

// 赵云复核残余批5 低残余收尾:预算键子串误认、对账全字段
// 比对、A01 残处、InvalidRefs 总量上限、验证静默漏扫与标记
// TOCTOU、plan id 重建复用、supersede 自愈、Unicode 视觉伪装
// 目录名、plan evidence 混入验证折叠。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBudgetHintInjectedNoSubstringFalsePositive(t *testing.T) {
	s := &Session{Messages: []*Message{{ID: 3, Parts: []Part{
		{Kind: PartContext, Text: "预算",
			Detail: budgetInjectText(80, 850, 1000)},
	}}}}
	if !budgetHintInjected(s, 3, 80, 1000) {
		t.Fatal("同预算应认已注入")
	}
	if budgetHintInjected(s, 3, 80, 100) {
		t.Fatal("预算 1000 旧行含「单轮预算 100」子串,改小到 100 不应误认已注入")
	}
}

func TestBriefAmendmentsEqualFullContent(t *testing.T) {
	base := func() *TaskBrief {
		return &TaskBrief{
			Goal: "目标", Kind: "change",
			Deliverables: []BriefItem{{ID: "D1", Text: "交付"}},
			Acceptance:   []BriefItem{{ID: "A1", Text: "验收"}},
			Boundaries:   []string{"边界"},
			Decisions:    []string{"拍板"},
		}
	}
	if !briefAmendmentsEqual(base(), base()) {
		t.Fatal("同内容应相等")
	}
	for name, mutate := range map[string]func(*TaskBrief){
		"Goal":       func(b *TaskBrief) { b.Goal = "改" },
		"Kind":       func(b *TaskBrief) { b.Kind = "answer" },
		"Boundaries": func(b *TaskBrief) { b.Boundaries = []string{"改"} },
		"Decisions":  func(b *TaskBrief) { b.Decisions = nil },
		"挪段": func(b *TaskBrief) {
			b.Deliverables, b.Acceptance = b.Acceptance, b.Deliverables
		},
	} {
		other := base()
		mutate(other)
		if briefAmendmentsEqual(base(), other) {
			t.Fatalf("%s 不同应判不一致", name)
		}
	}
}

func TestSupersedesA01CanonicalAndHeal(t *testing.T) {
	b := &TaskBrief{Acceptance: []BriefItem{
		{ID: "A1", Text: "旧验收", Kind: BriefItemValidation},
	}}
	rec, err := applyBriefAmendment(b, BriefAmendment{
		Section: "acceptance", Text: "新验收",
		Supersedes: "a01", Reason: "收窄",
	})
	if err != nil || rec.Supersedes != "A1" ||
		b.Acceptance[0].SupersededBy != rec.ID {
		t.Fatalf("supersedes A01 应归一 A1 并标注: rec=%+v err=%v brief=%+v",
			rec, err, b.Acceptance)
	}
	// 旧落盘:有留痕与新条目、缺 SupersededBy,自愈补齐。
	old := &TaskBrief{
		Acceptance: []BriefItem{
			{ID: "A1", Text: "旧"}, {ID: "A2", Text: "新", Kind: BriefItemCustom},
		},
		Amendments: []BriefAmendment{
			{ID: "A2", Section: "acceptance", Text: "新",
				Supersedes: "A1", Reason: "改"},
		},
	}
	healBriefSuperseded(old)
	if old.Acceptance[0].SupersededBy != "A2" {
		t.Fatalf("旧落盘 supersede 应自愈: %+v", old.Acceptance)
	}
	// recordBriefAmendment 重放:新条目已存在也要补标注。
	replay := &TaskBrief{Acceptance: []BriefItem{
		{ID: "A1", Text: "旧"}, {ID: "A2", Text: "新"},
	}}
	recordBriefAmendment(replay, BriefAmendment{
		ID: "A2", Section: "acceptance", Text: "新",
		Supersedes: "A1", Reason: "改",
	})
	if replay.Acceptance[0].SupersededBy != "A2" {
		t.Fatalf("重放应补取代标注: %+v", replay.Acceptance)
	}
}

func TestInvalidRefsProblemTotalCap(t *testing.T) {
	var nodes []TaskNode
	for i := 0; i < 30; i++ {
		nodes = append(nodes, TaskNode{
			ID: "T" + itoa(i), Label: "子任务", Declared: true,
			InvalidRefs: []string{"bad" + itoa(i)},
		})
	}
	problems := taskGraphProblems(nodes, nil, 0)
	shown, omitted := 0, false
	for _, p := range problems {
		if strings.Contains(p, "形态不对，应为") {
			shown++
		}
		if strings.Contains(p, "已省略") {
			omitted = true
		}
	}
	if shown != 16 || !omitted {
		t.Fatalf("InvalidRefs 总量应封顶 16 并明示省略: shown=%d problems=%v",
			shown, problems)
	}
}

func TestValidationDiscoverySilentMissNotes(t *testing.T) {
	dir := t.TempDir()
	// 标记名是目录:明示不静默。
	if err := os.Mkdir(filepath.Join(dir, "go.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 带标记的隐藏模块:漏发现明示。
	hidden := filepath.Join(dir, ".hiddenmod")
	if err := os.Mkdir(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "go.mod"),
		[]byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	disc := discoverValidation(dir)
	joined := strings.Join(disc.Notes, ";")
	if !strings.Contains(joined, "go.mod 存在但不是可读的普通文件") {
		t.Fatalf("非普通标记文件应明示: %v", disc.Notes)
	}
	if !strings.Contains(joined, "隐藏子目录带项目标记") {
		t.Fatalf("隐藏模块漏发现应明示: %v", disc.Notes)
	}
	// 根不可读(不存在):明示子目录未发现。
	disc = discoverValidation(filepath.Join(dir, "不存在"))
	if !strings.Contains(strings.Join(disc.Notes, ";"), "根目录不可读") {
		t.Fatalf("根不可读应明示: %v", disc.Notes)
	}
}

func TestSafeValidationDirNameVisualSpoof(t *testing.T) {
	for _, bad := range []string{
		"аda_chat",       // 西里尔 а + 拉丁混排
		"ada\u202e_chat", // bidi 覆盖
		"ada\u200bchat",  // 零宽
		"αlpha",          // 希腊 α + 拉丁
	} {
		if safeValidationDirName(bad) {
			t.Fatalf("视觉伪装目录名应拒绝: %q", bad)
		}
	}
	for _, ok := range []string{"ada_chat", "模块一", "привет", "-P", "my mod"} {
		if !safeValidationDirName(ok) {
			t.Fatalf("正常目录名不应误拒: %q", ok)
		}
	}
}

func TestRemapRebuiltTodoStepIDs(t *testing.T) {
	old := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "旧步一"}, {ID: "s2", Content: "旧步二"},
	}, NextStepSeq: 6}
	next := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "新步一"},    // 异内容冒用旧号:重映射
		{ID: "s2", Content: "旧步二"},    // 同 id 同内容:保留
		{ID: "custom", Content: "自选"}, // 自定义 id 不动
	}, NextStepSeq: 3}
	remapRebuiltTodoStepIDs(old, next, 6)
	if next.Steps[0].ID != "s6" || next.Steps[1].ID != "s2" ||
		next.Steps[2].ID != "custom" || next.NextStepSeq != 7 {
		t.Fatalf("重建步 id 重映射不符: %+v next=%d", next.Steps, next.NextStepSeq)
	}
	// 旧计划已清:低序号全重映射。
	next2 := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "甲"}, {ID: "s2", Content: "乙"},
	}, NextStepSeq: 3}
	remapRebuiltTodoStepIDs(nil, next2, 6)
	if next2.Steps[0].ID != "s6" || next2.Steps[1].ID != "s7" {
		t.Fatalf("旧计划已清应全重映射: %+v", next2.Steps)
	}
}

func TestPlanEvidenceNotCountedAsValidation(t *testing.T) {
	r := &ExecReport{Validation: []string{
		planEvidencePrefix + "跑测试：go test ./...（通过）",
	}}
	summary, tone, _, show := ValidationFold(r, nil)
	if !show || tone != ReportToneAmber ||
		!strings.Contains(summary, "仅 plan 自报证据") {
		t.Fatalf("仅 plan evidence 不应报验证通过: %q tone=%d", summary, tone)
	}
	r.Validation = append(r.Validation, "go vet ./...（通过）")
	summary, tone, _, _ = ValidationFold(r, nil)
	if tone != ReportToneMuted || !strings.Contains(summary, "1 项全部通过") ||
		!strings.Contains(summary, "1 项 plan 自报") {
		t.Fatalf("宿主验证计数不应含 plan 自报: %q tone=%d", summary, tone)
	}
}
