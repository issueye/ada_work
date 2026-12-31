package plugins

// 卡顿修复批2 守卫:A2UI 整表签名与逐轮签名同口径。

import (
	"testing"

	"ada_chat/internal/app"
)

func TestA2UITurnSignaturesMatchesPerTurn(t *testing.T) {
	a := &app.App{A2UISurfaces: []app.A2UISurface{
		{BotID: 1, Turn: 10, ID: "s1"},
		{BotID: 1, Turn: 11, ID: "s2"},
		{BotID: 1, Turn: 10, ID: "s3"},
		{BotID: 2, Turn: 10, ID: "other-bot"},
	}}
	h := &Host{app: a}
	sigs := h.A2UITurnSignatures(1)
	for _, turn := range []int{10, 11, 12} {
		if got, want := sigs[turn], h.A2UITurnSignature(1, turn); got != want {
			t.Fatalf("turn %d 签名不符: %q != %q", turn, got, want)
		}
	}
	if sigs[10] != "s1,s3" {
		t.Fatalf("同轮多界面应按原序拼接: %q", sigs[10])
	}
	if got := h.A2UITurnSignatures(99); got != nil {
		t.Fatalf("无 pending 应返回 nil: %v", got)
	}
	var nilHost *Host
	if got := nilHost.A2UITurnSignatures(1); got != nil {
		t.Fatalf("nil host 应返回 nil: %v", got)
	}
}
