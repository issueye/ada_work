package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"golang.org/x/image/bmp"
)

// 批 A（mygo 迁移审计）：保留式视图主体只跑一次，信号变化必须经绑定/
// Dynamic(DynamicOn) 跟随，不能冻结在首次渲染值上。

func TestCapsCountsFollowReconnect(t *testing.T) {
	a := newTestApp(t, newFakeTransport())
	a.caps.Set(&capsInfo{Tools: []capTool{{Name: "read_file"}}, Plugins: []capPlugin{{ID: "p1", Name: "p1"}}})
	tt := ui.NewTesterWith(a.capsScreen, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("工具 1") || !tt.HasText("连接后查看已装配的工具与插件") {
		t.Fatalf("初始 caps 页不符: %v", tt.Texts())
	}
	// 重连 hello：caps 换新指针、serverInfo 更新，计数与副标题都要跟随。
	a.serverInfo.Set("ada · 3 个工具 · 2 个插件")
	a.caps.Set(&capsInfo{
		Tools:   []capTool{{Name: "a"}, {Name: "b"}, {Name: "c"}},
		Plugins: []capPlugin{{ID: "p1", Name: "p1"}, {ID: "p2", Name: "p2"}},
	})
	tt.Frame()
	if !tt.HasText("工具 3") || !tt.HasText("插件 2") || !tt.HasText("ada · 3 个工具 · 2 个插件") {
		t.Fatalf("重连后 caps 计数/副标题未跟随: %v", tt.Texts())
	}
}

func TestGroupCountFollowsBots(t *testing.T) {
	a := newTestApp(t, newFakeTransport())
	a.bots.Set([]botProfile{{ID: "b1", Name: "甲", Group: "研发组"}})
	tt := ui.NewTesterWith(func() {
		a.drawerGroupRow(dirRow{Key: "group:研发组", Kind: dirKindGroup, Title: "研发组", Group: "研发组"})
	}, 390, 200, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("1") {
		t.Fatalf("初始分组计数不符: %v", tt.Texts())
	}
	a.bots.Set([]botProfile{
		{ID: "b1", Name: "甲", Group: "研发组"},
		{ID: "b2", Name: "乙", Group: "研发组"},
	})
	tt.Frame()
	if !tt.HasText("2") || tt.HasText("1") {
		t.Fatalf("分组计数未跟随客户端增删: %v", tt.Texts())
	}
}

func TestToolImagesAppendThumbs(t *testing.T) {
	a := newTestApp(t, newFakeTransport())
	m := newChatMessage(1, false, "", false)
	tool := newToolCallView(toolEvent{ID: "t1", Name: "image_read", Status: "ok", Result: "完成"})
	m.toolsOpen.Set("t1")
	img := &toolImage{bmp: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8)))}
	tool.images.Set([]*toolImage{img})
	tt := ui.NewTesterWith(func() { a.toolCard(m, tool) }, 390, 400, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	countThumbs := func() int {
		n := 0
		for _, ai := range tt.AccessAll() {
			if ai.Name == "预览图片" {
				n++
			}
		}
		return n
	}
	if countThumbs() != 1 {
		t.Fatalf("初始缩略图应为 1，实际 %d", countThumbs())
	}
	// 工具结果分批追加第二张图：缩略图行要补上，不能冻结在首批。
	img2 := &toolImage{bmp: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8)))}
	tool.images.Set([]*toolImage{img, img2})
	tt.Frame()
	if countThumbs() != 2 {
		t.Fatalf("追加图片后缩略图应为 2，实际 %d", countThumbs())
	}
}

func TestReportAndFinalFollowLateEvents(t *testing.T) {
	a := newTestApp(t, newFakeTransport())
	m := newChatMessage(1, false, "", false)
	m.done.Set(true)
	tt := ui.NewTesterWith(func() {
		a.finalReport(m)
		a.reportBlock(m)
	}, 390, 400, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	// done 先到、正文与汇报投影后到：两者都要补展示。
	m.text.Set("最终结论在这里")
	m.report.Set(&control.ReportProjection{Qualifier: "已完成", Usage: "用量 10 tokens"})
	tt.Frame()
	if !tt.HasText("最终结论在这里") || !tt.HasText("汇报") {
		t.Fatalf("迟到正文/汇报未补展示: %v", tt.Texts())
	}
	// 投影更新（新指针）也要跟随。
	m.report.Set(&control.ReportProjection{Qualifier: "已完成", Todos: []string{"复测一遍"}})
	tt.Frame()
	if !tt.HasText("复测一遍") {
		t.Fatalf("汇报投影更新未跟随: %v", tt.Texts())
	}
}

// 工具图片的 BMP/WebP 必须真解码（保存扩展名表里有这两类），
// 不能解不出就静默丢图。
func TestDecodeImageResourceBMPWebP(t *testing.T) {
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 6, 4))); err != nil {
		t.Fatal(err)
	}
	if got := decodeImageResource(base64.StdEncoding.EncodeToString(buf.Bytes()), "image/bmp"); got == nil || got.bmp == nil {
		t.Fatal("BMP 工具图片应真解码")
	}
	// 1×1 WebP（与 mygo 上游 bitmap_formats_test 同一样本）。
	webp := "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA="
	if got := decodeImageResource(webp, "image/webp"); got == nil || got.bmp == nil {
		t.Fatal("WebP 工具图片应真解码")
	}
}
