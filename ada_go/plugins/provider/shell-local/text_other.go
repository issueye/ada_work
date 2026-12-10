//go:build !windows

package shelllocal

// decodeLegacyText 在非 Windows 上什么都不做:sh / bash 的输出本来就是 UTF-8。
//
// 保留这个函数是为了让 text.go 只有一份判断逻辑——「不合法才转码」在任何平台都成立,
// 只是转码的实现分平台。
func decodeLegacyText(b []byte) []byte { return b }
