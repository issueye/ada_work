package ui_test

// 消息级插件槽位(message.renderer):宿主为每条消息挂一份独立实例,props 是那条
// 消息自己的数据;插件只负责画。回顾行就是它的第一个使用者。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "ada_chat/internal/mui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

const msgDemoJSON = `{
  "id": "msg-demo",
  "version": "0.1.0",
  "kind": "ui",
  "ui": {
    "apiVersion": 2,
    "dir": ".",
    "entry": "MsgRow",
    "components": ["MsgRow"],
    "slots": [{ "slot": "message.renderer", "component": "MsgRow" }],
    "capabilities": []
  }
}`

const msgDemoTSX = `import { Column, Show, Text } from "mygo/ui"

export default function MsgRow(props: any) {
  return (
    <Column style={{ gap: 2 }}>
      <Show when={props.review}>
        <Text>{props.review.reason}</Text>
      </Show>
    </Column>
  )
}
`

// messageSlotApp 造两条带不同回顾结果的助手消息,并装载一个把 reason 画出来的
// 消息级插件。
func messageSlotApp(t *testing.T) (*app.App, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张"}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{
		{
			ID: 1, Role: app.RoleAssistant, At: time.Now().Add(-2 * time.Minute), Text: "第一轮",
			Parts:  []app.Part{{Kind: app.PartText, Text: "第一轮"}},
			Review: &app.ReviewInfo{Action: "skip", Reason: "第一条理由:一次性问答"},
		},
		{
			ID: 2, Role: app.RoleAssistant, At: time.Now().Add(-time.Minute), Text: "第二轮",
			Parts:  []app.Part{{Kind: app.PartText, Text: "第二轮"}},
			Review: &app.ReviewInfo{Action: "remember", Written: 2, Kinds: []string{"反思"}, Reason: "第二条理由:用户纠正了做法"},
		},
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(msgDemoJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "MsgRow.tsx"), []byte(msgDemoTSX), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatalf("装载 msg-demo: %v", err)
	}

	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, tt
}

// TestMessageSlotPerMessageProps 守住「一条消息一个实例」:两条消息各自的 props
// 同时可见,不是后画的把前一个盖掉。
func TestMessageSlotPerMessageProps(t *testing.T) {
	_, tt := messageSlotApp(t)
	waitText(t, tt, "第一条理由:一次性问答")
	waitText(t, tt, "第二条理由:用户纠正了做法")
	if _, ok := tt.Find("第一条理由:一次性问答"); !ok {
		t.Fatalf("第一条消息的 props 不见了(实例被覆盖?): %v", tt.Texts())
	}
	shot(t, tt, "message-slot-props.png")
}

// TestMessageSlotRemountOnReview 守住「回顾后到」:消息先渲染(color review 为 nil),
// 结果到达后实例按新 props 重建,行才出现。
func TestMessageSlotRemountOnReview(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张"}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 7, Role: app.RoleAssistant, At: time.Now(), Text: "先有回答",
		Parts: []app.Part{{Kind: app.PartText, Text: "先有回答"}},
	}}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(msgDemoJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "MsgRow.tsx"), []byte(msgDemoTSX), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatal(err)
	}
	h.Start()
	t.Cleanup(h.Stop)
	if _, err := h.LoadDir(dir); err != nil {
		t.Fatal(err)
	}
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	if tt.HasText("后来才回来的理由") {
		t.Fatal("还没有回顾结果时不该有这一行")
	}
	a.NoteReview(1, 7, app.ReviewInfo{Action: "skip", Reason: "后来才回来的理由"})
	waitText(t, tt, "后来才回来的理由")
}

// TestMessageSlotHiddenWithoutPlugin 守住反向:没有插件贡献时不多挂实例、不多画东西。
func TestMessageSlotHiddenWithoutPlugin(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张"}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now(), Text: "没有插件",
		Review: &app.ReviewInfo{Action: "skip", Reason: "不该渲染"},
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1100, 820)
	tt.Frame()
	if tt.HasText("不该渲染") {
		t.Fatalf("没有消息级插件时不该有回顾行: %v", tt.Texts())
	}
}

// TestReviewRowBuiltin 走真实的内置插件(review-row):宿主加载 ada_go/plugins 下的
// 内置 UI 插件,消息级槽位把 props 传给它,跳过与记住两种文案都画出来。
func TestReviewRowBuiltin(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张"}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{
		{
			ID: 1, Role: app.RoleAssistant, At: time.Now().Add(-2 * time.Minute), Text: "第一轮",
			Parts:  []app.Part{{Kind: app.PartText, Text: "第一轮"}},
			Review: &app.ReviewInfo{Action: "skip", Reason: "模型判定:一次性问答"},
		},
		{
			ID: 2, Role: app.RoleAssistant, At: time.Now().Add(-time.Minute), Text: "第二轮",
			Parts:  []app.Part{{Kind: app.PartText, Text: "第二轮"}},
			Review: &app.ReviewInfo{Action: "remember", Written: 2, Kinds: []string{"反思"}, Reason: "用户纠正了做法"},
		},
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()

	waitText(t, tt, "回顾 · 未记录")
	waitText(t, tt, "· 模型判定:一次性问答")
	waitText(t, tt, "回顾 · 记住 2 条 · 反思")
	shot(t, tt, "review-row-builtin.png")
}
