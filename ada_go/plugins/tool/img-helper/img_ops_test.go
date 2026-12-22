package imghelper

import "testing"

// TestToVPath 守住模型路径到 fs 虚拟路径的归一规则(与 text-helper 的 asPath 一致)。
func TestToVPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
		bad  bool
	}{
		{"a.png", "/workspace/a.png", false},
		{`sub\a.png`, "/workspace/sub/a.png", false},
		{"/workspace/a.png", "/workspace/a.png", false},
		{"/tmp/a.png", "/tmp/a.png", false},
		{"/host/E:/x/a.png", "/host/E:/x/a.png", false},
		{`E:\codes\a.png`, "/host/E:/codes/a.png", false},
		{"E:/codes/a.png", "/host/E:/codes/a.png", false},
		{"/home/u/a.png", "/host/home/u/a.png", false},
		{"", "", true},
		{"a\x00b", "", true},
		{`\\server\share\a.png`, "", true},
		{"E:relative.png", "", true},
	}
	for _, c := range cases {
		got, err := toVPath(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("toVPath(%q) 应报错，得到 %q", c.in, got)
			}
			continue
		}
		if err != nil || string(got) != c.want {
			t.Errorf("toVPath(%q) = %q, %v，期望 %q", c.in, got, err, c.want)
		}
	}
}

// TestResolveFormat 守住输出格式归一与 out 扩展名推断。
func TestResolveFormat(t *testing.T) {
	cases := []struct {
		raw, def, out, want string
		bad                 bool
	}{
		{"", "png", "", "png", false},
		{"", "", "a.png", "png", false},
		{"", "", "a.JPG", "jpeg", false},
		{"jpg", "", "a.png", "jpeg", false},
		{"JPEG", "", "", "jpeg", false},
		{"gif", "", "", "", true},
		{"", "", "a.bin", "", false},
	}
	for _, c := range cases {
		got, err := resolveFormat(c.raw, c.def, c.out)
		if c.bad {
			if err == nil {
				t.Errorf("resolveFormat(%q,%q,%q) 应报错", c.raw, c.def, c.out)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("resolveFormat(%q,%q,%q) = %q,%v，期望 %q", c.raw, c.def, c.out, got, err, c.want)
		}
	}
}
