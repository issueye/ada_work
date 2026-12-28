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
