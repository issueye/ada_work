package tts

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestEdgeChunkRetriesAndRollsBackPartialAudio(t *testing.T) {
	old := edgeChunkSynth
	defer func() { edgeChunkSynth = old }()

	calls := 0
	edgeChunkSynth = func(_ context.Context, _ string, _ string, w io.Writer) error {
		calls++
		if calls == 1 {
			_, _ = w.Write([]byte("PARTIAL-GARBAGE"))
			return &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
		}
		_, _ = w.Write([]byte("GOOD-MP3-DATA"))
		return nil
	}
	out := filepath.Join(t.TempDir(), "edge.mp3")
	if err := synthesizeEdgeMP3(context.Background(), "zh-CN-XiaoxiaoNeural", "老板好，测试一句。", out); err != nil {
		t.Fatalf("第二次重试应成功: %v", err)
	}
	if calls != 2 {
		t.Fatalf("期望调用 2 次，实际 %d", calls)
	}
	b, _ := os.ReadFile(out)
	if string(b) != "GOOD-MP3-DATA" {
		t.Fatalf("重试前未回滚半截音频: %q", string(b))
	}
}

func TestEdgePersistentNetworkErrorReturnsFriendlyMessageAndCleansFile(t *testing.T) {
	old := edgeChunkSynth
	defer func() { edgeChunkSynth = old }()

	calls := 0
	edgeChunkSynth = func(_ context.Context, _ string, _ string, w io.Writer) error {
		calls++
		_, _ = w.Write([]byte("half"))
		return errors.New("read tcp [2409:8963:4fc:efa::1]:58448->[2620:1ec:33:10]:443: read: connection reset by peer")
	}
	out := filepath.Join(t.TempDir(), "edge-fail.mp3")
	err := synthesizeEdgeMP3(context.Background(), "", "你好", out)
	if err == nil {
		t.Fatal("持续网络失败应返回错误")
	}
	if calls != 4 {
		t.Fatalf("网络错误应自动重试至 4 次，实际 %d", calls)
	}
	if _, serr := os.Stat(out); !os.IsNotExist(serr) {
		t.Fatalf("失败后残文件应被清理: %v", serr)
	}
	msg := err.Error()
	if strings.Contains(msg, "2409:") || strings.Contains(msg, "read tcp") || strings.Contains(msg, "2620:") {
		t.Fatalf("面向用户的错误不应包含原始 socket 地址: %s", msg)
	}
	if !strings.Contains(msg, "聚合服务主机") {
		t.Fatalf("错误提示应说明检查聚合服务网络: %s", msg)
	}
}

func TestIsEdgeNetworkErrClassification(t *testing.T) {
	for _, ok := range []error{
		errors.New("read tcp: read: connection reset by peer"),
		io.EOF,
		&net.DNSError{Err: "i/o timeout", IsTimeout: true},
		errors.New("websocket 握手读取失败: EOF"),
	} {
		if !isEdgeNetworkErr(ok) {
			t.Errorf("应判为可重试网络错误: %v", ok)
		}
	}
	if isEdgeNetworkErr(context.Canceled) || isEdgeNetworkErr(errors.New("HTTP 403")) || isEdgeNetworkErr(nil) {
		t.Fatal("取消与 403 不应按普通网络断流重试")
	}
}
