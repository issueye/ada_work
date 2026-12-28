//go:build windows

package app

import "os"

// openMarkerFile 打开标记文件。Windows 文件系统没有 FIFO
// 阻塞打开问题,普通 Open 即可;类型与同一文件校验在
// readMarkerFile 里做。
func openMarkerFile(path string) (*os.File, error) {
	return os.Open(path)
}
