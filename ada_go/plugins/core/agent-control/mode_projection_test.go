package controlgo_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// modeMetaRunner 记录每轮 Run 时会话 Meta 的模式投影,验证控制层逐轮刷新。
type modeMetaRunner struct {
	reg   *session.Registry
	mu    sync.Mutex
	metas []session.Meta
}

func (f *modeMetaRunner) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return f.reg.Open(ctx, "", meta)
}

func (f *modeMetaRunner) Run(_ context.Context, sess session.Session, text string) (seamagent.Result, error) {
	f.mu.Lock()
	f.metas = append(f.metas, sess.Meta())
	f.mu.Unlock()
	return seamagent.Result{TurnID: "t1", Text: "echo:" + text}, nil
}

// TestModeProjectionCreatePrompt 守住模式投影(批 1)经 control 层落
// 会话 Meta:create 声明 execMode/kind 并回 SessionInfo,prompt 逐轮
// 刷新 brief(限长),声明模式但无 brief 时清上一轮契约不串轮,
// 全缺省时保留已有投影。
func TestModeProjectionCreatePrompt(t *testing.T) {
	runner := &modeMetaRunner{}
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		runner.reg = reg
		return runner
	})
	ctx := context.Background()
	info, err := c.Create(ctx, control.CreateRequest{
		Title: "主会话", ExecMode: "robot", Kind: "main"})
	if err != nil {
		t.Fatalf("create 失败: %v", err)
	}
	if info.ExecMode != "robot" || info.Kind != "main" {
		t.Fatalf("create 回包应带模式投影: %+v", info)
	}

	long := strings.Repeat("长", 300)
	if _, err := c.Prompt(ctx, control.PromptRequest{
		SessionID: info.ID, Text: "修托盘退出", ExecMode: "robot", Kind: "main",
		Brief: &control.BriefInfo{Goal: long, Kind: "change",
			Acceptance: []control.BriefItem{{ID: "A1", Text: "测试全绿"}}},
	}); err != nil {
		t.Fatalf("prompt 失败: %v", err)
	}
	// 声明模式但无契约:清上一轮 brief。
	if _, err := c.Prompt(ctx, control.PromptRequest{
		SessionID: info.ID, Text: "继续", ExecMode: "robot", Kind: "main",
	}); err != nil {
		t.Fatalf("prompt 失败: %v", err)
	}
	// 全缺省:保留已有投影(旧宿主/直连客户端不清空)。
	if _, err := c.Prompt(ctx, control.PromptRequest{
		SessionID: info.ID, Text: "再继续",
	}); err != nil {
		t.Fatalf("prompt 失败: %v", err)
	}

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.metas) != 3 {
		t.Fatalf("应记录三轮 Meta: %d", len(runner.metas))
	}
	first := runner.metas[0]
	if first.ExecMode != "robot" || first.Kind != "main" || first.Brief == nil ||
		first.Brief.Kind != "change" || len([]rune(first.Brief.Goal)) > 201 {
		t.Fatalf("首轮 Meta 投影不符: %+v brief=%+v", first, first.Brief)
	}
	if runner.metas[1].Brief != nil {
		t.Fatalf("无契约轮次应清上一轮 brief: %+v", runner.metas[1].Brief)
	}
	if runner.metas[2].ExecMode != "robot" || runner.metas[2].Kind != "main" {
		t.Fatalf("全缺省轮次应保留已有投影: %+v", runner.metas[2])
	}

	list, err := c.List(ctx)
	if err != nil || len(list) != 1 || list[0].ExecMode != "robot" || list[0].Kind != "main" {
		t.Fatalf("session.list 应带模式投影: %+v err=%v", list, err)
	}
}

// 评审 9:ExecMode/Kind 枚举外明示拒绝(不透出),旧值归一,
// brief 非法 Kind 丢弃归 custom 不拒绝整轮。
func TestModeProjectionValidation(t *testing.T) {
	runner := &modeMetaRunner{}
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		runner.reg = reg
		return runner
	})
	ctx := context.Background()
	if _, err := c.Create(ctx, control.CreateRequest{
		ExecMode: strings.Repeat("x", 500)}); err == nil ||
		!strings.Contains(err.Error(), "execMode 非法") {
		t.Fatalf("非法 execMode 应明示拒绝: %v", err)
	}
	if _, err := c.Create(ctx, control.CreateRequest{
		ExecMode: "robot", Kind: "evil"}); err == nil ||
		!strings.Contains(err.Error(), "kind 非法") {
		t.Fatalf("非法 kind 应明示拒绝: %v", err)
	}
	// 旧值归一透出。
	info, err := c.Create(ctx, control.CreateRequest{ExecMode: "quiet", Kind: "main"})
	if err != nil || info.ExecMode != "robot" {
		t.Fatalf("旧值 quiet 应归一 robot: %+v err=%v", info, err)
	}
	// 非法 prompt 不执行、不污染已有投影。
	if _, err := c.Prompt(ctx, control.PromptRequest{
		SessionID: info.ID, Text: "x", ExecMode: "robot", Kind: strings.Repeat("k", 200),
	}); err == nil || !strings.Contains(err.Error(), "kind 非法") {
		t.Fatalf("非法 kind prompt 应明示拒绝: %v", err)
	}
	// brief 非法 Kind/条目 Kind 净化丢弃,整轮照常。
	if _, err := c.Prompt(ctx, control.PromptRequest{
		SessionID: info.ID, Text: "修托盘", ExecMode: "robot", Kind: "main",
		Brief: &control.BriefInfo{Goal: "修托盘", Kind: "evil-kind",
			Acceptance: []control.BriefItem{{ID: "A1", Text: "测试", Kind: "evil"}}},
	}); err != nil {
		t.Fatalf("brief Kind 非法应净化不拒绝整轮: %v", err)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.metas) != 1 {
		t.Fatalf("非法 prompt 不应执行,只应跑一轮: %d", len(runner.metas))
	}
	brief := runner.metas[0].Brief
	if brief == nil || brief.Kind != "" || len(brief.Acceptance) != 1 ||
		brief.Acceptance[0].Kind != "custom" {
		t.Fatalf("brief Kind 应净化丢弃/归 custom: %+v", brief)
	}
}

// slowModeRunner 让每轮 Run 稍停,给并发读留出窗口。
type slowModeRunner struct{ modeMetaRunner }

func (f *slowModeRunner) Run(ctx context.Context, sess session.Session, text string) (seamagent.Result, error) {
	time.Sleep(time.Millisecond)
	return f.modeMetaRunner.Run(ctx, sess, text)
}

// 评审 7:prompt 逐轮刷新投影赋值与 list/load/history/inject
// 并发读不竞态(go test -race 守住;锁外赋值会变红)。
func TestModeProjectionConcurrentAccess(t *testing.T) {
	runner := &slowModeRunner{}
	_, c := mount(t, func(reg *session.Registry) seamagent.Runner {
		runner.reg = reg
		return runner
	})
	ctx := context.Background()
	info, err := c.Create(ctx, control.CreateRequest{ExecMode: "robot", Kind: "main"})
	if err != nil {
		t.Fatalf("create 失败: %v", err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = c.List(ctx)
				_, _ = c.Load(ctx, info.ID)
				_, _ = c.History(ctx, info.ID)
				_ = c.Inject(ctx, control.InjectRequest{SessionID: info.ID, Text: "补充"})
			}
		}()
	}
	for i := 0; i < 30; i++ {
		req := control.PromptRequest{SessionID: info.ID, Text: "继续",
			ExecMode: "robot", Kind: "main"}
		if i%2 == 0 {
			req.Brief = &control.BriefInfo{Goal: "修托盘", Kind: "change"}
		}
		if _, err := c.Prompt(ctx, req); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("prompt %d 失败: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
}
