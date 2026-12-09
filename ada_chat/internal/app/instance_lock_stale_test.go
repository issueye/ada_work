package app

// 单实例锁必须能识别「持有者已死」的残锁。
//
// 故障现象(用户报的):双击 ada_chat.exe 没反应,日志说
//
//	Ada Chat 已在运行（锁 ...instance.lock，内容 18560 2026-12-09T15:28:08）
//
// 但 PID 18560 早已不存在 —— 上次被强制结束留下的残锁。早先只有「24 小时」这一条
// 陈旧判据,于是一次崩溃会让应用最长 24 小时起不来。

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// deadPID 找一个**确定已死**的 PID:取当前进程号并加一个大偏移。
//
// 不用 0/1 这类特殊值:0 在部分平台表示「进程组」,1 是 init。
func deadPID(t *testing.T) int {
	t.Helper()
	// 先确认这个大偏移确实不存在,避免恰好撞上活进程让测试变成假阴性。
	for _, cand := range []int{999999, 888888, 777777} {
		if alive, known := processAlive(cand); known && !alive {
			return cand
		}
	}
	t.Skip("找不到确定已死的 PID,跳过")
	return 0
}

// TestLockStaleWhenOwnerDead 守住主修复:持有者已死的锁按陈旧处理,不挡启动。
func TestLockStaleWhenOwnerDead(t *testing.T) {
	pid := deadPID(t)
	raw := []byte(strconv.Itoa(pid) + "\n" + time.Now().Format(time.RFC3339))
	// 关键:锁是**刚刚**写的(远不到 24 小时),扔应按陈旧接管。
	live, reason := lockIsLive(raw, time.Now())
	if live {
		t.Fatalf("持有者已死时不该判定为活锁(会把应用挡在门外): %s", reason)
	}
}

// TestLockLiveWhenOwnerAlive 守住反向:自己持锁时不能被当成陈旧锁。
func TestLockLiveWhenOwnerAlive(t *testing.T) {
	raw := []byte(strconv.Itoa(os.Getpid()) + "\n" + time.Now().Format(time.RFC3339))
	live, reason := lockIsLive(raw, time.Now())
	if !live {
		t.Fatalf("当前进程持锁时不该判定为陈旧(会让两个宿主同时写): %s", reason)
	}
}

// TestLockUnparsableFallsBackToAge 守住兜底:锁内容损坏时按年龄判。
func TestLockUnparsableFallsBackToAge(t *testing.T) {
	raw := []byte("这不是 PID\n有些垃圾内容")
	if live, reason := lockIsLive(raw, time.Now()); !live {
		t.Fatalf("内容损坏但很新时应保守当作活锁: %s", reason)
	}
	if live, reason := lockIsLive(raw, time.Now().Add(-25*time.Hour)); live {
		t.Fatalf("内容损坏且超过 24 小时应接管: %s", reason)
	}
}

// TestParseLockPID 守住锁文件格式(第一行 PID,第二行时间)。
func TestParseLockPID(t *testing.T) {
	cases := []struct {
		raw     string
		want    int
		wantErr bool
	}{
		{"1234\n2026-12-09T15:28:08+08:00", 1234, false},
		{"1234\r\n2026-12-09T15:28:08+08:00", 1234, false},
		{"  42  ", 42, false},
		{"", 0, true},
		{"abc\n2026", 0, true},
		{"0", 0, true},
		{"-5", 0, true},
	}
	for _, c := range cases {
		got, err := parseLockPID([]byte(c.raw))
		if c.wantErr {
			if err == nil {
				t.Fatalf("%q 应报错,得到 %d", c.raw, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%q: want %d, got %d (err=%v)", c.raw, c.want, got, err)
		}
	}
}

// TestAcquireTakesOverDeadLock 端到端:桌面上真的留一把残锁时,获取应成功。
func TestAcquireTakesOverDeadLock(t *testing.T) {
	dir := t.TempDir()
	restore := SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restore)
	statePath := filepath.Join(dir, "state.json")
	restoreState := SetStatePath(statePath)
	t.Cleanup(restoreState)

	// 造一把「刚刚写的、持有者已死」的锁——正是崩溃后的现场。
	lockPath := filepath.Join(dir, "instance.lock")
	if err := os.WriteFile(lockPath,
		[]byte(strconv.Itoa(deadPID(t))+"\n"+time.Now().Format(time.RFC3339)), 0o600); err != nil {
		t.Fatal(err)
	}

	lock, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("持有者已死时应当接管残锁,实际被挡住: %v", err)
	}
	t.Cleanup(lock.Release)

	// 接管后锁文件属于当前进程。
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := parseLockPID(raw)
	if err != nil || pid != os.Getpid() {
		t.Fatalf("接管后锁应属于当前进程: pid=%d err=%v", pid, err)
	}

	// 第二次获取必须失败:单实例语义不能被这次修复破坏。
	if _, err := AcquireInstanceLock(); err == nil {
		t.Fatal("已经持锁时第二次获取应当失败")
	}
}
