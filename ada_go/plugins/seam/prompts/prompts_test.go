package prompts_test

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
)

func TestOrderStable(t *testing.T) {
	e := prompts.NewEngine(100)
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
	e := prompts.NewEngine(6)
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
	e := prompts.NewEngine(100)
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
	e := prompts.NewEngine(6)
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
