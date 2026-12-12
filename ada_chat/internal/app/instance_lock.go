package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// InstanceLock 是单实例锁：项目组的团队记忆/任务应用假设只有一个宿主写者。
//
// 锁文件放在 state.json 同目录。正常退出由 Release 删除；**崩溃或被强杀时
// 锁会留下**，所以获取时要判断它是否还属于一个活进程:
//   - 锁里的 PID 已不存在 → 陈旧，直接接管(这是主判据；Windows 上
//     OpenProcess 被拒时再用进程快照复核，见 instance_lock_windows.go)；
//   - PID 还在(或无法判断) → 只要不是太旧就拒绝；
//   - 24 小时是兜底:应付锁内容损坏、PID 被复用且恰好活着这类判不掉的情况。
//
// 早先只有 24 小时这一条，于是一次崩溃会让应用**最长 24 小时起不来**——
// 用户看到的正是「双击没反应，日志说已在运行但进程并不存在」。
type InstanceLock struct {
	path string
	file *os.File
}

// lockStaleAfter 是「判不掉时」的兜底过期时间。
const lockStaleAfter = 24 * time.Hour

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
	for attempt := 0; attempt < 3; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(strconv.Itoa(os.Getpid()) + "\n" + time.Now().Format(time.RFC3339))
			return &InstanceLock{path: path, file: f}, nil
		}
		if !os.IsExist(err) {
			return nil, fmt.Errorf("创建单实例锁失败: %w", err)
		}
		raw, _ := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if statErr != nil {
			// 读的瞬间被别的进程删掉了:重试一次即可。
			continue
		}
		if live, reason := lockIsLive(raw, info.ModTime()); live {
			return nil, fmt.Errorf(
				"Ada Chat 已在运行（锁 %s，%s）。\n"+
					"如果确认没有正在运行的窗口(例如上次被强制结束)，删除这个文件后即可启动。",
				path, reason)
		}
		// 陈旧锁：只在确认持有者已死时才删,避免误删刚启动的实例。
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("清理陈旧单实例锁失败: %w", err)
		}
	}
	return nil, fmt.Errorf("无法获取单实例锁: %s", path)
}

// lockIsLive 判断一把锁是否仍被活着的进程持有；第二个返回值是给人看的说明。
//
// 顺序很重要:先看 PID(能立刻识别崩溃残锁),再看年龄(兜底)。
// 反过来会让残锁白白挡住 24 小时。
func lockIsLive(raw []byte, mod time.Time) (bool, string) {
	age := time.Since(mod)
	pid, pidErr := parseLockPID(raw)
	if pidErr == nil {
		alive, known := processAlive(pid)
		if known && !alive {
			return false, fmt.Sprintf("持有进程 %d 已不存在，按陈旧锁接管", pid)
		}
		if known && alive && age < lockStaleAfter {
			return true, fmt.Sprintf("进程 %d 正在运行，锁写入于 %s", pid, mod.Format(time.RFC3339))
		}
	}
	// 判不掉(锁内容损坏 / 权限不足 / PID 已重生):用年龄兜底。
	if age < lockStaleAfter {
		return true, fmt.Sprintf("锁写入于 %s（内容 %q，无法判断持有者）", mod.Format(time.RFC3339), clipLockRaw(raw))
	}
	return false, "锁已超过 24 小时，按陈旧锁接管"
}

// parseLockPID 从锁文件里读第一行的 PID。
func parseLockPID(raw []byte) (int, error) {
	line := strings.TrimSpace(string(raw))
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	pid, err := strconv.Atoi(line)
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("锁内容里没有合法 PID")
	}
	return pid, nil
}

// clipLockRaw 把锁内容压成一行短文本,只为错误信息可读。
func clipLockRaw(raw []byte) string {
	s := strings.Join(strings.Fields(string(raw)), " ")
	if len([]rune(s)) > 60 {
		s = string([]rune(s)[:60]) + "…"
	}
	return s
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
