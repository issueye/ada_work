package mui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"testing"
	"time"

	"golang.org/x/image/bmp"
)

// 批 A（mygo 迁移审计）：Toast 过期真移除、Focus 每帧重调不抢焦点、
// BMP/WebP 真解码。

func TestToastExpiresAndIsRemoved(t *testing.T) {
	tt := NewTester(func(c *Context) {
		Column(c).Children(func() {
			Text(c, fmt.Sprintf("提示数 %d", len(c.Toasts())))
			for _, toast := range c.Toasts() {
				Text(c, toast.Title)
			}
		})
	}, 400, 300)
	tt.Frame()
	tt.Context().ShowToast("已保存", "", "success", "", nil)
	tt.Frame()
	if !tt.HasText("已保存") || !tt.HasText("提示数 1") {
		t.Fatalf("Toast 应展示: %v", tt.Texts())
	}
	// 未到期不移除。
	tt.Advance(toastTTL - time.Second)
	tt.Frame()
	if !tt.HasText("已保存") {
		t.Fatalf("未到期 Toast 不应消失: %v", tt.Texts())
	}
	// 到期真移除（此前 After 只唤醒一帧，条目永远留在队列里）。
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.HasText("已保存") || !tt.HasText("提示数 0") {
		t.Fatalf("过期 Toast 应被移除: %v", tt.Texts())
	}
	if len(tt.Context().Toasts()) != 0 {
		t.Fatalf("过期后队列应为空，实际 %d", len(tt.Context().Toasts()))
	}
}

func TestToastStaggeredExpiry(t *testing.T) {
	tt := NewTester(func(c *Context) {
		Column(c).Children(func() {
			for _, toast := range c.Toasts() {
				Text(c, toast.Title)
			}
		})
	}, 400, 300)
	tt.Frame()
	tt.Context().ShowToast("先到", "", "info", "", nil)
	tt.Frame()
	tt.Advance(4 * time.Second)
	tt.Context().ShowToast("后到", "", "info", "", nil)
	tt.Frame()
	tt.Advance(3 * time.Second)
	tt.Frame()
	if tt.HasText("先到") || !tt.HasText("后到") {
		t.Fatalf("应只移除先过期的 Toast: %v", tt.Texts())
	}
}

// 页面每帧对同一输入框重调 Focus（即时模式写法）只给一次焦点：
// 用户点到另一个输入框后，后续帧不得把焦点抢回来；隔一帧没调
// 再调（新意图）则重新给焦点。
func TestFocusEveryFrameDoesNotSteal(t *testing.T) {
	wantA := true
	a, b := "", ""
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			inA := TextInputBase(c, &a).Label("甲框")
			if wantA {
				inA.Focus()
			}
			TextInputBase(c, &b).Label("乙框")
		})
	}, 400, 300)
	tt.Frame()
	if !tt.Focused("甲框") {
		t.Fatal("首次 Focus 应给甲框焦点")
	}
	// 用户点到乙框；页面仍每帧重调甲框 Focus，不得抢回。
	if err := tt.Click("乙框"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused("乙框") || tt.Focused("甲框") {
		t.Fatal("每帧重调 Focus 不应抢走用户焦点")
	}
	// 新意图：停调一帧后再调，重新给焦点。
	wantA = false
	tt.Frame()
	wantA = true
	tt.Frame()
	if !tt.Focused("甲框") {
		t.Fatal("隔帧后的新 Focus 请求应重新给焦点")
	}
}

func TestAutoFocusEveryFrameDoesNotSteal(t *testing.T) {
	a, b := "", ""
	tt := NewTester(func(c *Context) {
		Column(c).Fill().Children(func() {
			TextInputBase(c, &a).Label("甲框").AutoFocus()
			TextInputBase(c, &b).Label("乙框")
		})
	}, 400, 300)
	tt.Frame()
	if !tt.Focused("甲框") {
		t.Fatal("AutoFocus 首次出现应给焦点")
	}
	if err := tt.Click("乙框"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused("乙框") || tt.Focused("甲框") {
		t.Fatal("每帧重调 AutoFocus 不应抢走用户焦点")
	}
}

// 白名单含 bmp/webp，DecodeBitmapScaled 必须真解码（mui 导入
// x/image 解码器注册），不能静默失败成「图片不可用」占位。
func TestDecodeBitmapBMPWebP(t *testing.T) {
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 6, 4))); err != nil {
		t.Fatal(err)
	}
	b, err := DecodeBitmapScaled(buf.Bytes(), 640)
	if err != nil || b == nil {
		t.Fatalf("BMP 应真解码: %v", err)
	}
	if w, h := ImageSize(b); w != 6 || h != 4 {
		t.Fatalf("BMP 尺寸不符: %vx%v", w, h)
	}
	// 1×1 WebP（与 mygo 上游 bitmap_formats_test 同一样本）。
	webp, _ := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA=")
	b, err = DecodeBitmapScaled(webp, 640)
	if err != nil || b == nil {
		t.Fatalf("WebP 应真解码: %v", err)
	}
	if w, h := ImageSize(b); w != 1 || h != 1 {
		t.Fatalf("WebP 尺寸不符: %vx%v", w, h)
	}
}
