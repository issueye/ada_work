//go:build !windows

package app

import (
	"os"
	"syscall"
)

// openMarkerFile 非阻塞打开标记文件(批5 TOCTOU):stat 判定
// 普通文件后、open 前文件被换成 FIFO 时,普通 Open 会阻塞
// 等待写入方,把接活流程挂死;O_NONBLOCK 让 open 立即返回,
// 随后 fstat 非普通文件即拒绝。普通文件读不受影响。
func openMarkerFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
