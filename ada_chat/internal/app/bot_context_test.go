package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func contextFixture(t *testing.T) *App {
	t.Helper()
	restore := SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	now := time.Now()
	return &App{
		Bots: []*Bot{
			{ID: 1, Name: "小张", Workspace: t.TempDir()},
			{ID: 2, Name: "小李", Workspace: t.TempDir()},
		},
		Sessions: []*Session{
			{
				ID: 1, BotID: 1, Title: "骨架讨论", Updated: now,
				Messages: []*Message{
					{ID: 10, Role: RoleUser, Text: "把骨架方案写到 docs/tech", At: now.Add(-3 * time.Minute),
						Parts: []Part{{Kind: PartContext, Text: "工作区上下文", Detail: "AGENTS.md 要求先读文档"}}},
					{ID: 11, Role: RoleAssistant, Text: "收到，我先看 Makefile", At: now.Add(-2 * time.Minute),
						Parts: []Part{
							{Kind: PartReasoning, Text: "先确认目录结构"},
							{Kind: PartTool, Text: "read_file", Detail: "路径 docs/tech/README.md"},
						}},
				},
			},
			{
				ID: 2, BotID: 2, Title: "评审", Updated: now,
				Messages: []*Message{
					{ID: 20, Role: RoleAssistant, Text: "骨架里 internal/ 分层的理由要写清", At: now.Add(-1 * time.Minute)},
				},
			},
			{
				ID: 3, BotID: 2, Title: "旧会话", Archived: true,
				Messages: []*Message{{ID: 30, Role: RoleUser, Text: "骨架早版本", At: now.Add(-10 * time.Minute)}},
			},
		},
	}
}

func TestSearchBotContextAcrossBots(t *testing.T) {
	a := contextFixture(t)
	res, err := a.SearchBotContext("骨架", BotContextQuery{})
	if err != nil {
		t.Fatal(err)
	}
	// 归档会话默认不搜：3 条里只留 2 条。
	if res.Total != 2 || len(res.Hits) != 2 {
		t.Fatalf("命中数不对: %+v", res)
	}
	// 时间倒序：最近的一条在最前。
	if res.Hits[0].MessageID != 20 || res.Hits[1].MessageID != 10 {
		t.Fatalf("命中顺序不对: %+v", res.Hits)
	}
	if res.Hits[0].BotName != "小李" || res.Hits[0].SessionTitle != "评审" ||
		!strings.Contains(res.Hits[0].Snippet, "internal/") {
		t.Fatalf("命中字段不对: %+v", res.Hits[0])
	}

	// 归档开关。
	res, err = a.SearchBotContext("骨架", BotContextQuery{IncludeArchived: true})
	if err != nil || res.Total != 3 {
		t.Fatalf("归档会话应被搜到: %+v err=%v", res, err)
	}
}

func TestSearchBotContextFilters(t *testing.T) {
	a := contextFixture(t)
	// 按机器人。
	res, err := a.SearchBotContext("骨架", BotContextQuery{To: 2, IncludeArchived: true})
	if err != nil || res.Total != 2 || res.Hits[0].BotID != 2 {
		t.Fatalf("按机器人过滤不对: %+v err=%v", res, err)
	}
	// 按角色：两条用户消息（含归档会话里的那条）。
	res, err = a.SearchBotContext("骨架", BotContextQuery{Role: "user", IncludeArchived: true})
	if err != nil || res.Total != 2 {
		t.Fatalf("按角色过滤不对: %+v err=%v", res, err)
	}
	for _, hit := range res.Hits {
		if hit.Role != "user" {
			t.Fatalf("role=user 时不应返回助手消息: %+v", hit)
		}
	}
	// 按会话。
	res, err = a.SearchBotContext("骨架", BotContextQuery{SessionID: 2})
	if err != nil || res.Total != 1 || res.Hits[0].SessionID != 2 {
		t.Fatalf("按会话过滤不对: %+v err=%v", res, err)
	}
	// limit 截断标记。
	res, err = a.SearchBotContext("骨架", BotContextQuery{IncludeArchived: true, Limit: 1})
	if err != nil || len(res.Hits) != 1 || !res.Truncated || res.Total != 3 {
		t.Fatalf("limit/truncated 不对: %+v err=%v", res, err)
	}
}

func TestSearchBotContextValidation(t *testing.T) {
	a := contextFixture(t)
	if _, err := a.SearchBotContext("  ", BotContextQuery{}); err == nil {
		t.Fatal("空 query 应报错")
	}
	if _, err := a.SearchBotContext(strings.Repeat("长", 201), BotContextQuery{}); err == nil {
		t.Fatal("超长 query 应报错")
	}
	if _, err := a.SearchBotContext("骨架", BotContextQuery{Role: "system"}); err == nil {
		t.Fatal("非法 role 应报错")
	}
	if _, err := a.SearchBotContext("骨架", BotContextQuery{To: 99}); err == nil {
		t.Fatal("不存在的机器人应报错")
	}
}

// 大小写不敏感，但片段保留原文大小写；命中处前后要有上下文。
func TestContextSnippet(t *testing.T) {
	text := "第一段\n第二段提到 MakeFile 构建，后面还有很多内容要保留下来作为上下文"
	snippet, ok := contextSnippet(text, "makefile", 10)
	if !ok {
		t.Fatal("应命中（大小写不敏感）")
	}
	if !strings.Contains(snippet, "MakeFile") {
		t.Fatalf("片段应保留原文大小写: %q", snippet)
	}
	if strings.Contains(snippet, "\n") {
		t.Fatalf("片段应折叠换行: %q", snippet)
	}
	if _, ok := contextSnippet("没有关键词", "MakeFile", 10); ok {
		t.Fatal("未命中应返回 false")
	}
	if _, ok := contextSnippet("   ", "x", 10); ok {
		t.Fatal("空白文本不应命中")
	}
}

// TestSearchBotContextRoleOnly 守住「只给角色」:列出该角色下的全部内容,不需要关键词。
func TestSearchBotContextRoleOnly(t *testing.T) {
	a := contextFixture(t)
	res, err := a.SearchBotContext("", BotContextQuery{Role: "user", IncludeArchived: true})
	if err != nil {
		t.Fatalf("只按角色检索失败: %v", err)
	}
	if res.Total != 2 || len(res.Hits) != 2 {
		t.Fatalf("role=user 应列出两条用户消息: %+v", res)
	}
	for _, hit := range res.Hits {
		if hit.Role != "user" || hit.Kind != "text" || hit.Snippet == "" {
			t.Fatalf("命中字段不对: %+v", hit)
		}
	}
}

// TestSearchBotContextContentKinds 守住内容角色:思考/工具/上下文注入可以单独检索,
// 并且关键词只在这些块里过滤。
func TestSearchBotContextContentKinds(t *testing.T) {
	a := contextFixture(t)
	// 所有思考块。
	res, err := a.SearchBotContext("", BotContextQuery{Role: "reasoning"})
	if err != nil || res.Total != 1 || res.Hits[0].Kind != "reasoning" {
		t.Fatalf("role=reasoning 不对: %+v err=%v", res, err)
	}
	// 只在工具块里过滤关键词:docs/tech 出现在工具详情里。
	res, err = a.SearchBotContext("docs/tech", BotContextQuery{Role: "tool"})
	if err != nil || res.Total != 1 || res.Hits[0].Kind != "tool" || !strings.Contains(res.Hits[0].Snippet, "docs/tech") {
		t.Fatalf("role=tool 过滤不对: %+v err=%v", res, err)
	}
	// 同一个词在 role=user 下也命中(用户正文),但不会串到工具块。
	res, err = a.SearchBotContext("docs/tech", BotContextQuery{Role: "user"})
	if err != nil || res.Total != 1 || res.Hits[0].Kind != "text" {
		t.Fatalf("role=user 过滤不对: %+v err=%v", res, err)
	}
	// 上下文注入块。
	res, err = a.SearchBotContext("AGENTS.md", BotContextQuery{Role: "context"})
	if err != nil || res.Total != 1 || res.Hits[0].Kind != "context" {
		t.Fatalf("role=context 不对: %+v err=%v", res, err)
	}
	// all 不传 role 时,思考内容也能被搜到。
	res, err = a.SearchBotContext("目录结构", BotContextQuery{})
	if err != nil || res.Total != 1 || res.Hits[0].Kind != "reasoning" {
		t.Fatalf("默认应包含思考块: %+v err=%v", res, err)
	}
}
