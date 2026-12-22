package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func toolPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 220, G: 120, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestBotToolStoresImages 守住工具结果图片链路:图片落盘到聊天目录 images/、
// 记到工具调用上并随状态持久化;重复图片按内容哈希去重,坏图跳过不影响工具卡片。
func TestBotToolStoresImages(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a := New()
	a.Sessions = []*Session{{
		ID: 1, BotID: 1,
		Messages: []*Message{{ID: 5, Role: RoleAssistant, Streaming: true}},
	}}
	data := toolPNGBytes(t)

	a.BotTool(1, 5, ToolEvent{
		ID: "call-1", Name: "image_read", Args: `{"path":"assets/cat.png"}`, Status: "ok",
		Text: "已读取图片 assets/cat.png",
		Images: []ToolImage{
			{Name: "cat.png", Data: data},
			{Name: "broken.png", Data: []byte("not an image")},
		},
	})
	msg := a.Sessions[0].Messages[0]
	if len(msg.Tools) != 1 {
		t.Fatalf("应有一条工具调用: %+v", msg.Tools)
	}
	call := msg.Tools[0]
	if call.Result != "已读取图片 assets/cat.png" {
		t.Fatalf("工具结果文本应保留: %q", call.Result)
	}
	if len(call.Images) != 1 {
		t.Fatalf("非法图片应被跳过,只保留有效图片: %+v", call.Images)
	}
	img := call.Images[0]
	if img.Name != "cat.png" || img.Mime != "image/png" || img.Bytes != len(data) {
		t.Fatalf("图片附件元数据不对: %+v", img)
	}
	if !strings.HasPrefix(img.Path, filepath.Join(dir, "images")) {
		t.Fatalf("工具图片应落在聊天目录 images/: %s", img.Path)
	}
	got, err := os.ReadFile(img.Path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("落盘图片内容不一致: err=%v", err)
	}

	// 同一张图再来一次(另一个工具调用):复用同一文件,不重复占空间。
	a.BotTool(1, 5, ToolEvent{
		ID: "call-2", Name: "image_read", Status: "ok",
		Images: []ToolImage{{Name: "cat-copy.png", Data: data}},
	})
	msg = a.Sessions[0].Messages[0]
	if len(msg.Tools) != 2 {
		t.Fatalf("应有两条工具调用: %+v", msg.Tools)
	}
	second := msg.Tools[1]
	if len(second.Images) != 1 || second.Images[0].Path != img.Path {
		t.Fatalf("重复图片应复用同一落盘文件: %+v", second.Images)
	}
	if second.Result != "返回 1 张图片" {
		t.Fatalf("没有文本结果时应补图片数量说明: %q", second.Result)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "images"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("同一张图只应占一个文件,实际 %d 个", len(entries))
	}

	// 图片路径随会话持久化,重开聊天记录仍能显示。
	raw, err := json.Marshal(a.Sessions[0].Messages[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"images":[`) || !strings.Contains(string(raw), filepath.Base(img.Path)) {
		t.Fatalf("工具图片应随消息序列化: %s", raw)
	}
}
