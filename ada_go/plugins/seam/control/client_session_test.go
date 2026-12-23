package control

import "testing"

func TestClientSessionIDCodec(t *testing.T) {
	key := JoinClientSessionID(12, "sess:abc")
	if key != "12:sess:abc" {
		t.Fatalf("聚合会话键格式不符: %q", key)
	}
	id, raw, ok := SplitClientSessionID(key)
	if !ok || id != 12 || raw != "sess:abc" {
		t.Fatalf("聚合会话键解码不符: id=%d raw=%q ok=%v", id, raw, ok)
	}
	for _, bad := range []string{"", "sess", ":sess", "12:", "0:s", "-1:s", "x:s"} {
		if _, _, ok := SplitClientSessionID(bad); ok {
			t.Fatalf("非法聚合会话键不应被接受: %q", bad)
		}
	}
}
