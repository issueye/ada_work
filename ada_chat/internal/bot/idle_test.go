package bot

// 本文件守住「一轮不要被总时长误杀」:只有连续 idle 没有新进展才中止,
// 有事件时一直续命;总上限由 maxCtx 兜底(另测)。

import (
	"context"
	"testing"
	"time"
)

// TestWatchIdleCancelsAfterSilence 沉默超过 idle 就取消,并标记 idleHit。
func TestWatchIdleCancelsAfterSilence(t *testing.T) {
	s := &Supervisor{}
	r := &instance{}
	r.touch()
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	go s.watchIdle(r, 1, 40*time.Millisecond, ctx, cancel, stop)

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("沉默超过 idle 后应取消这一轮")
	case <-stop:
		t.Fatalf("未关闭 stop 时看门狗不应自行退出")
	}
	if !r.idleHit.Load() {
		t.Fatalf("取消原因应标记为 idle")
	}
}

// TestWatchIdleKeepsProgress 持续有进展时看门狗不得取消。
func TestWatchIdleKeepsProgress(t *testing.T) {
	s := &Supervisor{}
	r := &instance{}
	r.touch()
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	go s.watchIdle(r, 1, 80*time.Millisecond, ctx, cancel, stop)

	// 每 20ms 打一次点,持续 400ms:远超 idle,但不该被取消。
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		r.touch()
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case <-ctx.Done():
		t.Fatalf("持续有进展时不应取消这一轮")
	default:
	}
	close(stop)
	cancel()
}

// TestWatchIdlePerTurn 守住同机器人多会话并发：turn 2 一直有进展不能替 turn 1
// 续命，turn 1 自己的活动才刷新它的空闲计时。
func TestWatchIdlePerTurn(t *testing.T) {
	s := &Supervisor{}
	r := &instance{}
	r.touchTurn(1)
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	go s.watchIdle(r, 1, 60*time.Millisecond, ctx, cancel, stop)

	deadline := time.Now().Add(time.Second)
	for {
		select {
		case <-ctx.Done():
			goto canceled
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("turn 2 的进展不应替 turn 1 续命")
		}
		r.touchTurn(2)
		time.Sleep(15 * time.Millisecond)
	}

canceled:
	if !r.turnIdleHit(1) {
		t.Fatal("turn 1 沉默超时后应标记自己的 idle")
	}
	if r.turnIdleHit(2) {
		t.Fatal("turn 2 仍在进账，不应被标记 idle")
	}
	cancel()
	close(stop)
}
