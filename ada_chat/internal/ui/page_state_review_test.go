package ui

import (
	"testing"

	"ada_chat/internal/app"
)

// 赵云评审 10:页面状态一致——插件列表页点记忆应切到记忆
// 页(不被优先级高的旧页挡住);看板/协作等页点会话应回
// 对话主区,不被旧页盖;任一整页打开时其它整页全关。
func TestPageStateConsistency(t *testing.T) {
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "b"}},
		Sessions: []*app.Session{{ID: 1, BotID: 1, Title: "主"}, {ID: 2, BotID: 1, Title: "旁"}},
		ActiveID: 1,
	}
	u := New(a)
	assertOnly := func(want string) {
		t.Helper()
		pages := map[string]bool{
			"settings": u.settingsPageOpen, "provider": u.providerPageOpen,
			"pluginList": u.pluginListPage, "memory": u.memoryPage,
			"board": u.boardPage,
		}
		for name, open := range pages {
			if open && name != want {
				t.Fatalf("打开 %s 时 %s 不应还开着: %+v", want, name, pages)
			}
			if !open && name == want {
				t.Fatalf("%s 应打开: %+v", want, pages)
			}
		}
	}
	u.openPluginList()
	assertOnly("pluginList")
	u.openMemoryPage() // 插件列表页点记忆:切过去,不停原地
	assertOnly("memory")
	u.openBotBoard(1)
	assertOnly("board")
	u.SelectConversation(2) // 看板页点会话:回对话
	assertOnly("")
	if a.ActiveID != 2 {
		t.Fatalf("应切到会话 2: %d", a.ActiveID)
	}
	u.openBoardCollab(1, collabTabRoster) // 协作是看板页签,同属看板整页
	assertOnly("board")
	if !u.boardCollabOpen() {
		t.Fatal("打开协作应停在看板协作页签")
	}
	u.SelectConversation(1)
	assertOnly("")
	u.openMemoryPage()
	u.openPluginList() // 记忆页开插件列表:记忆页关,不在返回时冒头
	assertOnly("pluginList")
	u.closePluginList(nil)
	assertOnly("")
}
