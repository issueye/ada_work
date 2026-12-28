package ui

import (
	"testing"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
)

// TestSelectConversationClosesPages 守住托盘切换对话：选中目标会话，并退出会盖住
// 对话的整页（记忆页与插件列表）；无效 id 不改动当前选择。
func TestSelectConversationClosesPages(t *testing.T) {
	a := &app.App{
		Sessions: []*app.Session{{ID: 1, Title: "第一段"}, {ID: 2, Title: "第二段"}},
		ActiveID: 1,
	}
	u := New(a)
	u.memoryPage = true
	u.pluginListPage = true
	u.providerPageOpen = true

	u.SelectConversation(2)
	if a.ActiveID != 2 {
		t.Fatalf("应切到第二条对话，ActiveID=%d", a.ActiveID)
	}
	if u.memoryPage || u.pluginListPage || u.providerPageOpen {
		t.Fatalf("会盖住对话的整页应关闭: memory=%v pluginList=%v provider=%v", u.memoryPage, u.pluginListPage, u.providerPageOpen)
	}
	u.SelectConversation(999)
	if a.ActiveID != 2 {
		t.Fatalf("无效 id 不应改当前对话，ActiveID=%d", a.ActiveID)
	}
}

// 批5:插件自发开整页关宿主整页标记,不被宿主页盖住。
func TestPluginPageOpenClosesHostPages(t *testing.T) {
	a := &app.App{
		Sessions: []*app.Session{{ID: 1, Title: "第一段"}},
		ActiveID: 1,
	}
	u := New(a)
	h := &plugins.Host{}
	u.SetPlugins(h)
	u.memoryPage = true
	u.pluginListPage = true
	u.boardPage = true
	if !h.OpenPage("page-demo") {
		t.Fatal("插件开整页应成功")
	}
	if u.memoryPage || u.pluginListPage || u.boardPage {
		t.Fatalf("插件开整页应关宿主页: memory=%v pluginList=%v board=%v",
			u.memoryPage, u.pluginListPage, u.boardPage)
	}
	if h.PageOwner() != "page-demo" {
		t.Fatal("插件页本身不应被关")
	}
}
