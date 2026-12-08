package controlacp

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/provider/jsonrpc2"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

func TestRPCErrorMapping(t *testing.T) {
	if e := rpcError(control.Invalid("bad")); e == nil || e.Code != jsonrpc2.CodeInvalidParams {
		t.Fatalf("EINVALID 应映射成 InvalidParams: %+v", e)
	}
	if e := rpcError(control.Unavailable("down")); e == nil || e.Code != jsonrpc2.CodeInternalError {
		t.Fatalf("EUNAVAILABLE 应映射成 InternalError: %+v", e)
	}
	if e := rpcError(nil); e != nil {
		t.Fatalf("nil 应返回 nil: %+v", e)
	}
}

func TestRenderPrompt(t *testing.T) {
	text, images, err := renderPrompt([]promptPart{
		{Type: "text", Text: "看看这个文件"},
		{Type: "resource_link", URI: "file:///x/a.txt", Name: "a.txt", MimeType: "text/plain"},
	})
	if err != nil {
		t.Fatalf("resource_link 应被接受: %v", err)
	}
	if len(images) != 0 {
		t.Fatalf("纯文字不应产生图片: %+v", images)
	}
	if !strings.Contains(text, "看看这个文件") || !strings.Contains(text, "[file] a.txt") ||
		!strings.Contains(text, "file:///x/a.txt") {
		t.Fatalf("prompt 渲染不符: %q", text)
	}

	// 1×1 PNG:图片块收进 images,不进文字;没有文字也允许。
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	text, images, err = renderPrompt([]promptPart{{Type: "image", MimeType: "image/png", Data: png}})
	if err != nil {
		t.Fatalf("image 应被接受: %v", err)
	}
	if text != "" || len(images) != 1 || images[0].MimeType != "image/png" || images[0].Data != png {
		t.Fatalf("图片块渲染不符: text=%q images=%+v", text, images)
	}

	text, images, err = renderPrompt([]promptPart{
		{Type: "text", Text: "看图"},
		{Type: "image", MimeType: "image/png", Data: png},
	})
	if err != nil || text != "看图" || len(images) != 1 {
		t.Fatalf("文字+图片应同时保留: %q %+v %v", text, images, err)
	}

	for _, part := range []promptPart{
		{Type: "image"}, // 缺 mime/data
		{Type: "image", MimeType: "text/plain", Data: png}, // 非 image MIME
		{Type: "image", MimeType: "image/png", Data: "not-base64"},
		{Type: "audio"},
		{Type: "resource"},
		{Type: "mystery"},
		{Type: "resource_link"},
	} {
		if _, _, err := renderPrompt([]promptPart{part}); err == nil {
			t.Fatalf("类型 %q 应被拒绝", part.Type)
		}
	}
}
