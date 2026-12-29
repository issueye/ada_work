package app

import (
	"testing"
)

// 赵云评审 11:模块键规范化——cwd+cd 叠加、绝对/相对
// 等价、npm --prefix 各种写法、./ 与 ../ 消解。
func TestValidationModuleNormalization(t *testing.T) {
	cases := []struct {
		args string
		want string
	}{
		{`{"command":"cd internal && go test ./...","cwd":"ada_chat"}`, "ada_chat/internal"},
		{`{"command":"cd a && cd b && go test ./..."}`, "a/b"},
		{`{"command":"cd ../ada_go && go test ./...","cwd":"ada_chat"}`, "ada_go"},
		{`{"command":"go test ./...","cwd":"./ada_chat/"}`, "ada_chat"},
		{`{"command":"go test ./...","cwd":"ada_chat/./internal/../"}`, "ada_chat"},
		{`{"command":"npm --prefix web run test"}`, "web"},
		{`{"command":"npm --prefix=web run test"}`, "web"},
		{`{"command":"npm --prefix sub run test","cwd":"web"}`, "web/sub"},
		{`{"command":"cd web && npm --prefix sub run test"}`, "web/sub"},
		{`{"command":"pnpm -C web run test"}`, "web"},
		{`{"command":"go test ./...","cwd":"C:\\repo\\ada_chat"}`, "C:/repo/ada_chat"},
		{`{"command":"cd /repo/ada_chat && go test ./...","cwd":"elsewhere"}`, "/repo/ada_chat"},
		{`{"command":"go test ./..."}`, "."},
	}
	for _, tc := range cases {
		got := validationModule(&ToolCall{Name: "run_shell", Args: tc.args})
		if got != tc.want {
			t.Fatalf("模块规范化 %s: got %q want %q", tc.args, got, tc.want)
		}
	}
	// 绝对/相对只在工作区锚点内等价(赵云复核残余批2):
	// 无锚点时后缀相同不算等价,/tmp/ada_chat 可能是另一
	// checkout;有锚点 /repo 时 /repo/ada_chat 与 ada_chat
	// 同模块,锚点外 /tmp/ada_chat 仍不等价。根不等价于子模块。
	if modulesEquivalent("/repo/ada_chat", "ada_chat") ||
		!modulesEquivalentIn("/repo/ada_chat", "ada_chat", "/repo") ||
		!modulesEquivalentIn("ada_chat/internal", "/repo/ada_chat/internal", "/repo") ||
		modulesEquivalentIn("/tmp/ada_chat", "ada_chat", "/repo") ||
		modulesEquivalentIn(".", "/repo/ada_chat", "/repo") ||
		modulesEquivalentIn("/repo/ada_chat", "ada_go", "/repo") ||
		modulesEquivalent("ada_chat", "ada_go") {
		t.Fatal("模块等价判定不对")
	}
	// 失败用锚点内绝对写法、重跑通过用相对写法:同一模块清失败。
	m := &Message{Tools: []*ToolCall{
		{Name: "run_shell", State: ToolFailed,
			Args: `{"command":"go test ./...","cwd":"/repo/ada_chat"}`, Result: "fail"},
		{Name: "run_shell", State: ToolDone,
			Args: `{"command":"cd ada_chat && go test ./..."}`, Result: "ok"},
	}}
	out := turnValidationOutcomesIn(m, "/repo")
	if len(out.Failed) != 0 || len(out.Passed) != 1 {
		t.Fatalf("绝对/相对同模块重跑通过应清失败: %+v", out)
	}
	// cwd+cd 失败与 --prefix 通过同模块互清。
	m2 := &Message{Tools: []*ToolCall{
		{Name: "run_shell", State: ToolFailed,
			Args: `{"command":"cd sub && npm run test","cwd":"web"}`, Result: "fail"},
		{Name: "run_shell", State: ToolDone,
			Args: `{"command":"npm --prefix web/sub run test"}`, Result: "ok"},
	}}
	out = turnValidationOutcomes(m2)
	if len(out.Failed) != 0 || len(out.Passed) != 1 {
		t.Fatalf("cwd+cd 与 --prefix 同模块应互清: %+v", out)
	}
}
