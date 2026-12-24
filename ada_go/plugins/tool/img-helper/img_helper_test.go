package imghelper_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// harness 挂载真实的 tools/fs/fs-local/img-helper,走 Registry.Invoke 的 schema 校验与状态补全。
type harness struct {
	t     *testing.T
	ws    string
	tools *seamtools.Registry
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ws := t.TempDir()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(id string, cfg map[string]any) {
		t.Helper()
		mk, ok := builtins.Plugins()[id]
		if !ok {
			t.Fatalf("内置插件缺失: %s", id)
		}
		f, err := app.Plugin(mk(), contract.NewConfig(cfg))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", id, err)
		}
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("插件 %s 未就绪: %v", id, err)
		}
	}
	mount("seam-tools", nil)
	mount("seam-fs", nil)
	mount("fs-local", map[string]any{"workspace": ws})
	mount("img-helper", nil)
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatalf("取 tools 服务失败: %v", err)
	}
	return &harness{t: t, ws: ws, tools: reg}
}

func (h *harness) invoke(name, args string) seamtools.Result {
	h.t.Helper()
	res, err := h.tools.Invoke(context.Background(), seamtools.CallInfo{
		ID: "call-1", Name: name, Args: json.RawMessage(args), SessionID: "s1",
	})
	if err != nil {
		h.t.Fatalf("调用 %s 返回错误: %v", name, err)
	}
	return res
}

func (h *harness) writeImage(rel string, img image.Image) string {
	h.t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		h.t.Fatalf("编码测试图片失败: %v", err)
	}
	path := filepath.Join(h.ws, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return path
}

func testImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(20 + x*25), G: uint8(10 + y*40), B: 90, A: 255})
		}
	}
	return img
}

func textOf(res seamtools.Result) string {
	var b strings.Builder
	for _, blk := range res.Content {
		if blk.Kind == llm.BlockText {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

func imageBlock(t *testing.T, res seamtools.Result) (mime string, data []byte) {
	t.Helper()
	for _, blk := range res.Content {
		if blk.Kind == llm.BlockImage {
			raw, err := base64.StdEncoding.DecodeString(blk.Resource)
			if err != nil {
				t.Fatalf("image 块不是合法 base64: %v", err)
			}
			return blk.MimeType, raw
		}
	}
	t.Fatalf("结果里没有 image 块: %+v", res.Content)
	return "", nil
}

// TestImageInfo 守住图片元数据读取:格式/尺寸/透明度/大小、宿主绝对路径兼容与错误分支。
func TestImageInfo(t *testing.T) {
	h := newHarness(t)
	abs := h.writeImage("in.png", testImage(8, 4))
	alpha := testImage(2, 2)
	alpha.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 128})
	h.writeImage("alpha.png", alpha)
	if err := os.WriteFile(filepath.Join(h.ws, "note.txt"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := h.invoke("image_info", `{"path":"in.png"}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("状态 = %s:%s", res.Status, textOf(res))
	}
	text := textOf(res)
	for _, want := range []string{"格式: png (image/png)", "尺寸: 8×4 像素", "不透明", "文件大小"} {
		if !strings.Contains(text, want) {
			t.Errorf("info 应包含 %q，实际:\n%s", want, text)
		}
	}
	var det map[string]any
	if err := json.Unmarshal(res.Details, &det); err != nil {
		t.Fatalf("details 解析失败: %v", err)
	}
	if det["width"] != float64(8) || det["height"] != float64(4) || det["hasAlpha"] != false || det["format"] != "png" {
		t.Fatalf("details 不符: %v", det)
	}

	// 宿主绝对路径(工作区内)也能解析，与 text-helper 的路径规则一致。
	res = h.invoke("image_info", `{"path":`+jsonString(abs)+`}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("绝对路径读取失败: %s:%s", res.Status, textOf(res))
	}
	res = h.invoke("image_info", `{"path":"alpha.png"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(textOf(res), "含透明像素") {
		t.Fatalf("透明图片应识别 alpha: %s:%s", res.Status, textOf(res))
	}

	res = h.invoke("image_info", `{"path":"note.txt"}`)
	if res.Status != seamtools.StatusError || !strings.Contains(textOf(res), "无法识别图片格式") {
		t.Fatalf("非图片文件应报错: %s:%s", res.Status, textOf(res))
	}
	res = h.invoke("image_info", `{"path":"missing.png"}`)
	if res.Status != seamtools.StatusError {
		t.Fatalf("不存在文件应报 error: %s:%s", res.Status, textOf(res))
	}
}

// TestImageRead 守住 image_read:图片块回到模型、maxEdge 等比缩小、转 JPEG 与参数校验。
func TestImageRead(t *testing.T) {
	h := newHarness(t)
	h.writeImage("in.png", testImage(8, 4))

	res := h.invoke("image_read", `{"path":"in.png"}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("状态 = %s:%s", res.Status, textOf(res))
	}
	mime, data := imageBlock(t, res)
	if mime != "image/png" {
		t.Fatalf("默认应返回 png，实际 %s", mime)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 8 || cfg.Height != 4 {
		t.Fatalf("返回图片尺寸不符: %+v err=%v", cfg, err)
	}
	if !strings.Contains(textOf(res), "原图 8×4") || !strings.Contains(textOf(res), "返回 8×4") {
		t.Fatalf("说明文字不符: %s", textOf(res))
	}

	h.writeImage("big.png", testImage(32, 16))
	res = h.invoke("image_read", `{"path":"big.png","maxEdge":16,"format":"jpeg","quality":80}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("缩放读取失败: %s:%s", res.Status, textOf(res))
	}
	mime, data = imageBlock(t, res)
	if mime != "image/jpeg" {
		t.Fatalf("应返回 jpeg，实际 %s", mime)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 16 || cfg.Height != 8 {
		t.Fatalf("maxEdge=16 应缩到 16×8: %+v err=%v", cfg, err)
	}

	// 小图不放大。
	res = h.invoke("image_read", `{"path":"in.png","maxEdge":2048}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("大 maxEdge 读取失败: %s", textOf(res))
	}
	_, data = imageBlock(t, res)
	if cfg, _ := png.DecodeConfig(bytes.NewReader(data)); cfg.Width != 8 || cfg.Height != 4 {
		t.Fatalf("小图不应被放大: %+v", cfg)
	}

	// schema 边界与错误格式:在进入处理器前/内被拒。
	for _, args := range []string{
		`{"path":"in.png","maxEdge":1}`,
		`{"path":"in.png","format":"gif"}`,
		`{"path":""}`,
	} {
		res = h.invoke("image_read", args)
		if res.Status == seamtools.StatusOK {
			t.Fatalf("非法参数应失败: %s -> %s", args, textOf(res))
		}
	}
}

// TestImageEdit 守住处理管线:裁剪→旋转→翻转→缩放→编码写入、JPEG 扩展名推断、cover 与错误分支。
func TestImageEdit(t *testing.T) {
	h := newHarness(t)
	h.writeImage("in.png", testImage(8, 4))

	res := h.invoke("image_edit", `{"path":"in.png","out":"out/edited.png","crop":{"x":2,"y":1,"width":4,"height":2},"rotate":90,"flip":"horizontal","resize":{"width":6,"height":3,"fit":"stretch"}}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("处理失败: %s:%s", res.Status, textOf(res))
	}
	text := textOf(res)
	for _, want := range []string{"已保存图片: /workspace/out/edited.png", "输出: 6×3 PNG", "裁剪(2,1,4×2) → 旋转 90° → 水平翻转 → 缩放 6×3"} {
		if !strings.Contains(text, want) {
			t.Errorf("输出说明应包含 %q，实际:\n%s", want, text)
		}
	}
	f, err := os.Open(filepath.Join(h.ws, "out", "edited.png"))
	if err != nil {
		t.Fatalf("输出文件不存在: %v", err)
	}
	defer f.Close()
	got, err := png.Decode(f)
	if err != nil || got.Bounds().Dx() != 6 || got.Bounds().Dy() != 3 {
		t.Fatalf("输出尺寸不符: %v err=%v", got.Bounds(), err)
	}
	// 角落像素应来自源图 (2,1)：裁剪后 (0,0) 经旋转 90°/水平翻转仍回到左上角
	// （后续拉伸缩放会做双线性插值，允许少量像素偏差）。
	src := testImage(8, 4)
	want := src.NRGBAAt(2, 1)
	gotColor := color.NRGBAModel.Convert(got.At(0, 0)).(color.NRGBA)
	near := func(a, b uint8) bool { d := int(a) - int(b); return d >= -12 && d <= 12 }
	if !near(gotColor.R, want.R) || !near(gotColor.G, want.G) || !near(gotColor.B, want.B) {
		t.Fatalf("左上角像素 = %v，期望接近 %v", gotColor, want)
	}

	// out 扩展名推断 jpeg；JPEG 允许透明图铺白底。
	res = h.invoke("image_edit", `{"path":"in.png","out":"out/pic.jpg"}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(textOf(res), "JPEG") {
		t.Fatalf("转 JPEG 失败: %s:%s", res.Status, textOf(res))
	}
	jpegBytes, err := os.ReadFile(filepath.Join(h.ws, "out", "pic.jpg"))
	if err != nil || len(jpegBytes) < 3 || jpegBytes[0] != 0xFF || jpegBytes[1] != 0xD8 {
		t.Fatalf("输出不是合法 JPEG: err=%v", err)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpegBytes)); err != nil || cfg.Width != 8 || cfg.Height != 4 {
		t.Fatalf("JPEG 尺寸不符: %+v err=%v", cfg, err)
	}

	// cover：等比放大覆盖 4×4 后居中裁剪。
	res = h.invoke("image_edit", `{"path":"in.png","out":"out/cover.png","resize":{"width":4,"height":4,"fit":"cover"}}`)
	if res.Status != seamtools.StatusOK {
		t.Fatalf("cover 失败: %s:%s", res.Status, textOf(res))
	}
	if raw, err := os.ReadFile(filepath.Join(h.ws, "out", "cover.png")); err != nil {
		t.Fatal(err)
	} else if cfg, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil || cfg.Width != 4 || cfg.Height != 4 {
		t.Fatalf("cover 尺寸不符: %+v err=%v", cfg, err)
	}

	// 单边 contain：宽 4 → 4×2。
	res = h.invoke("image_edit", `{"path":"in.png","out":"out/half.png","resize":{"width":4}}`)
	if res.Status != seamtools.StatusOK || !strings.Contains(textOf(res), "4×2") {
		t.Fatalf("单边 contain 失败: %s:%s", res.Status, textOf(res))
	}

	for _, bad := range []string{
		`{"path":"in.png","out":"out/x.png","crop":{"x":6,"y":0,"width":4,"height":2}}`,
		`{"path":"in.png","out":"out/x.png","resize":{"fit":"cover"}}`,
		`{"path":"in.png","out":""}`,
		`{"path":"in.png","out":"out/x.png","format":"gif"}`,
		`{"path":"in.png","out":"out/x.png","rotate":45}`,
		`{"path":"in.png","out":"out/x.png","flip":"diagonal"}`,
	} {
		res = h.invoke("image_edit", bad)
		if res.Status == seamtools.StatusOK {
			t.Fatalf("非法请求应失败: %s -> %s", bad, textOf(res))
		}
		if _, err := os.Stat(filepath.Join(h.ws, "out", "x.png")); err == nil {
			t.Fatalf("非法请求 %s 不应写出文件", bad)
		}
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
