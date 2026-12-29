package ui

// 批 E 第五轮输入区真保留式守卫:视图只建一次、等值帧零重跑、
// 打字只更新草稿信号与宿主草稿不重建视图主体;宽/窄/深色
// 截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestComposerRetainedBuildsOnceAndDraftSync(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "输入区", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: time.Now(),
		}},
	}
	a.Enqueue("排队一")
	a.Enqueue("排队二")
	a.Prefs.Onboarded = true
	a.Prefs.EnterToSend = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	br := u.composerRetained
	if br == nil {
		t.Fatal("输入区桥未创建")
	}
	for _, want := range []string{"附件", "待发送 2 条", "待消费 2 条：用户 2", "Enter 发送 · Shift+Enter 换行"} {
		if !tt.HasText(want) {
			t.Fatalf("输入区应显示 %q: %v", want, tt.Texts())
		}
	}
	built, skips := br.Builds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重跑: builds=%d→%d", built, br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	// 外部改草稿同步进编辑器信号,不重建视图主体。
	u.App.Draft = "外部草稿"
	tt.Frame()
	if got := br.draft.Peek(); got != "外部草稿" {
		t.Fatalf("外部草稿未同步: %q", got)
	}
	if br.Builds != built {
		t.Fatalf("草稿同步不应重建: builds=%d→%d", built, br.Builds)
	}
	shotInternal(t, tt, "composer-retained-wide.png")
	tt.Resize(700, 900)
	tt.Frame()
	shotInternal(t, tt, "composer-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "composer-retained-dark.png")
}
