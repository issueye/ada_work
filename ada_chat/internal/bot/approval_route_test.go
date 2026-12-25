package bot

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// residentAndTaskInstances 造出「同一个机器人既有常驻实例、又有 copy 任务实例」的现场:
// 任务里弹出的审批和提问是从任务实例发出来的,通道也只在任务实例里。
func residentAndTaskInstances() (*Supervisor, *instance, *instance) {
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小B"}}}
	resident := &instance{key: "resident", bots: map[int]struct{}{1: {}},
		rpcApprovals: map[string]chan bool{}, rpcQuestions: map[string]chan []app.ItemAnswer{}}
	task := &instance{key: "resident|task:7", bots: map[int]struct{}{1: {}},
		rpcApprovals: map[string]chan bool{}, rpcQuestions: map[string]chan []app.ItemAnswer{}}
	s := &Supervisor{app: a, instances: map[string]*instance{"resident": resident, "resident|task:7": task}}
	return s, resident, task
}

// TestApproveRoutesToTaskInstance 守住「用户点了放行,任务侧就一定收得到」。
// 以前按机器人挑第一个实例:通道在任务实例却先命中常驻实例时,决定被静默丢掉,
// 任务侧只能等到 30 秒超时按拒绝处理。
func TestApproveRoutesToTaskInstance(t *testing.T) {
	s, resident, task := residentAndTaskInstances()
	for i := 0; i < 200; i++ {
		ch := make(chan bool, 1)
		task.rpcApprovals["approval:tc1"] = ch
		if err := s.Approve(1, "approval:tc1", true, ""); err != nil {
			t.Fatalf("放行失败: %v", err)
		}
		select {
		case allow := <-ch:
			if !allow {
				t.Fatal("送到的应是放行")
			}
		default:
			t.Fatalf("第 %d 次:用户的决定被丢掉了", i+1)
		}
	}
	if len(resident.rpcApprovals) != 0 || len(task.rpcApprovals) != 0 {
		t.Fatalf("通道应被取走: 常驻 %d 个, 任务 %d 个", len(resident.rpcApprovals), len(task.rpcApprovals))
	}
}

func TestAnswerRoutesToTaskInstance(t *testing.T) {
	s, resident, task := residentAndTaskInstances()
	answers := []app.ItemAnswer{{ID: "q1", Text: "用方案二"}}
	for i := 0; i < 200; i++ {
		ch := make(chan []app.ItemAnswer, 1)
		task.rpcQuestions["ask:1:1"] = ch
		if err := s.Answer(1, "ask:1:1", answers); err != nil {
			t.Fatalf("回答失败: %v", err)
		}
		select {
		case got := <-ch:
			if len(got) != 1 || got[0].Text != "用方案二" {
				t.Fatalf("回答内容不对: %+v", got)
			}
		default:
			t.Fatalf("第 %d 次:用户的回答被丢掉了", i+1)
		}
	}
	if len(resident.rpcQuestions) != 0 || len(task.rpcQuestions) != 0 {
		t.Fatalf("通道应被取走: 常驻 %d 个, 任务 %d 个", len(resident.rpcQuestions), len(task.rpcQuestions))
	}
}

// 常驻实例里的审批照常送达:按 id 路由不能把原来的路径改坏。
func TestApproveRoutesToResidentInstance(t *testing.T) {
	s, resident, task := residentAndTaskInstances()
	ch := make(chan bool, 1)
	resident.rpcApprovals["approval:tc2"] = ch
	if err := s.Approve(1, "approval:tc2", false, ""); err != nil {
		t.Fatalf("拒绝失败: %v", err)
	}
	select {
	case allow := <-ch:
		if allow {
			t.Fatal("送到的应是拒绝")
		}
	default:
		t.Fatal("常驻实例里的审批没有送到")
	}
	if len(task.rpcApprovals) != 0 {
		t.Fatal("不该动任务实例的通道")
	}
}

// 找不到的请求 id 宽容处理:多半已超时或该轮已结束。
func TestApproveUnknownIDIsNoop(t *testing.T) {
	s, _, task := residentAndTaskInstances()
	keep := make(chan bool, 1)
	task.rpcApprovals["approval:other"] = keep
	if err := s.Approve(1, "approval:none", true, ""); err != nil {
		t.Fatalf("未知 id 不该报错: %v", err)
	}
	if err := s.Approve(99, "approval:none", true, ""); err == nil {
		t.Fatal("机器人不存在应报错")
	}
	if err := s.Answer(1, "ask:none", nil); err != nil {
		t.Fatalf("未知提问不该报错: %v", err)
	}
	select {
	case <-keep:
		t.Fatal("别的请求的通道不该被动")
	default:
	}
}

// 序号是宿主级的:同一机器人的常驻实例与任务实例不会拼出相同的审批 id。
func TestRequestSeqIsHostWide(t *testing.T) {
	s := &Supervisor{}
	seen := map[int]bool{}
	for i := 0; i < 100; i++ {
		seq := s.nextRequestSeq()
		if seen[seq] {
			t.Fatalf("序号重复: %d", seq)
		}
		seen[seq] = true
	}
}

// 实例键里的环境变量指纹不进日志。
func TestRedactKeyHidesEnvFingerprint(t *testing.T) {
	got := redactKey(`c:\proj|orch:3|bot:4|task:9|env:0123456789abcdef`)
	if strings.Contains(got, "0123456789abcdef") {
		t.Fatalf("指纹还在日志里: %s", got)
	}
	if got != `c:\proj|orch:3|bot:4|task:9|env:…` {
		t.Fatalf("其余部分应原样保留: %s", got)
	}
	if redactKey(`c:\proj|orch:3`) != `c:\proj|orch:3` {
		t.Fatal("没有指纹的键不应被改写")
	}
	if redactKey("") != "" {
		t.Fatal("空键应原样返回")
	}
}
