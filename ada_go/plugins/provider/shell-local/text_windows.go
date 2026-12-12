//go:build windows

package shelllocal

// Windows 的旧式代码页解码。
//
// 用 syscall 直接调 kernel32 的 MultiByteToWideChar,而不是引入
// golang.org/x/text:编译期不需要 CGO、也不新增第三方依赖(AGENTS §12 要求
// 新依赖走 ADR),代价只是这几十行。

import (
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// 代码页常量。OEMCP 是控制台默认页（cmd.exe 内建命令用它），
// ANSI 页是系统默认的旧式代码页（python 之类默认用它）。
const (
	codePageANSI  = 0
	codePageOEMCP = 1
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")
)

// decodeLegacyText 用代码页把非 UTF-8 的输出转成 UTF-8。
//
// 两种代码页都试,取「可疑字符更少」的那一份:两者都能把任意字节映射成字符,
// 所以只能按结果打分。可疑 = 控制字符(除制表/换行/回车)与替换符——用错代码页时
// 最典型的表现就是冒出成片的控制字符或乱码。
func decodeLegacyText(b []byte) []byte {
	ansi, _ := decodeWithCodePage(codePageANSI, b)
	oem, _ := decodeWithCodePage(codePageOEMCP, b)
	if suspicious(oem) < suspicious(ansi) {
		return oem
	}
	return ansi
}

// decodeWithCodePage 把 b 按 cp 解成 UTF-8;第二个返回值是「解出来的字符数」,
// 为 0 说明这段字节在该代码页下没有可解的内容。
func decodeWithCodePage(cp uint32, b []byte) ([]byte, int) {
	size := int(cpMultiByteToWideChar(cp, b, nil, 0))
	if size <= 0 {
		return b, 0
	}
	wide := make([]uint16, size)
	if int(cpMultiByteToWideChar(cp, b, wide, size)) != size {
		return b, 0
	}
	runes := utf16.Decode(wide)
	// UTF-16 里的孤立代理项 Decode 会替换成 U+FFFD,这里逐字符拼回去更稳。
	out := make([]byte, 0, len(b))
	for _, r := range runes {
		out = utf8.AppendRune(out, r)
	}
	return out, len(runes)
}

func cpMultiByteToWideChar(cp uint32, b []byte, dst []uint16, dstLen int) int32 {
	var src *byte
	if len(b) > 0 {
		src = &b[0]
	}
	var out *uint16
	if dstLen > 0 && len(dst) > 0 {
		out = &dst[0]
	}
	var cbMulti int32
	if len(b) > 0 {
		cbMulti = int32(len(b))
	}
	r, _, _ := procMultiByteToWideChar.Call(
		uintptr(cp), 0,
		uintptr(unsafe.Pointer(src)), uintptr(cbMulti),
		uintptr(unsafe.Pointer(out)), uintptr(dstLen),
	)
	return int32(r)
}

// suspicious 数一段文本里「一看就不该出现」的字符:控制字符与替换符。
func suspicious(b []byte) int {
	n := 0
	for _, r := range string(b) {
		if r == utf8.RuneError {
			n++
			continue
		}
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			n++
		}
	}
	return n
}
