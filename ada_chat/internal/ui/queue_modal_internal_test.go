package ui

// 队列弹窗与任务弹窗互斥切换不叠层（深度≤1）：队列里点
// 计划「查看任务」先关队列再开任务；反之开队列关任务。

import "testing"

func TestQueueModalTaskModalSwitchMutex(t *testing.T) {
	u := &UI{}
	u.openQueueModal()
	if !u.queueModalUp || u.taskModalUp {
		t.Fatalf("开队列弹窗状态不对: queue=%v task=%v", u.queueModalUp, u.taskModalUp)
	}
	// 计划条目查看任务：切换不叠层。
	u.queueModalUp = false
	u.openTaskModal(10, 31, "t13")
	if u.queueModalUp || !u.taskModalUp ||
		u.taskModalSessionID != 10 || u.taskModalTurn != 31 || u.taskModalCallID != "t13" {
		t.Fatalf("切任务弹窗状态不对: %+v", u)
	}
	u.openQueueModal()
	if !u.queueModalUp || u.taskModalUp {
		t.Fatalf("切回队列弹窗应关任务弹窗: queue=%v task=%v", u.queueModalUp, u.taskModalUp)
	}
}
