package validation

import "testing"

// TestShellWriteTargets 守 shell 写文件形态识别:明确写入提取目标,
// 只读/验证命令不误报,重定向 /dev/null 不算写。
func TestShellWriteTargets(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{"ls -la", nil},
		{"go test ./...", nil},
		{"go test ./... > /dev/null", nil},
		{"echo hi > out.txt", []string{"out.txt"}},
		{"echo hi >> logs/a.log", []string{"logs/a.log"}},
		{"sed -i 's/a/b/' x.go y.go", []string{"x.go", "y.go"}},
		{"cp a.txt b.txt", []string{"b.txt"}},
		{"mv a.txt dir/b.txt && rm c.txt", []string{"dir/b.txt", "c.txt"}},
		{"cd sub && touch new.txt", []string{"sub/new.txt"}},
		{"gofmt -w main.go", []string{"main.go"}},
		{"git checkout -- .", []string{""}},
		{"cat a.txt | tee b.txt", []string{"b.txt"}},
	}
	for _, c := range cases {
		got := ShellWriteTargets(c.cmd, "")
		if len(got) != len(c.want) {
			t.Errorf("ShellWriteTargets(%q)=%v,期望 %v", c.cmd, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("ShellWriteTargets(%q)=%v,期望 %v", c.cmd, got, c.want)
				break
			}
		}
	}
	if got := ShellWriteTargets("touch a.txt", "mod"); len(got) != 1 || got[0] != "mod/a.txt" {
		t.Errorf("dir 参数应叠加: %v", got)
	}
}
