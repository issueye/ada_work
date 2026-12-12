//go:build windows

package shelllocal_test

// 端到端:cmd.exe 的输出到 Result 时必须是合法 UTF-8。
//
// 这条是用户看到那片「���」的回归——结论随代码页而定,所以只断言
// 「合法」,以及「代码页是 936 时就是原文」。

import (
	"context"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	shelllocal "github.com/issueye/ada_go_v2/plugins/provider/shell-local"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

func TestShellOutputIsUTF8(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	res, err := s.Run(context.Background(), seamshell.Command{
		Program: "cmd.exe", Args: []string{"/C", "echo 中文测试"},
	})
	if err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	if !utf8.Valid(res.Stdout) {
		t.Fatalf("输出不是合法 UTF-8: % x", res.Stdout)
	}
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("Get" + "A" + "CP").Call()
	if uint32(r) == 936 && !strings.Contains(string(res.Stdout), "中文测试") {
		t.Fatalf("输出应是原文「中文测试」,得到 %q", res.Stdout)
	}
}
