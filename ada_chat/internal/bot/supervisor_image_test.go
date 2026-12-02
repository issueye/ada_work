package bot

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

func writePNG(t *testing.T, path string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 200, G: 40, B: 20, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestEncodeImages 守住 ACP 图片块:读文件、base64 原样、MIME 保留;
// 缺文件/数量超限都明确报错,不会发出半截 prompt。
func TestEncodeImages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.png")
	raw := writePNG(t, path)

	got, err := encodeImages([]app.ImageAttachment{{Path: path, Mime: "image/png", Name: "a.png", Bytes: len(raw)}})
	if err != nil {
		t.Fatalf("编码图片失败: %v", err)
	}
	if len(got) != 1 || got[0].MimeType != "image/png" {
		t.Fatalf("图片块不正确: %+v", got)
	}
	decoded, err := base64.StdEncoding.DecodeString(got[0].Data)
	if err != nil || !bytes.Equal(decoded, raw) {
		t.Fatalf("base64 不能还原原图: %v", err)
	}

	if _, err := encodeImages([]app.ImageAttachment{{Path: filepath.Join(dir, "missing.png")}}); err == nil ||
		!strings.Contains(err.Error(), "读取图片") {
		t.Fatalf("缺文件应报错,实际 %v", err)
	}

	five := make([]app.ImageAttachment, 0, 5)
	for i := 0; i < 5; i++ {
		five = append(five, app.ImageAttachment{Path: path, Mime: "image/png"})
	}
	if _, err := encodeImages(five); err == nil || !strings.Contains(err.Error(), "最多") {
		t.Fatalf("超过数量上限应报错,实际 %v", err)
	}
}
