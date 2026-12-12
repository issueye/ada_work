//go:build windows

package shelllocal

// Windows 代码页解码的测试:只有当系统代码页是中文(936)时,
// GBK 字节解出来才是「中文」;其它区域设置下这条没有可断言的期望,
// 直接跳过并说清原因,免得在 CI 的 en-US runner 上变成假失败。

import (
	"syscall"
	"testing"
)

const codePageGBK = 936

func systemCodePage(t *testing.T) uint32 {
	t.Helper()
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("Get" + "A" + "CP").Call()
	return uint32(r)
}

// TestDecodeLegacyTextGBK 守住旧式代码页的解码本身。
func TestDecodeLegacyTextGBK(t *testing.T) {
	if cp := systemCodePage(t); cp != codePageGBK {
		t.Skipf("系统 ANSI 代码页是 %d,不是 936:GBK 字节在这里没有确定的期望值", cp)
	}
	// 「中文」的 GBK 编码。
	got := decodeLegacyText([]byte{0xD6, 0xD0, 0xCE, 0xC4})
	if string(got) != "中文" {
		t.Fatalf("GBK 解码应得「中文」,得到 %q(% x)", got, got)
	}
}
