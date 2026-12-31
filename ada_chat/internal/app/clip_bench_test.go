package app

import (
	"strings"
	"testing"
)

// BenchmarkClipLongText 量长文裁 80 字的成本(批2:只扫前缀,
// 不对全文 Fields+Join+转 []rune)。
func BenchmarkClipLongText(b *testing.B) {
	text := strings.Repeat("已核对相关模块的调用链与状态投影,结论与预期一致。\n", 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Clip(text, 80)
	}
}
