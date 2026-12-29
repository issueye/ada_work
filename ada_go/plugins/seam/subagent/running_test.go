package subagent_test

// 批3 运行注册表:排队 steer 先排入、子会话建好后 flush;
// 运行中 steer 真送达;已结束/未登记明示失败不假成功;
// stop 只取消找到的那一条;注销后清单为空(重启口径)。

import (
	"errors"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
)

func TestRunningRegistrySteerQueueThenDeliver(t *testing.T) {
	reg := subagent.NewRegistry()
	cancelled := false
	finish := reg.Track(subagent.ActiveInfo{
		HandleID: "call-1", ParentSessionID: "p1", Agent: "explore",
		Description: "查前端", Async: true,
	}, func() { cancelled = true })

	// 排队期(子会话未建):steer 排入,不假装送达。
	d, err := reg.Steer("call-1", "", "重点看移动端")
	if err != nil || d != subagent.SteerQueued {
		t.Fatalf("排队 steer = %q %v", d, err)
	}
	if got := reg.Active("p1"); len(got) != 1 || got[0].State != "queued" {
		t.Fatalf("Active = %+v", got)
	}
	if got := reg.Active("other"); len(got) != 0 {
		t.Fatalf("别的父会话不应列到: %+v", got)
	}

	// 子会话建好:积压 flush,之后 steer 真送达。
	var delivered []string
	pending := reg.BindChild("call-1", "child-1", func(text string) error {
		delivered = append(delivered, text)
		return nil
	})
	if len(pending) != 1 || pending[0] != "重点看移动端" {
		t.Fatalf("pending = %v", pending)
	}
	d, err = reg.Steer("", "child-1", "再补一句")
	if err != nil || d != subagent.SteerDelivered {
		t.Fatalf("运行 steer = %q %v", d, err)
	}
	if len(delivered) != 1 || delivered[0] != "再补一句" {
		t.Fatalf("delivered = %v", delivered)
	}
	if got := reg.Active("p1"); len(got) != 1 || got[0].State != "running" ||
		got[0].ChildSessionID != "child-1" {
		t.Fatalf("Active running = %+v", got)
	}

	// stop 找到才取消;注销后 steer/stop 都明示无此运行。
	if !reg.Stop("call-1", "") || !cancelled {
		t.Fatal("stop 应取消该运行")
	}
	finish()
	finish() // 幂等
	if got := reg.Active(""); len(got) != 0 {
		t.Fatalf("注销后应为空: %+v", got)
	}
	if _, err := reg.Steer("call-1", "child-1", "迟到"); err == nil {
		t.Fatal("已结束 steer 应明示失败")
	}
	if reg.Stop("call-1", "") {
		t.Fatal("已结束 stop 不应假成功")
	}
}

func TestRunningRegistrySteerEndpointError(t *testing.T) {
	reg := subagent.NewRegistry()
	finish := reg.Track(subagent.ActiveInfo{HandleID: "c2", ParentSessionID: "p"}, nil)
	defer finish()
	reg.BindChild("c2", "child-2", func(string) error {
		return errors.New("子代理已结束")
	})
	if _, err := reg.Steer("c2", "", "hi"); err == nil {
		t.Fatal("注入端点报错应透传失败,不报 delivered")
	}
	if _, err := reg.Steer("c2", "", "  "); err == nil {
		t.Fatal("空 steer 应拒绝")
	}
	if reg.Stop("c2", "") {
		t.Fatal("无 cancel 的运行 stop 应报 false,不假成功")
	}
}

// 真机 bug 回归:模型工具调用 id 跨步/跨轮可重复,直接当
// 句柄会撞号——后派发者 Track 被静默丢弃、先结束者注销后
// 它还在跑却 steer 报 EINVAL 不在运行中。UniqueHandle 必须
// 每次不同;旧撞号残留时子会话 id 精确匹配优先、BindChild
// 不劫持已绑条目,消息不送进错误子代理。
func TestRunningRegistryHandleCollision(t *testing.T) {
	reg := subagent.NewRegistry()
	h1, h2 := reg.UniqueHandle("call_synth_1"), reg.UniqueHandle("call_synth_1")
	if h1 == h2 || h1 == "call_synth_1" {
		t.Fatalf("UniqueHandle 应唯一化: %q %q", h1, h2)
	}
	f1 := reg.Track(subagent.ActiveInfo{HandleID: h1, ParentSessionID: "p"}, nil)
	f2 := reg.Track(subagent.ActiveInfo{HandleID: h2, ParentSessionID: "p"}, nil)
	var got1, got2 []string
	reg.BindChild(h1, "child-1", func(s string) error { got1 = append(got1, s); return nil })
	reg.BindChild(h2, "child-2", func(s string) error { got2 = append(got2, s); return nil })
	// 先结束者注销不影响后派发者(原 bug 形态)。
	f1()
	if d, err := reg.Steer(h2, "child-2", "当前完成情况"); err != nil || d != subagent.SteerDelivered {
		t.Fatalf("后派发者 steer 应送达: %q %v", d, err)
	}
	if len(got2) != 1 || len(got1) != 0 {
		t.Fatalf("应只送达 child-2: got1=%v got2=%v", got1, got2)
	}
	// 句柄与子会话不一致时不错投:拿 h2+child-1 应明示失败。
	if _, err := reg.Steer(h2, "child-1", "错投"); err == nil {
		t.Fatal("handle/child 不一致不应送达")
	}
	// BindChild 不劫持已绑别的子会话的条目。
	if pending := reg.BindChild(h2, "child-9", func(string) error { return nil }); pending != nil {
		t.Fatalf("劫持绑定应拒绝: %v", pending)
	}
	if _, err := reg.Steer(h2, "child-2", "还在"); err != nil {
		t.Fatalf("原绑定应保持: %v", err)
	}
	f2()
}
