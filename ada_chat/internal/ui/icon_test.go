package ui

import (
	"bytes"
	"image/png"
	"testing"

	mui "github.com/egoist/mygo/ui"
)

// AppIcon 必须是合法的 256x256 PNG,否则 Windows SetIcon/打包会静默失败。
func TestAppIcon(t *testing.T) {
	raw := AppIcon()
	if len(raw) == 0 {
		t.Fatal("窗口图标为空")
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("窗口图标不是 PNG: % x", raw[:min(8, len(raw))])
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("解析窗口图标失败: %v", err)
	}
	if cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("窗口图标应为 256x256,实际 %dx%d", cfg.Width, cfg.Height)
	}
	logo := AppLogo()
	if logo == nil {
		t.Fatal("侧栏品牌 Logo 解码失败")
	}
	if w, h := mui.ImageSize(logo); w != 256 || h != 256 {
		t.Fatalf("侧栏品牌 Logo 应复用 256x256 窗口图标,实际 %vx%v", w, h)
	}
	if AppLogo() != logo {
		t.Fatal("侧栏品牌 Logo 应跨帧复用同一解码结果")
	}
}
