package app

import (
	"strings"
	"testing"
)

// clipReference 是批2 前的旧算法,等价守卫的对照真相。
func clipReference(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func TestClipMatchesReference(t *testing.T) {
	cases := []string{
		"", " ", "   ", "a", "hello world", "  hello   world  ",
		"第一行\n第二行\t第三行\r\n第四行",
		"已核对相关模块的调用链与状态投影,结论与预期一致,继续推进下一项。",
		strings.Repeat("长文本内容用于截断验证。", 40),
		strings.Repeat("word ", 60),
		"全角　空格　分隔的文本内容继续延伸到足够长以便截断验证",
		"不换行 空格 分隔",
		"a\xffb\xfec 非法字节混排的长文本继续延伸到足够长",
		"\xff\xfe",
		"尾随空白的长文本内容继续延伸到足够长以便截断验证   ",
		"emoji 😀😀😀 与中文混排的长文本内容继续延伸到足够长",
		"ab c", "ab  c", "a b c d e f g h i j k",
	}
	for _, s := range cases {
		for _, n := range []int{0, 1, 2, 3, 5, 8, 24, 80, 200} {
			if got, want := Clip(s, n), clipReference(s, n); got != want {
				t.Errorf("Clip(%q, %d) = %q, want %q", s, n, got, want)
			}
		}
	}
}
