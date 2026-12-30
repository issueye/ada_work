//go:build !windows

package validationguide

import "syscall"

// makeSpecialMarker 在 path 处造一个非普通文件标记:FIFO。
// 发现逻辑不能阻塞在 open 上,必须明示不是普通文件。
func makeSpecialMarker(path string) error {
	return syscall.Mkfifo(path, 0o644)
}
