package askcli_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/ask-cli"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
)

func options() []ask.Option {
	return []ask.Option{{ID: "opt-1", Label: "继续"}, {ID: "opt-2", Label: "停止"}}
}

func askOne(t *testing.T, input string, q ask.Question) (ask.Answer, string) {
	t.Helper()
	out := &bytes.Buffer{}
	a := askcli.NewAsker(strings.NewReader(input), out)
	ans, err := a.Ask(context.Background(), ask.Request{Questions: []ask.Question{q}})
	if err != nil {
		t.Fatalf("提问失败: %v", err)
	}
	return ans, out.String()
}

func TestAskByNumber(t *testing.T) {
	ans, out := askOne(t, "2\n", ask.Question{ID: "q1", Question: "要继续吗?", Options: options()})
	if len(ans.Answers) != 1 || ans.Answers[0].OptionID != "opt-2" || ans.Answers[0].ID != "q1" {
		t.Fatalf("按编号选择失败: %+v", ans)
	}
	if !strings.Contains(out, "要继续吗?") || !strings.Contains(out, "1) 继续") {
		t.Fatalf("提示不完整:\n%s", out)
	}
}

func TestAskByLabel(t *testing.T) {
	ans, _ := askOne(t, "停止\n", ask.Question{ID: "q1", Question: "q", Options: options()})
	if ans.Answers[0].OptionID != "opt-2" {
		t.Fatalf("按 label 选择失败: %+v", ans)
	}
}

func TestAskFreeText(t *testing.T) {
	ans, _ := askOne(t, "换一种方式\n", ask.Question{ID: "q1", Question: "怎么做?", AllowFreeText: true})
	if ans.Answers[0].Text != "换一种方式" || ans.Answers[0].OptionID != "" {
		t.Fatalf("自由输入失败: %+v", ans)
	}
}

func TestAskMultipleQuestions(t *testing.T) {
	out := &bytes.Buffer{}
	a := askcli.NewAsker(strings.NewReader("2\n在部署前跑一遍测试\n"), out)
	ans, err := a.Ask(context.Background(), ask.Request{Questions: []ask.Question{
		{ID: "q1", Question: "要继续吗?", Options: options()},
		{ID: "q2", Question: "有什么补充?", AllowFreeText: true},
	}})
	if err != nil {
		t.Fatalf("多题提问失败: %v", err)
	}
	if len(ans.Answers) != 2 {
		t.Fatalf("回答数量不对: %+v", ans)
	}
	if ans.Answers[0].OptionID != "opt-2" || ans.Answers[1].Text != "在部署前跑一遍测试" {
		t.Fatalf("多题回答不对: %+v", ans)
	}
	if !strings.Contains(out.String(), "[1/2]") || !strings.Contains(out.String(), "[2/2]") {
		t.Fatalf("多题没有显示题号:\n%s", out)
	}
}

func TestAskRejectsInvalid(t *testing.T) {
	a := askcli.NewAsker(strings.NewReader("9\n"), io.Discard)
	if _, err := a.Ask(context.Background(), ask.Request{Questions: []ask.Question{
		{ID: "q1", Question: "q", Options: options()},
	}}); err == nil {
		t.Fatal("越界编号应报错")
	}
}

func threeOptions() []ask.Option {
	return []ask.Option{{ID: "opt-1", Label: "继续"}, {ID: "opt-2", Label: "停止"}, {ID: "opt-3", Label: "跳过"}}
}

// TestAskMultiByNumbers 多选:一行写多个编号,逗号分隔,选中项都留下。
func TestAskMultiByNumbers(t *testing.T) {
	ans, out := askOne(t, "1,3\n", ask.Question{ID: "q1", Question: "要哪些?", Options: threeOptions(), Multiple: true})
	if len(ans.Answers) != 1 {
		t.Fatalf("回答数量不对: %+v", ans)
	}
	got := ans.Answers[0]
	if len(got.OptionIDs) != 2 || got.OptionIDs[0] != "opt-1" || got.OptionIDs[1] != "opt-3" {
		t.Fatalf("多选编号失败: %+v", got)
	}
	if got.OptionID != "opt-1" {
		t.Fatalf("OptionID 应取第一项: %+v", got)
	}
	if !strings.Contains(out, "多个用逗号分隔") {
		t.Fatalf("多选没有提示分隔方式:\n%s", out)
	}
}

// TestAskMultiByLabels 多选也能写选项名,全角逗号与顿号都认。
func TestAskMultiByLabels(t *testing.T) {
	for _, input := range []string{"继续、跳过\n", "继续，跳过\n"} {
		ans, _ := askOne(t, input, ask.Question{ID: "q1", Question: "要哪些?", Options: threeOptions(), Multiple: true})
		got := ans.Answers[0]
		if len(got.OptionIDs) != 2 || got.OptionIDs[0] != "opt-1" || got.OptionIDs[1] != "opt-3" {
			t.Fatalf("输入 %q 多选失败: %+v", input, got)
		}
	}
}

// TestAskMultiDedupes 同一个编号写两次只算一项。
func TestAskMultiDedupes(t *testing.T) {
	ans, _ := askOne(t, "2,2\n", ask.Question{ID: "q1", Question: "要哪些?", Options: threeOptions(), Multiple: true})
	got := ans.Answers[0]
	if len(got.OptionIDs) != 1 || got.OptionIDs[0] != "opt-2" {
		t.Fatalf("重复编号应去重: %+v", got)
	}
}

// TestAskMultiRejectsInvalid 多选且不允许自由输入时,认不出的编号整体报错。
func TestAskMultiRejectsInvalid(t *testing.T) {
	a := askcli.NewAsker(strings.NewReader("1,9\n"), io.Discard)
	if _, err := a.Ask(context.Background(), ask.Request{Questions: []ask.Question{
		{ID: "q1", Question: "要哪些?", Options: threeOptions(), Multiple: true},
	}}); err == nil {
		t.Fatal("越界编号应报错")
	}
}

// TestAskMultiFallsBackToText 多选且允许自由输入时,解析不出选项就整行当回答。
func TestAskMultiFallsBackToText(t *testing.T) {
	ans, _ := askOne(t, "1,9 都不合适\n", ask.Question{
		ID: "q1", Question: "要哪些?", Options: threeOptions(), Multiple: true, AllowFreeText: true,
	})
	got := ans.Answers[0]
	if got.Text != "1,9 都不合适" || len(got.OptionIDs) != 0 {
		t.Fatalf("解析失败应退回自由输入: %+v", got)
	}
}

func TestAskTimeout(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	a := askcli.NewAsker(r, io.Discard)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := a.Ask(ctx, ask.Request{Questions: []ask.Question{{ID: "q1", Question: "q", AllowFreeText: true}}}); err == nil {
		t.Fatal("超时应报错")
	}
}

func TestNotify(t *testing.T) {
	out := &bytes.Buffer{}
	a := askcli.NewAsker(strings.NewReader(""), out)
	if err := a.Notify(context.Background(), ask.Notification{Title: "构建", Text: "完成"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "[构建] 完成") {
		t.Fatalf("通知输出不对:\n%s", out)
	}
}
