package tts

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLiveEdgeSynthesizeSmoke(t *testing.T) {
	if os.Getenv("ADA_LIVE_EDGE") != "1" {
		t.Skip("set ADA_LIVE_EDGE=1 to run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	p, err := Synthesize(ctx, Config{Provider: ProviderEdge, Voice: "zh-CN-XiaoxiaoNeural"}, "老板好，今天的一切顺利。这是纯 Go 实现的 Edge 语音朗读测试。", t.TempDir())
	if err != nil {
		t.Fatalf("Edge 合成失败: %v", err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Size() < 1000 {
		t.Fatalf("输出文件异常: size=%v err=%v", st, err)
	}
	b, _ := os.ReadFile(p)
	t.Logf("Edge 合成成功: 文件大小=%d 字节, 头字节=%x", len(b), b[:min(4, len(b))])
	_ = os.WriteFile("E:/codes/go_projects/ada_work/.ada-tmp/edge-go-test.mp3", b, 0o644)
}
