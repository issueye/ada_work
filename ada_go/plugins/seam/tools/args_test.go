package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func editLikeRegistry(t *testing.T, got *map[string]any) *tools.Registry {
	t.Helper()
	r := tools.NewRegistry(nil)
	def := tools.ToolDef{
		Name: "edit_file",
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"path", "old", "new"},
			"properties": map[string]any{
				"path": map[string]any{"type": "string"},
				"old":  map[string]any{"type": "string"},
				"new":  map[string]any{"type": "string"},
				"all":  map[string]any{"type": "boolean"},
			},
		}),
		Handler: func(_ context.Context, call tools.CallInfo) (tools.Result, error) {
			_ = json.Unmarshal(call.Args, got)
			return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
		},
	}
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	return r
}

// 真实会话回放:19 次参数名错误全部应被归一成功,并附归一提示。
func TestAliasReplayFromRealSession(t *testing.T) {
	cases := []string{
		`{"path":"a.go","oldString":"x","newString":"y"}`,
		`{"path":"a.go","old_string":"x","new_string":"y"}`,
		`{"path":"a.go","old":"x","new_string":"y"}`,
		`{"path":"a.go","old":"x","newString":"y"}`,
		`{"file_path":"a.go","old_text":"x","new_text":"y","replace_all":true}`,
	}
	for _, args := range cases {
		var got map[string]any
		r := editLikeRegistry(t, &got)
		res, err := r.Invoke(context.Background(), tools.CallInfo{Name: "edit_file", Args: json.RawMessage(args)})
		if err != nil || res.Status != tools.StatusOK {
			t.Fatalf("%s 应归一成功: %+v %v", args, res, err)
		}
		if got["path"] != "a.go" || got["old"] != "x" || got["new"] != "y" {
			t.Fatalf("%s 归一结果不对: %v", args, got)
		}
		joined := ""
		for _, b := range res.Content {
			joined += b.Text
		}
		if !strings.Contains(joined, "参数已归一") {
			t.Fatalf("%s 应附归一提示: %s", args, joined)
		}
	}
}

// 合法字段不被别名抢:content 是 write_file 的合法字段时不改名;
// 目标字段已显式给出时别名不覆盖。
func TestAliasDoesNotStealLegalFields(t *testing.T) {
	r := tools.NewRegistry(nil)
	var got map[string]any
	def := tools.ToolDef{
		Name: "write_file",
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"path", "content"},
			"properties": map[string]any{
				"path":    map[string]any{"type": "string"},
				"content": map[string]any{"type": "string"},
			},
		}),
		Handler: func(_ context.Context, call tools.CallInfo) (tools.Result, error) {
			_ = json.Unmarshal(call.Args, &got)
			return tools.Result{Status: tools.StatusOK}, nil
		},
	}
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	res, _ := r.Invoke(context.Background(), tools.CallInfo{Name: "write_file", Args: json.RawMessage(`{"path":"a","content":"keep","text":"drop"}`)})
	if res.Status != tools.StatusOK || got["content"] != "keep" {
		t.Fatalf("合法字段被抢: %+v %v", res, got)
	}
}

// schema 错误必须可操作:未知字段、did-you-mean、参数表与示例齐全。
func TestSchemaErrorIsActionable(t *testing.T) {
	var got map[string]any
	r := editLikeRegistry(t, &got)
	res, _ := r.Invoke(context.Background(), tools.CallInfo{Name: "edit_file", Args: json.RawMessage(`{"path":"a.go","old":"x","newer":"y"}`)})
	if res.Status != tools.StatusError {
		t.Fatalf("应报错: %+v", res)
	}
	msg := res.Content[0].Text
	for _, want := range []string{"未知字段", "newer", "本工具参数", "all/new/old/path", "示例"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("错误信息缺 %q: %s", want, msg)
		}
	}
}

// content→text 归一(memory_write 真实栽过的一类)。
func TestContentToTextAlias(t *testing.T) {
	r := tools.NewRegistry(nil)
	def := echoDef()
	def.Name = "memory_write"
	def.Input = schema.FromMap(map[string]any{
		"type":       "object",
		"required":   []any{"text"},
		"properties": map[string]any{"text": map[string]any{"type": "string"}},
	})
	if _, err := r.Register(def); err != nil {
		t.Fatal(err)
	}
	res, _ := r.Invoke(context.Background(), tools.CallInfo{Name: "memory_write", Args: json.RawMessage(`{"content":"hi"}`)})
	if res.Status != tools.StatusOK || res.Content[0].Text != "hi" {
		t.Fatalf("content 应归一为 text: %+v", res)
	}
}
