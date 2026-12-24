package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestAskWizardNavigation 覆盖多题向导分页：未答不前进、上一题/下一题来回
// 答案与补充说明保留可回改、最后一题才可提交、提交回传全部答案。
func TestAskWizardNavigation(t *testing.T) {
	q1 := &askQuestionView{
		ID: "q1", Question: "多选测试", Multiple: true, AllowFreeText: true,
		Options: []askOptionView{{ID: "a", Label: "选项 A"}, {ID: "b", Label: "选项 B"}},
		picked:  ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
	}
	q2 := &askQuestionView{
		ID: "q2", Question: "单选测试",
		Options: []askOptionView{{ID: "clear", Label: "清晰"}, {ID: "busy", Label: "有点挤"}},
		picked:  ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
	}
	p := &askPrompt{sessionID: "s1", questions: []*askQuestionView{q1, q2},
		reply: make(chan map[string]any, 1)}

	// 未答点下一题：留在第 1 题并亮提示。
	p.nextAsk()
	if p.stepIndex() != 0 || !p.errorSignal().Peek() {
		t.Fatalf("未答不应前进: step=%d err=%v", p.stepIndex(), p.errorSignal().Peek())
	}
	if got := askErrorText(q1); got != "请至少勾选一项，或填写回答" {
		t.Fatalf("多选未答提示不符: %q", got)
	}
	// 第一题上一题无操作。
	p.prevAsk()
	if p.stepIndex() != 0 {
		t.Fatalf("第一题上一题不应移动: step=%d", p.stepIndex())
	}

	q1.toggle("a")
	q1.toggle("b")
	q1.text.Set("补充一句")
	p.nextAsk()
	if p.stepIndex() != 1 || !p.isLast() || p.errorSignal().Peek() {
		t.Fatalf("答完应前进到最后一题: step=%d last=%v err=%v", p.stepIndex(), p.isLast(), p.errorSignal().Peek())
	}
	// 最后一题下一题无操作（提交走 submitAsk）。
	p.nextAsk()
	if p.stepIndex() != 1 {
		t.Fatalf("最后一题下一题不应移动: step=%d", p.stepIndex())
	}

	// 上一题回改：勾选与补充说明保留；取消一项后仍可前进。
	p.prevAsk()
	if p.stepIndex() != 0 || !q1.selected("a") || !q1.selected("b") || q1.text.Peek() != "补充一句" {
		t.Fatalf("回退后答案应保留: step=%d picked=%v text=%q", p.stepIndex(), q1.picked.Peek(), q1.text.Peek())
	}
	q1.toggle("b")
	p.nextAsk()
	q2.toggle("clear")

	a := &app{asks: ui.NewSignalFunc[[]*askPrompt]([]*askPrompt{p}, nil)}
	a.submitAsk(p)
	select {
	case resp := <-p.reply:
		if resp["outcome"] != "answered" {
			t.Fatalf("应回传 answered: %+v", resp)
		}
		answers, _ := resp["answers"].([]map[string]any)
		if len(answers) != 2 {
			t.Fatalf("应回传全部 2 题答案: %+v", resp)
		}
		ids, _ := answers[0]["optionIds"].([]string)
		if len(ids) != 1 || ids[0] != "a" || answers[0]["text"] != "补充一句" {
			t.Fatalf("第一题回改后答案不符: %+v", answers[0])
		}
		if answers[1]["optionId"] != "clear" {
			t.Fatalf("第二题答案不符: %+v", answers[1])
		}
	default:
		t.Fatal("提交后应回传答案")
	}
	if len(a.asks.Peek()) != 0 {
		t.Fatal("提交后提问卡应移除")
	}
}

// TestAskWizardSubmitIncompleteJumpsBack 覆盖提交完整性：
// 回改取消勾选造成未答时，提交不回传并跳回第一道未答题。
func TestAskWizardSubmitIncompleteJumpsBack(t *testing.T) {
	q1 := &askQuestionView{
		ID: "q1", Question: "多选", Multiple: true,
		Options: []askOptionView{{ID: "a", Label: "A"}},
		picked:  ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
	}
	q2 := &askQuestionView{
		ID: "q2", Question: "单选",
		Options: []askOptionView{{ID: "x", Label: "X"}},
		picked:  ui.NewSignalFunc[[]string](nil, nil), text: ui.NewSignal(""),
	}
	p := &askPrompt{sessionID: "s1", questions: []*askQuestionView{q1, q2},
		reply: make(chan map[string]any, 1)}
	q1.toggle("a")
	p.nextAsk()
	q2.toggle("x")
	// 回到第一题取消唯一勾选，再试图直接提交（绕过下一题校验的路径）。
	p.prevAsk()
	q1.toggle("a")
	p.stepSignal().Set(1)

	a := &app{asks: ui.NewSignalFunc[[]*askPrompt]([]*askPrompt{p}, nil)}
	a.submitAsk(p)
	select {
	case resp := <-p.reply:
		t.Fatalf("未答完不应回传: %+v", resp)
	default:
	}
	if p.stepIndex() != 0 || !p.errorSignal().Peek() {
		t.Fatalf("应跳回第一道未答题并亮提示: step=%d err=%v", p.stepIndex(), p.errorSignal().Peek())
	}
	if len(a.asks.Peek()) != 1 {
		t.Fatal("未答完提问卡不应移除")
	}
}
