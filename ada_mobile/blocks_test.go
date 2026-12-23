package main

import (
	"encoding/json"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// TestMobileReasoningBlocksInterleavedWithTools 守住桌面端那种「思考 → 工具 →
// 再思考」的顺序：手机端必须保留多个思考块，不能把全轮思考聚成最上面一块。
func TestMobileReasoningBlocksInterleavedWithTools(t *testing.T) {
	st := newChatState("s1", "t")
	st.applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"开始"}]}`)},
		{Kind: control.UpdateAssistantReasoning, Data: json.RawMessage(`{"text":"第一段思考"}`)},
		{Kind: session.TypeToolCall, Data: json.RawMessage(`{"id":"t1","name":"read_file","args":{"path":"a"}}`)},
		{Kind: control.UpdateAssistantReasoning, Data: json.RawMessage(`{"text":"第二段思考"}`)},
		{Kind: control.UpdateAssistantDelta, Data: json.RawMessage(`{"text":"最终答复"}`)},
		{Kind: session.TypeTurnEnd},
	})
	msgs := st.messages.Peek()
	if len(msgs) != 2 {
		t.Fatalf("历史消息数应为 2，实际 %d", len(msgs))
	}
	blocks := msgs[1].blocks.Peek()
	var kinds []string
	for _, b := range blocks {
		kinds = append(kinds, b.kind)
	}
	want := []string{"reasoning", "tool", "reasoning", "text"}
	if len(kinds) != len(want) {
		t.Fatalf("事件顺序应保留为 %v，实际 %v", want, kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("事件顺序应保留为 %v，实际 %v", want, kinds)
		}
	}
	if blocks[0].text.Peek() != "第一段思考" || blocks[2].text.Peek() != "第二段思考" {
		t.Fatalf("多个思考块不应合并: %q / %q", blocks[0].text.Peek(), blocks[2].text.Peek())
	}
	if !blocks[0].done.Peek() || !blocks[2].done.Peek() {
		t.Fatalf("被工具和正文隔开的思考块应显示完成态: %+v / %+v", blocks[0].done.Peek(), blocks[2].done.Peek())
	}
	if blocks[3].text.Peek() != "最终答复" {
		t.Fatalf("正文块内容不符: %q", blocks[3].text.Peek())
	}
}

// TestMobileHistoryRestoresReasoningBlocks 守住 JSONL 历史回放：assistant/message
// 的 reasoning 内容块此前只被当成 text 以外的噪声丢弃，历史里看不到思考过程。
func TestMobileHistoryRestoresReasoningBlocks(t *testing.T) {
	st := newChatState("s2", "t")
	st.applyHistory([]control.Update{
		{Kind: session.TypeUserMessage, Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"问"}]}`)},
		{Kind: session.TypeAssistantMessage, Data: json.RawMessage(`{"message":{"content":[{"kind":"reasoning","text":"历史思考"},{"kind":"text","text":"历史答复"}]}}`)},
	})
	blocks := st.messages.Peek()[1].blocks.Peek()
	if len(blocks) != 2 || blocks[0].kind != "reasoning" || blocks[1].kind != "text" {
		t.Fatalf("历史 assistant/message 应还原 reasoning + text 两块，实际 %+v", blocks)
	}
	if blocks[0].text.Peek() != "历史思考" || blocks[1].text.Peek() != "历史答复" {
		t.Fatalf("历史思考/正文内容不符: %q / %q", blocks[0].text.Peek(), blocks[1].text.Peek())
	}
	if !blocks[0].done.Peek() {
		t.Fatal("回放完成的历史思考块不应仍显示思考中")
	}
}
