package bot

import (
	"testing"
)

// TestStopDetachesMembers 守住共享实例的摘除语义:「移除机器人」只是把它从成员集里
// 拿掉,同实例的其它机器人继续用这个进程;最后一个成员离开才结束实例。
func TestStopDetachesMembers(t *testing.T) {
	s := &Supervisor{instances: map[string]*instance{}}
	r := &instance{key: "ws", bots: map[int]struct{}{1: {}, 2: {}}}
	s.instances["ws"] = r

	if err := s.Stop(1); err != nil {
		t.Fatalf("停成员失败: %v", err)
	}
	if _, ok := r.bots[1]; ok {
		t.Fatalf("被移除的机器人不应再是成员")
	}
	if len(r.bots) != 1 {
		t.Fatalf("应还剩 1 个成员,实际 %d", len(r.bots))
	}
	if _, ok := s.instances["ws"]; !ok {
		t.Fatalf("还有成员时实例不应消失")
	}
	if r.stopping.Load() {
		t.Fatalf("还有成员时实例不应被标记停止")
	}

	if err := s.Stop(2); err != nil {
		t.Fatalf("停最后一个成员失败: %v", err)
	}
	if _, ok := s.instances["ws"]; ok {
		t.Fatalf("最后一个成员离开后实例应消失")
	}
	if !r.stopping.Load() {
		t.Fatalf("最后一个成员离开后实例应被标记停止")
	}

	// 已经在的机器人可能被再次移除(例如界面重复点击):重复调用应当幂等。
	if err := s.Stop(2); err != nil {
		t.Fatalf("重复停止应幂等: %v", err)
	}
}
