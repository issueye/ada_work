package app

// 下沉批B 身份 tag（plan/shell/subagent）不改变宿主汇报口径：
// shell 仍按命令结构观察验证/写入，plan/subagent 不进改动段
// 与未知副作用集。

import "testing"

func TestIdentityTagsHostSemantics(t *testing.T) {
	ro := false
	shell := &ToolCall{
		Name: "run_shell", Tags: []string{toolTagShell}, ReadOnly: &ro,
		Args: `{"command":"go test ./..."}`, State: ToolDone,
	}
	if vc, ok := classifyValidation(shell); !ok || vc.Declared || !vc.TrustedPass {
		t.Fatalf("shell tag 验证应为宿主观察口径:%+v %v", vc, ok)
	}
	if !isShellTool(shell) {
		t.Fatal("shell tag 应认 shell 工具")
	}
	writeShell := &ToolCall{
		Name: "run_shell", Tags: []string{toolTagShell}, ReadOnly: &ro,
		Args: `{"command":"echo hi > a.txt"}`, State: ToolDone,
	}
	if info := shellWritesOf(writeShell); len(info.Files) != 1 || info.Files[0] != "a.txt" {
		t.Fatalf("shell tag 写入识别应保留:%+v", info)
	}
	for _, tag := range []string{toolTagPlan, toolTagShell, toolTagSubagent} {
		c := &ToolCall{Name: "x", Tags: []string{tag}, ReadOnly: &ro}
		if isWriteTool(c) {
			t.Fatalf("身份 tag %s 不应进改动段", tag)
		}
		if unknownSideEffectTool(c) {
			t.Fatalf("身份 tag %s 不应进未知副作用集", tag)
		}
	}
	// 声明 validation 仍是自报口径，不因 shell tag 混杂升级。
	declared := &ToolCall{
		Name: "run_shell", Tags: []string{toolTagShell, toolTagValidation},
		Args: `{"command":"go test ./..."}`, State: ToolDone,
	}
	if vc, ok := classifyValidation(declared); !ok || !vc.Declared {
		t.Fatalf("validation tag 应保持自报口径:%+v %v", vc, ok)
	}
}
