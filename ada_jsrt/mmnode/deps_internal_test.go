package mmnode

import "testing"

// 版本判定只防装错大版本,但 ^0 的上界、部分版本与复合条件不能判错:
// 判错的方向必须是拒绝(作者改精确版本),不能是放行。
func TestVersionSatisfies(t *testing.T) {
	cases := []struct {
		want, got string
		ok        bool
	}{
		{"1.2.3", "1.2.3", true},
		{"1.2.3", "1.2.4", false},
		{"v1.2.3", "1.2.3", true},
		{"^1.2.3", "1.9.0", true},
		{"^1.2.3", "2.0.0", false},
		{"^1.2.3", "1.2.2", false},
		{"^0.2.3", "0.2.9", true},
		{"^0.2.3", "0.3.0", false},
		{"^0.0.3", "0.0.3", true},
		{"^0.0.3", "0.0.4", false},
		{"^1", "1.5.0", true},
		{"^0", "0.9.9", true},
		{"~1.2.3", "1.2.9", true},
		{"~1.2.3", "1.3.0", false},
		{"~1", "1.9.0", true},
		{"1", "1.9.0", true},
		{"1.2", "1.2.9", true},
		{"1.2", "1.3.0", false},
		{"1.x", "1.9.0", true},
		{"1.2.x", "1.2.0", true},
		{"*", "9.9.9", true},
		{"latest", "9.9.9", true},
		{">=1.2.0 <2.0.0", "1.5.0", true},
		{">=1.2.0 <2.0.0", "2.0.0", false},
		{"^1.0.0 || ^2.0.0", "2.0.0", false}, // 判定不了的写法拒绝,不放行
		{"file:../tiny", "1.0.0", false},
		{"workspace:*", "1.0.0", false},
	}
	for _, c := range cases {
		if got := versionSatisfies(c.want, c.got); got != c.ok {
			t.Errorf("versionSatisfies(%q, %q) = %v,期望 %v", c.want, c.got, got, c.ok)
		}
	}
}

// bundle 文件名必须对不同说明符唯一:a/b 与 a_b 只差一个分隔符。
func TestDepFileNameUnique(t *testing.T) {
	seen := map[string]string{}
	for _, spec := range []string{"a/b", "a_b", "@acme/util", "_acme_util", "tiny", "tiny/sub"} {
		name := depFileName(spec)
		if prev, dup := seen[name]; dup {
			t.Fatalf("说明符 %q 与 %q 撞名 %q", spec, prev, name)
		}
		seen[name] = spec
		if depFileName(spec) != name {
			t.Fatalf("depFileName(%q) 不确定", spec)
		}
	}
}
