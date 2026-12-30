package app

// UED 批1:撤回排队消息返回原文全文供草稿回填。

import "testing"

func TestMailboxWithdrawTextReturnsFullText(t *testing.T) {
	a, _ := mailboxTestApp(t)
	main := a.Sessions[0]
	long := "排队的问题全文，不要只回截断版："
	for i := 0; i < 40; i++ {
		long += "细节"
	}
	a.enqueueUser(main, long, "", "")
	view := a.MailboxQueueViewOf(main.ID)
	var id string
	for _, e := range view.Entries {
		if e.CanWithdraw {
			id = e.ID
		}
	}
	if id == "" {
		t.Fatalf("应有可撤回条目: %+v", view.Entries)
	}
	text, ok := a.MailboxWithdrawText(main.ID, id)
	if !ok || text != long {
		t.Fatalf("撤回应返回原文全文: ok=%v text=%q", ok, text)
	}
	if _, ok := a.MailboxWithdrawText(main.ID, id); ok {
		t.Fatal("已撤回不可重复撤回")
	}
}
