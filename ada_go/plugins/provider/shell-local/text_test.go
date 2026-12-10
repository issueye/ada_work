package shelllocal

// 输出编码归一的测试。
//
// 平台无关的部分在这里:合法 UTF-8 原样返回、任意非法字节都不会 panic 且结果可编码。
// 具体的代码页解码放在 text_windows_test.go(需要 zh-CN 代码页才有意义)。

import (
	"bytes"
	"testing"
	"unicode/utf8"
)

// TestDecodeTextKeepsUTF8 守住热路径:合法 UTF-8 一个字节都不动。
//
// 这条重要,因为现代工具链(git、node、配了 PYTHONUTF8 的 python)都输出 UTF-8;
// 归一不该给它们带来任何变化,也不该改写内容。
func TestDecodeTextKeepsUTF8(t *testing.T) {
	in := []byte("中文输出 ok\n")
	if got := decodeText(in); !bytes.Equal(got, in) {
		t.Fatalf("合法 UTF-8 应原样返回,得到 %q", got)
	}
	if got := decodeText(nil); got != nil {
		t.Fatalf("空输入应原样返回,得到 %v", got)
	}
}

// TestDecodeTextAlwaysValid 守住「输出永远不会带着非法字节往上走」:
// 非法字节必须在这里被消化掉,否则 JSON 边界会把它替换成 U+FFFD,
// 界面上就是一片「���」。
func TestDecodeTextAlwaysValid(t *testing.T) {
	cases := [][]byte{
		{0xD6, 0xD0, 0xCE, 0xC4},         // GBK 的「中文」
		{0xFF, 0xFE, 0x00, 0x41},         // 不是任何常见文本编码
		{0x00, 0x01, 0x02, 0x03},         // 控制字符
		{0x41, 0x80, 0x42},               // 夹杂高位字节
		append([]byte("前缀"), 0x80, 0x80), // 合法开头 + 非法尾巴(流式分块的典型形态)
	}
	for _, in := range cases {
		got := decodeText(in)
		if !utf8.Valid(got) {
			t.Fatalf("% x 归一后仍不是合法 UTF-8: % x", in, got)
		}
	}
}
