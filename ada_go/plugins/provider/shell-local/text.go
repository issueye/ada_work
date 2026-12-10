package shelllocal

// 子进程输出的编码归一。
//
// 为什么要在 provider 里做:Windows 上 `cmd.exe` 的内建命令(echo / dir / 批处理里的
// 提示文字)按**控制台代码页**写管道,中文系统上就是 GBK。这些字节原样变成 string
// 之后不是合法 UTF-8,过 JSON 边界时被替换成 U+FFFD——界面上就是一片「���」。
//
// 转码而不是「让子进程输出 UTF-8」:控制台代码页是进程级状态,chcp 在没有控制台的
// 宿主(GUI 起的 agent)里根本设不上;而不同程序写管道用的编码还不一样(cmd 的内建
// 命令用 OEM、python 默认用 ANSI、git 与 node 用 UTF-8)。读这一侧归一最省事,
// 也不用给用户追加任何配置。

import "unicode/utf8"

// decodeText 把一次输出转成 UTF-8。
//
// 已经是合法 UTF-8 的原样返回:现代工具链(git、node、配了 PYTHONUTF8 的 python)
// 走这条,零成本。只有不合法时(几乎只剩旧式 Windows 程序)才查代码页。
func decodeText(b []byte) []byte {
	if len(b) == 0 || utf8.Valid(b) {
		return b
	}
	return decodeLegacyText(b)
}
