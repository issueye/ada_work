package plugins

import "testing"

// TestPtyCopyWritesClipboard 守住 host.pty.copy：有文本才写剪贴板，
// 空文本明确拒绝且不清空用户剪贴板。
func TestPtyCopyWritesClipboard(t *testing.T) {
	old := ptyClipboardWrite
	t.Cleanup(func() { ptyClipboardWrite = old })
	got := ""
	ptyClipboardWrite = func(text string) error {
		got = text
		return nil
	}
	h := &Host{}
	ok, err := h.ptyCopy(ptyCopyInput{Text: "终端输出\n第二行"})
	if err != nil || !ok || got != "终端输出\n第二行" {
		t.Fatalf("ptyCopy 应写入剪贴板: ok=%v err=%v got=%q", ok, err, got)
	}
	got = "未改动"
	if _, err := h.ptyCopy(ptyCopyInput{Text: "  \n"}); err == nil {
		t.Fatal("空文本应拒绝")
	}
	if got != "未改动" {
		t.Fatalf("空文本不应触碰剪贴板: %q", got)
	}
}
