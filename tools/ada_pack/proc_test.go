package main

import (
	"os"
	"strings"
	"testing"
)

// 流水线子进程(git/go/powershell)必须经 command() 创建以隐藏窗口,
// 裸 exec.Command 在 Windows GUI 模式下会逐个闪黑框。gui.go 的
// explorer/open 是 GUI 程序,不在此列。
func TestNoBareExecCommandInPipeline(t *testing.T) {
	for _, f := range []string{"engine.go", "pipeline.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "exec.Command(") {
			t.Errorf("%s 有裸 exec.Command,控制台子进程须经 command() 隐藏窗口", f)
		}
	}
}
