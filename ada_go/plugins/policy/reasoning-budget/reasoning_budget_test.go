package reasoningbudget

// reasoning_budget_test.go 守批 S 思考软预算:超限逐级降档并明示、
// 同档只明示一次、未知档位只明示不降、关闭/未报不触发、新轮重置。
// 全程不停轮:降档只是改下一次请求的档位覆盖。

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func TestReasoningBudgetDowngradesStepwise(t *testing.T) {
	tr := newTracker(config{ReasoningEffort: "max"})
	// 未超预算:不覆盖、不明示。
	tr.noteUsage("s1", "t1", llm.Usage{OutputTokens: 50000, ReasoningTokens: 49999})
	if target, alert := tr.reasoningDowngrade("s1", "t1"); target != "" || alert != nil {
		t.Fatalf("未超预算不应降档: target=%q alert=%+v", target, alert)
	}
	// 烧穿一个预算:max→xhigh,明示一次。
	tr.noteUsage("s1", "t1", llm.Usage{OutputTokens: 70000, ReasoningTokens: 65000})
	target, alert := tr.reasoningDowngrade("s1", "t1")
	if target != "xhigh" {
		t.Fatalf("超一个预算应降到 xhigh,得到 %q", target)
	}
	if alert == nil || len(alert.Reasons) != 1 || alert.Reasons[0] != "reasoning-budget" {
		t.Fatalf("应明示一次 reasoning-budget: %+v", alert)
	}
	for _, want := range []string{"65000", "软预算", "max 降为 xhigh", "不停轮", "下一轮"} {
		if !strings.Contains(alert.Text, want) {
			t.Fatalf("明示文案缺 %q: %s", want, alert.Text)
		}
	}
	// 同档后续步:继续带覆盖,但不重复明示。
	if target, alert := tr.reasoningDowngrade("s1", "t1"); target != "xhigh" || alert != nil {
		t.Fatalf("同档应持续覆盖不重复明示: target=%q alert=%+v", target, alert)
	}
	// 再烧穿两个预算:直接降到 medium 并再明示。
	tr.noteUsage("s1", "t1", llm.Usage{OutputTokens: 200000, ReasoningTokens: 190000})
	target, alert = tr.reasoningDowngrade("s1", "t1")
	if target != "medium" || alert == nil {
		t.Fatalf("超三个预算应降到 medium 并明示: target=%q alert=%+v", target, alert)
	}
	// 烧穿再多也只降到 low 下限。
	tr.noteUsage("s1", "t1", llm.Usage{OutputTokens: 900000, ReasoningTokens: 890000})
	if target, _ := tr.reasoningDowngrade("s1", "t1"); target != "low" {
		t.Fatalf("降档下限应是 low,得到 %q", target)
	}
	// 新一轮重置:不继承上一轮的降档。
	tr.noteUsage("s1", "t2", llm.Usage{OutputTokens: 100, ReasoningTokens: 90})
	if target, alert := tr.reasoningDowngrade("s1", "t2"); target != "" || alert != nil {
		t.Fatalf("新一轮不应继承降档: target=%q alert=%+v", target, alert)
	}
}

func TestReasoningBudgetUnknownEffortOnlyAlerts(t *testing.T) {
	for _, effort := range []string{"", "turbo-custom", "low", "minimal"} {
		tr := newTracker(config{ReasoningEffort: effort})
		tr.noteUsage("s", "t", llm.Usage{OutputTokens: 100000, ReasoningTokens: 99000})
		target, alert := tr.reasoningDowngrade("s", "t")
		if target != "" {
			t.Fatalf("档位 %q 不应自动降档,得到 %q", effort, target)
		}
		if alert == nil || !strings.Contains(alert.Text, "无法自动降档") {
			t.Fatalf("档位 %q 应明示无法自动降档: %+v", effort, alert)
		}
	}
}

func TestReasoningBudgetDisabledAndUnreported(t *testing.T) {
	// 负数关闭:烧再多也不触发。
	tr := newTracker(config{ReasoningEffort: "max", ReasoningBudgetTokens: -1})
	tr.noteUsage("s", "t", llm.Usage{OutputTokens: 500000, ReasoningTokens: 499000})
	if target, alert := tr.reasoningDowngrade("s", "t"); target != "" || alert != nil {
		t.Fatalf("关闭后不应触发: target=%q alert=%+v", target, alert)
	}
	// 批 X 供应商不报 reasoning_tokens:用 output 估算触发降档并明示。
	tr = newTracker(config{ReasoningEffort: "max"})
	tr.noteUsage("s", "t", llm.Usage{OutputTokens: 130000})
	target, alert := tr.reasoningDowngrade("s", "t")
	if target != "high" || alert == nil || !strings.Contains(alert.Text, "估算") {
		t.Fatalf("未报思考 token 应估算降档并明示: target=%q alert=%+v", target, alert)
	}
	// 估算未超预算不触发。
	tr = newTracker(config{ReasoningEffort: "max"})
	tr.noteUsage("s", "t", llm.Usage{OutputTokens: 30000})
	if target, alert := tr.reasoningDowngrade("s", "t"); target != "" || alert != nil {
		t.Fatalf("估算未超预算不应触发: target=%q alert=%+v", target, alert)
	}
	// 自定义预算生效。
	tr = newTracker(config{ReasoningEffort: "high", ReasoningBudgetTokens: 10000})
	tr.noteUsage("s", "t", llm.Usage{OutputTokens: 12000, ReasoningTokens: 11000})
	if target, _ := tr.reasoningDowngrade("s", "t"); target != "medium" {
		t.Fatalf("自定义预算超限应 high→medium,得到 %q", target)
	}
}
