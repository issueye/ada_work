package app

import (
	"strings"
	"testing"
)

// 赵云评审 10:待办抽取不剥正文数字、不串段、引用不抽。
func TestExtractReportTodosTruthful(t *testing.T) {
	// 数字开头是正文不是编号。
	got := extractReportTodos("待办：2026年发布、3天内复测")
	if len(got) != 2 || got[0] != "2026年发布" || got[1] != "3天内复测" {
		t.Fatalf("数字正文不应被剥: %v", got)
	}
	// 编号仍剥。
	got = extractReportTodos("未完成：\n1. 真机验\n2、打 tag\n- 发版")
	if len(got) != 3 || got[0] != "真机验" || got[1] != "打 tag" {
		t.Fatalf("编号应剥: %v", got)
	}
	// 列表后的普通段落是下一段正文,不串进待办;空行后的
	// 段落同样不串;其它段名结束待办段。
	got = extractReportTodos("未完成：\n- 真机验\n这段是补充说明不是待办\n\n风险说明也不是待办")
	if len(got) != 1 || got[0] != "真机验" {
		t.Fatalf("不应串段: %v", got)
	}
	got = extractReportTodos("未完成：\n- 真机验\n\n## 说明\n这里也不是待办")
	if len(got) != 1 {
		t.Fatalf("标题后不应串段: %v", got)
	}
	// 引用里的待办标记不抽;句界后的真标记抽。
	got = extractReportTodos("他说「待办：引用里的事」不算。待办：真机验")
	if len(got) != 1 || got[0] != "真机验" {
		t.Fatalf("引用待办不应抽: %v", got)
	}
}

// 赵云评审 10:正文待办再多也不能挤掉宿主未完成,超限
// 明示省略数。
func TestReportTodosHostNotSqueezed(t *testing.T) {
	text := "结论句。\n待办：甲一、乙二、丙三、丁四、戊五、己六、庚七、辛八、壬九"
	m := &Message{ExecMode: ExecModeRobot, Text: text}
	r := &ExecReport{Conclusion: "结论句。",
		Unfinished: []string{"宿主未完成项"}}
	dedupReportSections(r, text, nil, "")
	joined := strings.Join(r.Todos, "·")
	if !strings.Contains(joined, "宿主未完成项") {
		t.Fatalf("宿主项不应被挤掉: %v", r.Todos)
	}
	if r.Todos[0] != "宿主未完成项" {
		t.Fatalf("宿主项应排前: %v", r.Todos)
	}
	if !strings.Contains(joined, "另有") || !strings.Contains(joined, "省略") {
		t.Fatalf("超限应明示省略: %v", r.Todos)
	}
	_ = m
}

// 赵云评审 10:shell 写文件进改动统计,不报未改文件;
// 只读 shell 不误报。
func TestReportShellWritesCounted(t *testing.T) {
	shell := func(cmd string) *ToolCall {
		return &ToolCall{Name: "run_shell", State: ToolDone,
			Args: `{"command":` + jsonQuote(cmd) + `}`, Result: "ok"}
	}
	// 重定向 + sed -i:目标进改动段。
	m := &Message{ExecMode: ExecModeRobot, Text: "改完了。",
		Tools: []*ToolCall{
			shell("echo hello > out.txt"),
			shell("sed -i 's/a/b/' main.go"),
			shell("cat main.go | grep foo"),
			shell("go test ./... 2>&1 | tail -5"),
		}}
	r := buildExecReport(nil, m, "")
	joined := strings.Join(r.Changes, "·")
	if !strings.Contains(joined, "out.txt") || !strings.Contains(joined, "main.go") {
		t.Fatalf("shell 写入目标应进改动段: %v", r.Changes)
	}
	if strings.Contains(r.Qualifier, "未改文件") {
		t.Fatalf("shell 改过不应报未改文件: %q", r.Qualifier)
	}
	// 脚本写文件目标识别不全:定性明示经 shell 改动。
	m2 := &Message{ExecMode: ExecModeRobot, Text: "改完了。",
		Tools: []*ToolCall{
			shell("python3 -c \"open('x.txt','w').write('hi')\""),
		}}
	r2 := buildExecReport(nil, m2, "")
	if !r2.ShellWrites || !strings.Contains(r2.Qualifier, "shell") ||
		strings.Contains(r2.Qualifier, "未改文件") {
		t.Fatalf("脚本写文件应明示 shell 改动: %+v", r2)
	}
	// 纯只读 shell:仍是未改文件,不误报。
	m3 := &Message{ExecMode: ExecModeRobot, Text: "看完了。",
		Tools: []*ToolCall{
			shell("ls -la && cat README.md"),
			shell("echo hello"),
			shell("go vet ./..."),
		}}
	r3 := buildExecReport(nil, m3, "")
	if r3.Qualifier != "未改文件" || len(r3.Changes) != 0 || r3.ShellWrites {
		t.Fatalf("只读 shell 不应误报改动: %+v", r3)
	}
	// shell 写入无验证:未覆盖判定认它。
	if uncovered := uncoveredWriteFiles(m2); len(uncovered) == 0 {
		t.Fatal("shell 写入无验证应算未覆盖")
	}
	m2.Tools = append(m2.Tools, shell("go test ./..."))
	if uncovered := uncoveredWriteFiles(m2); len(uncovered) != 0 {
		t.Fatalf("shell 写入后验证应覆盖: %v", uncovered)
	}
}

func jsonQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r == '"' || r == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// 赵云评审 10:交付/验收解析——分号不截断、混写冒号不
// 乱序、引用/否定不进契约。
func TestExplicitBriefItemsTruthful(t *testing.T) {
	// 条目内分号不截断;分号后是验收标签才断句。
	got := explicitBriefItems("交付：修登录；补测试。验收：单测全绿", "交付")
	if len(got) != 1 || got[0] != "修登录；补测试" {
		t.Fatalf("分号不应截断交付: %v", got)
	}
	got = explicitBriefItems("交付：修登录；验收：单测全绿", "交付")
	if len(got) != 1 || got[0] != "修登录" {
		t.Fatalf("分号后验收应断句: %v", got)
	}
	if got := explicitBriefItems("交付：修登录；验收：单测全绿", "验收"); len(got) != 1 || got[0] != "单测全绿" {
		t.Fatalf("验收应各归各: %v", got)
	}
	// 半角/全角混写按出现顺序。
	got = explicitBriefItems("交付: 甲。交付：乙。交付物：丙", "交付")
	if strings.Join(got, ",") != "甲,乙,丙" {
		t.Fatalf("混写冒号不应乱序: %v", got)
	}
	// 引用与否定不进契约。
	got = explicitBriefItems("不要写「交付：引用里的」这种格式", "交付")
	if len(got) != 0 {
		t.Fatalf("引用交付不应进契约: %v", got)
	}
	got = explicitBriefItems("无需验收：随便看看就行", "验收")
	if len(got) != 0 {
		t.Fatalf("否定验收不应进契约: %v", got)
	}
	got = explicitBriefItems("他说“验收：通过”不对。验收：真机复测", "验收")
	if len(got) != 1 || got[0] != "真机复测" {
		t.Fatalf("引用验收不应进契约、真验收应进: %v", got)
	}
	// 验收标准写法认。
	if got := explicitBriefItems("验收标准：覆盖率不降", "验收"); len(got) != 1 {
		t.Fatalf("验收标准应认: %v", got)
	}
}
