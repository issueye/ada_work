package app

// 赵云复核残余批4:汇报与契约——shell 写入漏报/误报、交付/验收
// 否定与引用与列表解析、plan 同内容稳定身份、BotTask briefRefs
// 只认本会话当前契约;附待办纯段落串段与数字剥离低项。

import (
	"strings"
	"testing"
)

func batch4Shell(cmd string, state ToolState) *ToolCall {
	return &ToolCall{Name: "run_shell", State: state,
		Args: `{"command":` + jsonQuote(cmd) + `}`, Result: "ok"}
}

func TestShellWritesBatch4FalsePositives(t *testing.T) {
	// 引号里的 > 是字面量,不是重定向。
	for _, cmd := range []string{
		"grep '>' main.go",
		`grep ">" main.go`,
		"grep -rn 'a > b' .",
		"git clean -n",
		"git clean -nd",
		"git clean --dry-run -fd",
		"git apply --check fix.patch",
		"git stash list",
		"curl -s https://example.com/x",
		"wget -qO- https://example.com/x",
		"bash -c 'grep \">\" main.go'",
		"sudo grep '>' main.go",
		"awk '$1 > 2' data.txt",
		"jq '.a > 1' x.json",
		"python3 -c \"print(1>0)\"",
		"[[ 3 > 2 ]] && echo yes",
		"ls > /dev/null",
		"make help",
		"make test",
		"make -n build",
		"curl -I https://example.com/x",
		"tar -tzf backup.tgz",
		"unzip -l backup.zip",
		"go build ./...",
		"npm test",
		"sed -n 's/a/b/p' main.go",
		"rsync -n -a src/ dst/",
		"zip -T backup.zip",
		"ruff format --check .",
		"cat <<'EOF'\n> 不是重定向\nEOF",
	} {
		if sw := shellWritesOf(batch4Shell(cmd, ToolDone)); len(sw.Files) != 0 || sw.Unknown {
			t.Fatalf("只读命令不应误报写入 %q: %+v", cmd, sw)
		}
	}
	// flag 的值不是文件:mkdir -m 755 只报目录。
	sw := shellWritesOf(batch4Shell("mkdir -m 755 outdir", ToolDone))
	if len(sw.Files) != 1 || sw.Files[0] != "outdir" {
		t.Fatalf("mkdir -m 755 应只报 outdir: %+v", sw)
	}
	sw = shellWritesOf(batch4Shell("install -m 755 -o root app /usr/local/bin/app", ToolDone))
	if len(sw.Files) != 1 || sw.Files[0] != "/usr/local/bin/app" {
		t.Fatalf("install flag 值不应算改动: %+v", sw)
	}
	sw = shellWritesOf(batch4Shell("touch -t 202612280000 stamp.txt", ToolDone))
	if len(sw.Files) != 1 || sw.Files[0] != "stamp.txt" {
		t.Fatalf("touch -t 值不应算改动: %+v", sw)
	}
	// 重定向目标不冒充 cp 目标,cp 真目标不漏。
	sw = shellWritesOf(batch4Shell("cp a.txt b.txt > log.txt", ToolDone))
	joined := strings.Join(sw.Files, ",")
	if !strings.Contains(joined, "b.txt") || !strings.Contains(joined, "log.txt") ||
		strings.Contains(joined, "a.txt") {
		t.Fatalf("cp+重定向目标应为 b.txt 与 log.txt: %+v", sw)
	}
}

func TestShellWritesBatch4Misses(t *testing.T) {
	cases := []struct {
		cmd  string
		file string // 非空:应逐文件报;空:应记 Unknown
	}{
		{"curl -o out.zip https://example.com/out.zip", "out.zip"},
		{"curl --output=out.zip https://example.com/x", "out.zip"},
		{"curl -O https://example.com/pkg.tar.gz", "pkg.tar.gz"},
		{"wget https://example.com/pkg.tar.gz", "pkg.tar.gz"},
		{"wget -O out.zip https://example.com/x", "out.zip"},
		{"bash -c 'sed -i s/a/b/ main.go'", "main.go"},
		{"sh -lc \"echo hi > out.txt\"", "out.txt"},
		{"sudo cp a.txt /etc/app.conf", "/etc/app.conf"},
		{"env FOO=1 cp a.txt b.txt", "b.txt"},
		{"timeout 5 cp a.txt b.txt", "b.txt"},
		{"xargs rm -f", ""},
		{"go mod tidy", ""},
		{"go get example.com/pkg@latest", ""},
		{"go build -o bin/app ./cmd/app", "bin/app"},
		{"go generate ./...", ""},
		{"python3 -c \"import os; os.remove('x.txt')\"", "x.txt"},
		{"powershell -Command \"Set-Content out.txt hi\"", "out.txt"},
		{"cmd /c \"copy a.txt b.txt\"", "b.txt"},
		{"chmod 755 run.sh", "run.sh"},
		{"rsync -a src/ dst/", "dst/"},
		{"tar -czf backup.tgz src", "backup.tgz"},
		{"sort -o sorted.txt in.txt", "sorted.txt"},
		{"find . -name '*.tmp' -delete", ""},
		{"for f in a.go b.go; do sed -i s/x/y/ $f; done", ""},
		{"echo hi > \"my file.txt\"", "my file.txt"},
	}
	for _, c := range cases {
		sw := shellWritesOf(batch4Shell(c.cmd, ToolDone))
		if c.file == "" {
			if !sw.Unknown && len(sw.Files) == 0 {
				t.Fatalf("应计入 shell 写入 %q: %+v", c.cmd, sw)
			}
			continue
		}
		found := false
		for _, f := range sw.Files {
			if f == c.file {
				found = true
			}
		}
		if !found {
			t.Fatalf("应报写入文件 %s(%q): %+v", c.file, c.cmd, sw)
		}
	}
	// 失败工具已发生的写入也计入:重定向先于命令执行截断文件,
	// 复合命令前段写入不因后段失败消失。
	sw := shellWritesOf(batch4Shell("echo hi > out.txt && false", ToolFailed))
	if len(sw.Files) != 1 || sw.Files[0] != "out.txt" {
		t.Fatalf("失败 shell 的已发生写入应计入: %+v", sw)
	}
	m := &Message{ExecMode: ExecModeRobot, Text: "试了。",
		Tools: []*ToolCall{batch4Shell("cp a.txt b.txt; go test ./...", ToolFailed)}}
	if !hasWrites(m) {
		t.Fatal("失败 shell 写入应算 hasWrites(验证提醒口径)")
	}
	if uncovered := uncoveredWriteFiles(m); len(uncovered) == 0 {
		t.Fatal("失败 shell 写入无后续验证应算未覆盖")
	}
}

func TestExplicitBriefItemsBatch4(t *testing.T) {
	// 否定只辖本分句:「不要改接口」不误杀后面的明说交付。
	if got := explicitBriefItems("不要改接口，交付：修登录", "交付"); len(got) != 1 || got[0] != "修登录" {
		t.Fatalf("逗号前否定不应误杀交付: %v", got)
	}
	if got := explicitBriefItems("不要改接口，验收：单测全绿", "验收"); len(got) != 1 || got[0] != "单测全绿" {
		t.Fatalf("逗号前否定不应误杀验收: %v", got)
	}
	// 否定直接辖标签仍不进契约;交付内容里的否定是内容本身。
	if got := explicitBriefItems("不要交付：随便", "交付"); len(got) != 0 {
		t.Fatalf("不要交付不应进契约: %v", got)
	}
	if got := explicitBriefItems("不要求验收：随便看看", "验收"); len(got) != 0 {
		t.Fatalf("不要求验收不应进契约: %v", got)
	}
	if got := explicitBriefItems("交付：不要改接口", "交付"); len(got) != 1 || got[0] != "不要改接口" {
		t.Fatalf("交付内容里的否定应保留: %v", got)
	}
	// 引用判定不被句界重置绕过:引号内句号之后仍是引用。
	got := explicitBriefItems("他说「旧事。交付：引用里的」不算。交付：修登录", "交付")
	if len(got) != 1 || got[0] != "修登录" {
		t.Fatalf("跨句界引用不应进契约、真交付应进: %v", got)
	}
	got = explicitBriefItems("他说“旧事。验收：引用里的”不对。验收：真机复测", "验收")
	if len(got) != 1 || got[0] != "真机复测" {
		t.Fatalf("跨句界引用验收不应进契约: %v", got)
	}
	// 列表写法:标签后换行逐项列。
	text := "修登录。交付：\n- 修登录页\n- 补回归测试\n验收：\n1. 单测全绿\n2、真机复测"
	if got := explicitBriefItems(text, "交付"); strings.Join(got, ",") != "修登录页,补回归测试" {
		t.Fatalf("交付列表应逐项抽: %v", got)
	}
	if got := explicitBriefItems(text, "验收"); strings.Join(got, ",") != "单测全绿,真机复测" {
		t.Fatalf("验收编号列表应逐项抽: %v", got)
	}
	if got := explicitBriefItems("交付物如下：\n- 甲件\n- 乙件", "交付"); strings.Join(got, ",") != "甲件,乙件" {
		t.Fatalf("交付物如下列表应抽: %v", got)
	}
	if got := explicitBriefItems("验收标准如下：\n- 覆盖率不降", "验收"); len(got) != 1 || got[0] != "覆盖率不降" {
		t.Fatalf("验收标准如下列表应抽: %v", got)
	}
	if got := explicitBriefItems("## 交付\n- 甲件\n- 乙件\n## 验收\n- 全绿", "交付"); strings.Join(got, ",") != "甲件,乙件" {
		t.Fatalf("标题式交付列表应抽: %v", got)
	}
	if got := explicitBriefItems("交付：1. 甲件 2. 乙件", "交付"); strings.Join(got, ",") != "甲件,乙件" {
		t.Fatalf("行内编号列表应逐项抽: %v", got)
	}
	// 标签后换行纯段落一句也抽,不被换行截空。
	if got := explicitBriefItems("交付：\n修登录页\n验收：单测全绿", "交付"); len(got) != 1 || got[0] != "修登录页" {
		t.Fatalf("标签后换行段落应抽: %v", got)
	}
}

func TestTodoStepIDsBatch4OptimalMatch(t *testing.T) {
	// 贪心反例:首步与 s1 吻合 3、s2 吻合 2,次步与 s1 全吻合、
	// s2 全不吻合。贪心首步抢 s1 交换身份;全局最优首步 s2、
	// 次步 s1。
	old := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "测试", Status: "completed", Evidence: "go test 通过",
			Acceptance: "全绿", BriefRefs: []string{"D1"}, Priority: "high"},
		{ID: "s2", Content: "测试", Status: "pending", Priority: "low"},
	}}
	next := &Todo{Steps: []TodoStep{
		{Content: "测试", Status: "completed", Evidence: "go test 通过",
			Acceptance: "全绿", Priority: "low"},
		{Content: "测试", Status: "completed", Evidence: "go test 通过",
			Acceptance: "全绿", BriefRefs: []string{"D1"}, Priority: "high"},
	}}
	assignTodoStepIDs(old, next)
	if next.Steps[0].ID != "s2" || next.Steps[1].ID != "s1" {
		t.Fatalf("同内容应全局最优匹配不交换身份: %s %s",
			next.Steps[0].ID, next.Steps[1].ID)
	}
	// 全同多步保持相对顺序(稳定)。
	old2 := &Todo{Steps: []TodoStep{
		{ID: "s1", Content: "测试", Status: "pending"},
		{ID: "s2", Content: "测试", Status: "pending"},
		{ID: "s3", Content: "测试", Status: "pending"},
	}}
	next2 := &Todo{Steps: []TodoStep{
		{Content: "测试", Status: "pending"},
		{Content: "测试", Status: "pending"},
	}}
	assignTodoStepIDs(old2, next2)
	if next2.Steps[0].ID != "s1" || next2.Steps[1].ID != "s2" {
		t.Fatalf("全同多步应保持相对顺序: %s %s", next2.Steps[0].ID, next2.Steps[1].ID)
	}
}

func TestBotTaskBriefRefsBatch4CurrentSessionOnly(t *testing.T) {
	a, leader, member, _ := botTaskFixture(t)
	brief := &TaskBrief{
		Deliverables: []BriefItem{{ID: "D1", Text: "交付"}},
		Acceptance:   []BriefItem{{ID: "A1", Text: "验收"}},
	}
	// 契约在另一会话:origin 会话无契约时不能借。
	a.Sessions = append(a.Sessions,
		&Session{ID: 900, BotID: leader.ID, Messages: []*Message{
			{ID: 901, Role: RoleAssistant, Brief: brief},
		}},
		&Session{ID: 910, BotID: leader.ID, Messages: []*Message{
			{ID: 911, Role: RoleAssistant, Text: "无契约轮"},
		}},
		// 本会话历史契约 + 更新的无契约轮:不能借历史最新。
		&Session{ID: 920, BotID: leader.ID, Messages: []*Message{
			{ID: 921, Role: RoleAssistant, Brief: brief},
			{ID: 922, Role: RoleUser, Text: "新请求"},
			{ID: 923, Role: RoleAssistant, Text: "无契约新轮"},
		}},
	)
	for name, opts := range map[string]BotTaskAssignOptions{
		"借其它会话":      {BriefRefs: []string{"A1"}, OriginSessionID: 910},
		"借历史契约":      {BriefRefs: []string{"A1"}, OriginSessionID: 920},
		"无 origin":   {BriefRefs: []string{"A1"}},
		"origin 不存在": {BriefRefs: []string{"A1"}, OriginSessionID: 999},
	} {
		if _, err := a.BotTaskAssignFull(leader.ID, member.ID, name, "x", "", false, nil, opts); err == nil {
			t.Fatalf("%s:briefRefs 不应通过校验", name)
		}
	}
	// 本会话当前契约正常通过。
	task, err := a.BotTaskAssignFull(leader.ID, member.ID, "正常", "x", "", false, nil,
		BotTaskAssignOptions{BriefRefs: []string{"A1"}, OriginSessionID: 900})
	if err != nil || len(task.BriefRefs) != 1 {
		t.Fatalf("本会话当前契约应通过: %+v %v", task, err)
	}
}

func TestExtractReportTodosBatch4LowItems(t *testing.T) {
	// 小数/时刻不是编号,不剥正文数字。
	got := extractReportTodos("待办：3.5倍提升、12:30前复测")
	if len(got) != 2 || got[0] != "3.5倍提升" || got[1] != "12:30前复测" {
		t.Fatalf("小数/时刻不应被剥: %v", got)
	}
	got = extractReportTodos("待办：1. 真机验、2.3倍速复测")
	if len(got) != 2 || got[0] != "真机验" || got[1] != "2.3倍速复测" {
		t.Fatalf("编号剥、小数不剥: %v", got)
	}
	// 纯段落待办不串段:首行是待办,后续段落是正文。
	got = extractReportTodos("未完成：\n真机验\n这段是补充说明不是待办\n风险说明也不是待办")
	if len(got) != 1 || got[0] != "真机验" {
		t.Fatalf("纯段落不应串段: %v", got)
	}
	got = extractReportTodos("待办：真机验\n补充说明不是待办")
	if len(got) != 1 || got[0] != "真机验" {
		t.Fatalf("标签行后段落不应串进待办: %v", got)
	}
}
