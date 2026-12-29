package promptsprovider_test

import (
	"context"
	"strings"
	"testing"

	promptsprovider "github.com/issueye/ada_go_v2/plugins/provider/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
)

func TestOrderStable(t *testing.T) {
	e := promptsprovider.NewEngine(100)
	if _, err := e.Section(prompts.Section{Key: "b", Title: "B", Body: "bbbbbb", Order: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Section(prompts.Section{Key: "a", Title: "A", Body: "aaaaaa", Order: 1}); err != nil {
		t.Fatal(err)
	}
	asm, err := e.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(asm.Text, "## A") || strings.Index(asm.Text, "## A") > strings.Index(asm.Text, "## B") {
		t.Fatalf("顺序不稳定: %q", asm.Text)
	}
}

func TestBudgetTrim(t *testing.T) {
	e := promptsprovider.NewEngine(6)
	if _, err := e.Section(prompts.Section{Key: "b", Title: "B", Body: "bbbbbb", Order: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Section(prompts.Section{Key: "a", Title: "A", Body: "aaaaaa", Order: 1}); err != nil {
		t.Fatal(err)
	}
	asm, err := e.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	if asm.Tokens > 6 {
		t.Fatalf("应裁剪到 6 token,实际 %d", asm.Tokens)
	}
	if len(asm.Dropped) == 0 || asm.Dropped[0] != "b" {
		t.Fatalf("应从尾部裁 b,实际 %v", asm.Dropped)
	}
}

func TestDuplicateKey(t *testing.T) {
	e := promptsprovider.NewEngine(100)
	s := prompts.Section{Key: "identity", Body: "x"}
	if _, err := e.Section(s); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Section(s); err == nil {
		t.Fatal("重复 key 应失败")
	}
}

// Extra 只作用于本次组装,不注册到引擎;交给预算裁剪。
func TestExtraSection(t *testing.T) {
	e := promptsprovider.NewEngine(6)
	if _, err := e.Section(prompts.Section{Key: "identity", Title: "Identity", Body: "root", Order: 0}); err != nil {
		t.Fatal(err)
	}
	extra := []prompts.Section{{Key: "run.extra", Title: "Subagent", Body: strings.Repeat("子代理", 20), Order: 1000}}
	asm, err := e.Assemble(context.Background(), prompts.AssembleInput{Extra: extra})
	if err != nil {
		t.Fatal(err)
	}
	if asm.Tokens > 6 {
		t.Fatalf("Extra 仍要受预算裁剪: %d", asm.Tokens)
	}
	sawDrop := false
	for _, k := range asm.Dropped {
		if k == "run.extra" {
			sawDrop = true
		}
	}
	if !sawDrop {
		t.Fatalf("超预算应先裁 Extra: %v", asm.Dropped)
	}
	// 下一次不传 Extra:不应残留。
	asm, err = e.Assemble(context.Background(), prompts.AssembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asm.Text, "Subagent") {
		t.Fatalf("Extra 不应注册到全局: %q", asm.Text)
	}
}

// Scope 真生效(下沉批D):注册的 turn/step 段只在带对应坐标
// 的组装出现,session 段恒出现;Extra 显式传入恒参与。
func TestScopeGating(t *testing.T) {
	e := promptsprovider.NewEngine(1000)
	for _, sec := range []prompts.Section{
		{Key: "stable", Body: "stable-body", Order: 1, Scope: prompts.ScopeSession},
		{Key: "per-turn", Body: "turn-body", Order: 2, Scope: prompts.ScopeTurn},
		{Key: "per-step", Body: "step-body", Order: 3, Scope: prompts.ScopeStep},
	} {
		if _, err := e.Section(sec); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		in   prompts.AssembleInput
		want []string
	}{
		{"无坐标预览只带 session", prompts.AssembleInput{}, []string{"stable-body"}},
		{"带 TurnID 带 turn 不带 step", prompts.AssembleInput{SessionID: "s", TurnID: "t"}, []string{"stable-body", "turn-body"}},
		{"带 StepID 全带", prompts.AssembleInput{SessionID: "s", TurnID: "t", StepID: "t/step-1"}, []string{"stable-body", "turn-body", "step-body"}},
	}
	for _, tc := range cases {
		asm, err := e.Assemble(context.Background(), tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if len(asm.Sections) != len(tc.want) {
			t.Fatalf("%s: 应 %d 段,实际 %v", tc.name, len(tc.want), asm.Sections)
		}
		for _, want := range tc.want {
			if !strings.Contains(asm.Text, want) {
				t.Fatalf("%s: 缺 %q:%q", tc.name, want, asm.Text)
			}
		}
	}
	// Extra 缺省 turn 作用域但显式传入:无坐标也参与。
	asm, err := e.Assemble(context.Background(), prompts.AssembleInput{
		Extra: []prompts.Section{{Key: "run.extra", Body: "extra-body", Order: 1000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm.Text, "extra-body") || strings.Contains(asm.Text, "turn-body") {
		t.Fatalf("Extra 恒参与、注册 turn 段仍门控:%q", asm.Text)
	}
	// 未知 scope 注册即拒(搬家前口径不变)。
	if _, err := e.Section(prompts.Section{Key: "bad", Body: "x", Scope: "forever"}); err == nil {
		t.Fatal("未知 scope 应拒绝")
	}
}
