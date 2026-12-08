package controlacp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/provider/jsonrpc2"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
)

func TestMessageText(t *testing.T) {
	cases := []struct {
		name  string
		data  string
		want  string
		known bool
	}{
		{
			name:  "agent-loop 嵌套载荷",
			data:  `{"message":{"role":"assistant","content":[{"kind":"text","text":"hi"}]}}`,
			want:  "hi",
			known: true,
		},
		{
			name:  "多段文本拼接",
			data:  `{"message":{"content":[{"kind":"text","text":"你"},{"kind":"text","text":"好"}]}}`,
			want:  "你好",
			known: true,
		},
		{
			name:  "简化 text 字段",
			data:  `{"text":"hi"}`,
			want:  "hi",
			known: true,
		},
		{
			name:  "直接 message 形状",
			data:  `{"role":"user","content":[{"kind":"text","text":"问题"}]}`,
			want:  "问题",
			known: true,
		},
		{
			name:  "纯工具调用的空消息",
			data:  `{"message":{"role":"assistant","content":[]}}`,
			want:  "",
			known: true,
		},
		{
			name:  "不认识的形状",
			data:  `{"foo":1}`,
			want:  "",
			known: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, known := messageText(json.RawMessage(c.data))
			if got != c.want || known != c.known {
				t.Fatalf("messageText = (%q,%v),期望 (%q,%v)", got, known, c.want, c.known)
			}
		})
	}
}

func TestSessionUpdateSkipsEmptyAssistant(t *testing.T) {
	params := sessionUpdateParams(control.Update{
		SessionID: "s1", Kind: "assistant/message",
		Data: json.RawMessage(`{"message":{"role":"assistant","content":[]}}`),
	})
	if params != nil {
		t.Fatalf("空 assistant 消息不应产生 session/update: %+v", params)
	}
}

func TestToolKind(t *testing.T) {
	cases := map[string]string{
		"read_file":    "read",
		"list_files":   "read",
		"tool_find":    "search",
		"grep":         "search",
		"delete_file":  "delete",
		"rename_file":  "move",
		"write_file":   "edit",
		"edit_file":    "edit",
		"shell_exec":   "execute",
		"http_request": "fetch",
		"mystery":      "other",
	}
	for name, want := range cases {
		if got := toolKind(name); got != want {
			t.Fatalf("toolKind(%q) = %q,期望 %q", name, got, want)
		}
	}
}

func TestToolStatus(t *testing.T) {
	cases := map[string]string{
		"":        "completed",
		"ok":      "completed",
		"denied":  "failed",
		"error":   "failed",
		"timeout": "failed",
		"weird":   "failed",
	}
	for in, want := range cases {
		if got := toolStatus(in); got != want {
			t.Fatalf("toolStatus(%q) = %q,期望 %q", in, got, want)
		}
	}
}

func TestReplayUpdateParams(t *testing.T) {
	user := replayUpdateParams(control.Update{
		SessionID: "s1", Kind: "user/message",
		Data: json.RawMessage(`{"role":"user","content":[{"kind":"text","text":"问题"}]}`),
	})
	if user == nil {
		t.Fatal("回放应把 user/message 映射成 user_message_chunk")
	}
	update := user["update"].(map[string]any)
	if update["sessionUpdate"] != "user_message_chunk" {
		t.Fatalf("user 更新类型不符: %+v", update)
	}
	// 实时转发不回显用户消息。
	if sessionUpdateParams(control.Update{SessionID: "s1", Kind: "user/message"}) != nil {
		t.Fatal("实时转发不应回显 user/message")
	}
	// 控制面事件没有 ACP 等价物,应跳过。
	if sessionUpdateParams(control.Update{SessionID: "s1", Kind: "turn/start"}) != nil {
		t.Fatal("turn/start 不应发给 ACP")
	}
}

func TestReasoningMapping(t *testing.T) {
	params := sessionUpdateParams(control.Update{
		SessionID: "s1", Kind: control.UpdateAssistantReasoning,
		Data: json.RawMessage(`{"text":"想"}`),
	})
	if params == nil {
		t.Fatal("推理增量应产生 session/update")
	}
	update := params["update"].(map[string]any)
	if update["sessionUpdate"] != "agent_thought_chunk" {
		t.Fatalf("推理增量应映射成 agent_thought_chunk: %+v", update)
	}
	content := update["content"].(map[string]any)
	if content["text"] != "想" {
		t.Fatalf("推理文本不符: %+v", content)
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

func TestPlanMapping(t *testing.T) {
	data := planseam.Encode(planseam.Plan{
		Title: "发布",
		Steps: []planseam.Step{
			{Content: "写代码", Status: planseam.StatusPending, Priority: planseam.PriorityHigh},
			{Content: "跑测试", Status: planseam.StatusInProgress, Priority: planseam.PriorityMedium},
		},
	})
	params := sessionUpdateParams(control.Update{SessionID: "s1", Kind: planseam.EventUpdated, Data: data})
	if params == nil {
		t.Fatal("计划事件应产生 session/update")
	}
	update := params["update"].(map[string]any)
	if update["sessionUpdate"] != "plan" {
		t.Fatalf("计划应映射成 plan: %+v", update)
	}
	entries, ok := update["entries"].([]map[string]any)
	if !ok || len(entries) != 2 {
		t.Fatalf("plan entries 不符: %+v", update["entries"])
	}
	if entries[0]["content"] != "写代码" || entries[0]["status"] != "pending" || entries[0]["priority"] != "high" {
		t.Fatalf("第一步不符: %+v", entries[0])
	}
	if entries[1]["status"] != "in_progress" || entries[1]["priority"] != "medium" {
		t.Fatalf("第二步不符: %+v", entries[1])
	}
}

// TestContextInjectedMapping 守住 agent 侧注入策略的上报:映射成 `_ada/context`,
// 带来源与正文;没有来源或正文过长都要按规则处理。
func TestContextInjectedMapping(t *testing.T) {
	data, err := json.Marshal(control.ContextInjected{Source: "当前时间", Text: "## 当前时间\n2026-12-08 13:40 星期二 UTC+08:00"})
	if err != nil {
		t.Fatal(err)
	}
	params := sessionUpdateParams(control.Update{SessionID: "s1", Kind: control.UpdateContext, Data: data})
	if params == nil {
		t.Fatal("上下文上报应产生 session/update")
	}
	if params["sessionId"] != "s1" {
		t.Fatalf("sessionId 不符: %+v", params)
	}
	update := params["update"].(map[string]any)
	if update["sessionUpdate"] != "_ada/context" || update["source"] != "当前时间" {
		t.Fatalf("上下文上报映射不符: %+v", update)
	}
	if !strings.Contains(update["text"].(string), "2026-12-08") {
		t.Fatalf("正文没带上: %+v", update)
	}

	// 没有来源 → 不发明一个空标签。
	noSource, _ := json.Marshal(control.ContextInjected{Text: "x"})
	if p := sessionUpdateParams(control.Update{SessionID: "s1", Kind: control.UpdateContext, Data: noSource}); p != nil {
		t.Fatalf("缺少来源不应发给 ACP: %+v", p)
	}

	// 超长正文按上限截断,不把整段 system prompt 推给宿主。
	long, _ := json.Marshal(control.ContextInjected{Source: "大段", Text: strings.Repeat("字", maxContextReportRunes+100)})
	p := sessionUpdateParams(control.Update{SessionID: "s1", Kind: control.UpdateContext, Data: long})
	if p == nil {
		t.Fatal("超长正文仍应上报(截断后)")
	}
	text := p["update"].(map[string]any)["text"].(string)
	if !strings.HasSuffix(text, "(已截断)") || len([]rune(text)) > maxContextReportRunes+8 {
		t.Fatalf("正文没有按上限截断: %d", len([]rune(text)))
	}
}

func TestPluginEventSkipped(t *testing.T) {
	if params := sessionUpdateParams(control.Update{
		SessionID: "s1", Kind: "plugin:js-session/note",
		Data: json.RawMessage(`{"n":1}`),
	}); params != nil {
		t.Fatalf("插件自有事件不应发给 ACP: %+v", params)
	}
}

// TestMalformedUpdatesSkipped 保证映射失败时不会发明非法 sessionUpdate,
// 也不会把内部 JSON 当文本透给客户端。
func TestMalformedUpdatesSkipped(t *testing.T) {
	cases := []control.Update{
		{SessionID: "s1", Kind: "assistant/message", Data: json.RawMessage(`{"foo":1}`)},
		{SessionID: "s1", Kind: "tool/call", Data: json.RawMessage(`{"name":"x"}`)},
		{SessionID: "s1", Kind: "tool/result", Data: json.RawMessage(`{"call":{}}`)},
		{SessionID: "s1", Kind: "mystery/event", Data: json.RawMessage(`{"x":1}`)},
	}
	for _, u := range cases {
		if params := sessionUpdateParams(u); params != nil {
			t.Fatalf("%s 映射失败时应跳过,实际 %+v", u.Kind, params)
		}
	}
}
