package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// InstanceLock 是单实例锁：项目组的团队记忆/任务应用假设只有一个宿主写者。
//
// 锁文件放在 state.json 同目录。进程崩溃留下锁时，超过 24 小时的锁视为陈旧；
// 正常退出由 Release 删除。没有它时团队功能会退化成多写者，因此启动即拒绝。
type InstanceLock struct {
	path string
	file *os.File
}

// AcquireInstanceLock 获取单实例锁；已有活锁时返回明确错误。
func AcquireInstanceLock() (*InstanceLock, error) {
	statePath, err := StateFilePath()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(statePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "instance.lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(strconv.Itoa(os.Getpid()) + "\n" + time.Now().Format(time.RFC3339))
			return &InstanceLock{path: path, file: f}, nil
		}
		if !os.IsExist(err) {
			return nil, fmt.Errorf("创建单实例锁失败: %w", err)
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			continue
		}
		if time.Since(info.ModTime()) < 24*time.Hour {
			raw, _ := os.ReadFile(path)
			return nil, fmt.Errorf("Ada Chat 已在运行（锁 %s，内容 %s）；项目组需要单宿主", path, string(raw))
		}
		// 陈旧锁：只清一次，避免和另一个刚启动的进程互相删锁。
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("清理陈旧单实例锁失败: %w", err)
		}
	}
	return nil, fmt.Errorf("无法获取单实例锁: %s", path)
}

// Release 删除锁文件；重复调用安全。
func (l *InstanceLock) Release() {
	if l == nil {
		return
	}
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	_ = os.Remove(l.path)
}
