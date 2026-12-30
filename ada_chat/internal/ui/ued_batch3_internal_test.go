package ui

// UED 批3 IA 守卫:弹窗返回栈、header 产出/能力直达、
// 队列常驻+跨会话说明、产出去重、降级 footer 合并、
// 初始焦点不落关闭键。

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestUEDModalReturnStackChain(t *testing.T) {
	u := uedFixture(t)
	// 队列→任务→轮次详情链式互切,逐层返回。
	u.queueModalUp = true
	u.pushModalReturn("task-detail", "mailbox-queue", "队列",
		func() { u.queueModalUp = true })
	u.noteModalOpened("task-detail") // 互切打开不清栈
	u.queueModalUp, u.taskModalUp = false, true
	u.pushModalReturn("bg-exec", "task-detail", "任务详情",
		func() { u.taskModalUp = true })
	u.noteModalOpened("bg-exec")
	u.taskModalUp, u.turnDetailUp = false, true
	if label := u.modalReturnLabelFor("bg-exec"); label != "任务详情" {
		t.Fatalf("返回来源名: %q", label)
	}
	if label := u.modalReturnLabelFor("task-detail"); label != "" {
		t.Fatalf("非栈顶不应展示返回: %q", label)
	}
	// 关轮次详情回任务,关任务回队列,再关无层。
	u.closeModalOrReturn("bg-exec", func() { u.turnDetailUp = false })
	if u.turnDetailUp || !u.taskModalUp {
		t.Fatalf("关目标应回任务: turn=%v task=%v", u.turnDetailUp, u.taskModalUp)
	}
	u.closeModalOrReturn("task-detail", func() { u.taskModalUp = false })
	if u.taskModalUp || !u.queueModalUp {
		t.Fatalf("关任务应回队列: task=%v queue=%v", u.taskModalUp, u.queueModalUp)
	}
	if u.popModalReturn("mailbox-queue") {
		t.Fatal("无返回层不应弹出")
	}
	// 全新入口打开清旧栈,不冒过期返回。
	u.pushModalReturn("task-detail", "mailbox-queue", "队列",
		func() { u.queueModalUp = true })
	u.noteModalOpened("session-outputs")
	if len(u.modalReturnStack) != 0 {
		t.Fatal("全新入口应清旧返回栈")
	}
	// 跳整页清栈。
	u.pushModalReturn("task-detail", "mailbox-queue", "队列",
		func() { u.queueModalUp = true })
	u.clearModalReturn()
	if len(u.modalReturnStack) != 0 {
		t.Fatal("clearModalReturn 应清空")
	}
}

func TestUEDPriorOutputFilesDedup(t *testing.T) {
	all := []outputFileSnap{
		{Path: "/w/a.md", Turn: 2}, {Path: "/w/b.md", Turn: 1},
		{Path: "/w/c.md", Turn: 0},
	}
	turn := []outputFileSnap{{Path: "/w/a.md", Turn: 2}}
	prior := priorOutputFiles(all, turn)
	if len(prior) != 2 || prior[0].Path != "/w/b.md" ||
		prior[1].Path != "/w/c.md" {
		t.Fatalf("此前轮次应排除本轮: %+v", prior)
	}
	if got := priorOutputFiles(all, nil); len(got) != 3 {
		t.Fatalf("本轮无产出时此前轮次=全部: %+v", got)
	}
	if got := priorOutputFiles(turn, turn); len(got) != 0 {
		t.Fatalf("全部在本轮时此前轮次为空: %+v", got)
	}
}

func TestUEDFooterWarningMergesDegrade(t *testing.T) {
	oldCommit := app.Commit
	app.Commit = "abc1234"
	t.Cleanup(func() { app.Commit = oldCommit })
	u := robotPolicyUI([]string{"agent-loop"})
	u.App.Bots[0].Caps.RuntimeCommit = "old0000"
	warn := u.footerWarning()
	for _, want := range []string{"2 项需处理", "已连接运行时不一致", "机器人模式降级"} {
		if !strings.Contains(warn, want) {
			t.Fatalf("footer 合并警告缺 %q: %q", want, warn)
		}
	}
}

func TestUEDQueueTitleEmptyNotDeliveredZero(t *testing.T) {
	if title := queueBarTitle(app.MailboxQueueView{}); title != "队列" {
		t.Fatalf("空队列标题: %q", title)
	}
}

func TestUEDHeaderOutputsCapsAndQueueResident(t *testing.T) {
	u := uedFixture(t)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	// header 产出/能力可见(不点 ··· 也在),队列常驻(无条目也在)。
	for _, name := range []string{"产出", "能力", "队列"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, name); !ok {
			t.Fatalf("header/侧栏应有 %q 入口: %v", name, tt.Texts())
		}
	}
	head := u.chatHeaderRetained.snap()
	if head == nil || head.Outputs.Label != "产出" || head.Caps.Label != "能力" {
		t.Fatalf("header 快照应含产出/能力: %+v", head)
	}
	// 点 header 产出直达弹窗。
	if err := tt.Click("产出"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !u.outputsUp {
		t.Fatal("header 产出应打开产出弹窗")
	}
	if tt.Focused("关闭产出") {
		t.Fatal("弹窗初始焦点不应落关闭键")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if u.outputsUp {
		t.Fatal("Esc 应关产出弹窗")
	}
	// 队列常驻点开:跨会话口径明示+空态。
	if err := tt.Click("队列"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !u.queueModalUp {
		t.Fatal("队列入口应打开队列弹窗")
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "只显示当前会话的队列") ||
		!strings.Contains(texts, "队列已清空") {
		t.Fatalf("队列弹窗应明示跨会话口径与空态: %q", texts)
	}
	if tt.Focused("关闭") {
		t.Fatal("队列弹窗初始焦点不应落关闭键")
	}
}

func TestUEDRenameInitialFocusFirstField(t *testing.T) {
	u := uedFixture(t)
	u.renameDraft = "会话"
	u.renameUp = true
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if tt.Focused("关闭") {
		t.Fatal("重命名初始焦点不应落关闭键")
	}
	if !tt.Focused("对话名称") {
		t.Fatalf("重命名初始焦点应进首字段: %v", tt.Texts())
	}
}

func TestUEDModalReturnViaTester(t *testing.T) {
	u := uedFixture(t)
	// 模拟能力→技能自检互切:关自检回能力,顶部有返回键。
	u.capsUp = true
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	u.openSkillAuditDialog()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if u.capsUp || !u.skillAuditUp {
		t.Fatalf("互切后应只开自检: caps=%v audit=%v", u.capsUp, u.skillAuditUp)
	}
	if !tt.HasText("‹ 返回能力") {
		t.Fatalf("自检顶部应有返回能力: %v", tt.Texts())
	}
	if err := tt.Click("‹ 返回能力"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if u.skillAuditUp || !u.capsUp {
		t.Fatalf("返回应回能力弹窗: audit=%v caps=%v", u.skillAuditUp, u.capsUp)
	}
}
