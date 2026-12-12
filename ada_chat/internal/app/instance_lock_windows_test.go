//go:build windows

package app

// 进程快照判据的回归:访问被拒时,快照里没有 PID 就必须按「已死」处理,
// 否则一次强杀留下的残锁会拿「无法判断」把用户挡在门外。

import (
	"os"
	"testing"
)

func TestPIDInSnapshot(t *testing.T) {
	if found, known := pidInSnapshot(os.Getpid()); !known || !found {
		t.Fatalf("当前进程应出现在快照里: found=%v known=%v", found, known)
	}
	if found, known := pidInSnapshot(999999); !known || found {
		t.Fatalf("不存在的 PID 不应出现在快照里: found=%v known=%v", found, known)
	}
}
