package llm_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func TestInvalidToolArgsRoundTrip(t *testing.T) {
	wrapped := llm.WrapInvalidToolArgs("参数被截断")
	if !json.Valid(wrapped) {
		t.Fatalf("包装结果必须是合法 JSON: %s", wrapped)
	}
	if reason, ok := llm.InvalidToolArgsReason(wrapped); !ok || reason != "参数被截断" {
		t.Fatalf("往返识别失败: %q %v", reason, ok)
	}

	// 空原因也有默认说明
	empty := llm.WrapInvalidToolArgs("  ")
	if reason, ok := llm.InvalidToolArgsReason(empty); !ok || strings.TrimSpace(reason) == "" {
		t.Fatalf("空原因应回落默认说明: %q %v", reason, ok)
	}

	// 正常参数、损坏 JSON、非对象 JSON 都不应被误判为包装
	for _, raw := range []string{`{"path":"a.go"}`, `{}`, `not-json`, `["x"]`, `null`} {
		if _, ok := llm.InvalidToolArgsReason(json.RawMessage(raw)); ok {
			t.Fatalf("普通参数 %s 不应被识别为包装参数", raw)
		}
	}
	if _, ok := llm.InvalidToolArgsReason(nil); ok {
		t.Fatal("nil 不应识别为包装")
	}
}
