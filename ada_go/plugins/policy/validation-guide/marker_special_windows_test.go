//go:build windows

package validationguide

import "os"

// makeSpecialMarker 在 path 处造一个非普通文件标记。
// Windows 无 Mkfifo(syscall.Mkfifo 未定义,运行时 GOOS 判断
// 挡不住编译期符号缺失),用同名目录等价覆盖「标记不是
// 可读普通文件」的防御路径。
func makeSpecialMarker(path string) error {
	return os.MkdirAll(path, 0o755)
}
