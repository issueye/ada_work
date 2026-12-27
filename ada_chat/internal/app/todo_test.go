package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryPromptExcludesCurrentMessage(t *testing.T) {
	a := &App{Sessions: []*Session{{
		ID: 2, BotID: 1,
		Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "旧问题"},
			{ID: 2, Role: RoleAssistant, Text: "旧回答", Tools: []*ToolCall{{Name: "plan_set", State: ToolDone, Result: "已更新计划"}}},
			{ID: 3, Role: RoleUser, Text: "当前问题"},
			{ID: 4, Role: RoleAssistant, Streaming: true},
		},
	}}}
	got := a.HistoryPrompt(2)
	if !strings.Contains(got, "旧问题") || !strings.Contains(got, "旧回答") || !strings.Contains(got, "plan_set") {
		t.Fatalf("历史 preamble 不完整: %q", got)
	}
	if strings.Contains(got, "当前问题") {
		t.Fatalf("历史 preamble 不应包含当前用户消息: %q", got)
	}
	a.SessionByID(2).PendingHistory = "上下文"
	if taken := a.TakeHistoryPrompt(2); taken != "上下文" {
		t.Fatalf("TakeHistoryPrompt = %q", taken)
	}
	if a.TakeHistoryPrompt(2) != "" {
		t.Fatal("preamble 只能取一次")
	}
}

func TestSessionRPCIDPersists(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{Sessions: []*Session{{ID: 2, BotID: 1}}}
	a.SetSessionRPCID(2, "sess-1")
	if got := a.SessionRPCID(2); got != "sess-1" {
		t.Fatalf("SessionRPCID = %q", got)
	}
	a.SetSessionRPCID(2, "")
	if got := a.SessionRPCID(2); got != "" {
		t.Fatalf("清空后 SessionRPCID = %q", got)
	}
}

func TestClearAgentDerived(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "bot", Workspace: t.TempDir()}},
		Sessions: []*Session{
			{ID: 2, BotID: 1, Todo: &Todo{Steps: []TodoStep{{Content: "旧计划"}}}, Usage: &Usage{InputTokens: 10}},
			{ID: 3, BotID: 1},
		},
	}
	a.ClearAgentDerived(2)
	if s := a.SessionByID(2); s == nil || s.Todo != nil || s.Usage != nil {
		t.Fatalf("旧 agent 会话的 Todo/Usage 应清空: %+v", s)
	}
	if s := a.SessionByID(3); s == nil || s.Todo != nil {
		t.Fatalf("其它会话不受影响: %+v", s)
	}
}

func TestBotTodoUpdatesSessionAndPersists(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "bot", Workspace: t.TempDir()}},
		Sessions: []*Session{{
			ID: 2, BotID: 1, Title: "todo",
			Messages: []*Message{{ID: 3, Role: RoleAssistant, At: time.Now(), Streaming: true}},
		}},
	}
	a.BotTodo(1, 3, Todo{
		Title: "  发布  ",
		Steps: []TodoStep{
			{Content: "  写代码 ", Status: "completed", Priority: "high"},
			{Content: "跑测试", Status: "in_progress"},
			{Content: "  "},
			{Content: "上线", Status: "unknown", Priority: "urgent"},
		},
	})
	s := a.SessionByID(2)
	if s == nil || s.Todo == nil {
		t.Fatal("计划没有写到会话")
	}
	if s.Todo.Title != "发布" || len(s.Todo.Steps) != 3 {
		t.Fatalf("计划清洗不符: %+v", s.Todo)
	}
	if s.Todo.Steps[0].Content != "写代码" || s.Todo.Steps[0].Status != "completed" {
		t.Fatalf("第一步不符: %+v", s.Todo.Steps[0])
	}
	if s.Todo.Steps[1].Status != "in_progress" || s.Todo.Steps[1].Priority != "medium" {
		t.Fatalf("第二步默认值不符: %+v", s.Todo.Steps[1])
	}
	if s.Todo.Steps[2].Status != "pending" || s.Todo.Steps[2].Priority != "medium" {
		t.Fatalf("非法状态应回落: %+v", s.Todo.Steps[2])
	}
	if done, total := s.Todo.Counts(); done != 1 || total != 3 {
		t.Fatalf("进度不符: %d/%d", done, total)
	}

	// 重新从磁盘加载后任务仍在。
	a2 := &App{}
	a2.restore()
	if a2.SessionByID(2) == nil || a2.SessionByID(2).Todo == nil {
		t.Fatalf("重启后计划丢失: %+v", a2.Sessions)
	}
	if done, total := a2.SessionByID(2).Todo.Counts(); done != 1 || total != 3 {
		t.Fatalf("重启后进度不符: %d/%d", done, total)
	}

	// 空计划表示清除面板。
	a.BotTodo(1, 3, Todo{})
	if a.SessionByID(2).Todo != nil {
		t.Fatal("空计划应清除会话任务")
	}
}

func TestNormalizeTodoCapsSteps(t *testing.T) {
	todo := Todo{Steps: make([]TodoStep, 0, 80)}
	for i := 0; i < 80; i++ {
		todo.Steps = append(todo.Steps, TodoStep{Content: "step"})
	}
	normalizeTodo(&todo)
	if len(todo.Steps) != 50 {
		t.Fatalf("最多保留 50 步,实际 %d", len(todo.Steps))
	}
}

// 批C:plan 步稳定 id——BotTodo 按内容继承旧 id(重排不丢)、新步
// 发新号不复用已删 id、重复/形态不对的 id 清掉补号不丢步;
// 原样带过的步继承旧时间戳,改动的步打新戳。
func TestTodoStepStableIDs(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "bot", Workspace: t.TempDir()}},
		Sessions: []*Session{{
			ID: 2, BotID: 1,
			Messages: []*Message{{ID: 3, Role: RoleAssistant, At: time.Now(), Streaming: true}},
		}},
	}
	a.BotTodo(1, 3, Todo{Steps: []TodoStep{
		{Content: "写代码", Status: "completed", Evidence: "落盘"},
		{Content: "跑测试", Status: "in_progress"},
		{Content: "上线", Status: "pending"},
	}})
	s := a.SessionByID(2)
	if s.Todo.Steps[0].ID != "s1" || s.Todo.Steps[1].ID != "s2" || s.Todo.Steps[2].ID != "s3" {
		t.Fatalf("首次应补 s1/s2/s3: %+v", s.Todo.Steps)
	}
	stamp := s.Todo.Steps[0].UpdatedAt
	// 重排+删「跑测试」+加「写文档」:继承 s3/s1,新步 s4 不复用 s2。
	a.BotTodo(1, 3, Todo{Steps: []TodoStep{
		{Content: "上线", Status: "pending"},
		{Content: "写代码", Status: "completed", Evidence: "落盘"},
		{Content: "写文档", Status: "pending"},
	}})
	steps := s.Todo.Steps
	if steps[0].ID != "s3" || steps[1].ID != "s1" || steps[2].ID != "s4" {
		t.Fatalf("应按内容继承、新步不复用已删 id: %+v", steps)
	}
	if !steps[1].UpdatedAt.Equal(stamp) {
		t.Fatalf("原样带过的步应继承旧时间戳: %v vs %v", steps[1].UpdatedAt, stamp)
	}
	// 重复/形态不对的 id:清掉补号,不丢步不共用身份。
	a.BotTodo(1, 3, Todo{Steps: []TodoStep{
		{ID: "x1", Content: "甲"}, {ID: "x1", Content: "乙"}, {ID: "步 1", Content: "丙"},
	}})
	seen := map[string]bool{}
	for _, st := range s.Todo.Steps {
		if st.ID == "" || seen[st.ID] {
			t.Fatalf("步 id 应唯一非空: %+v", s.Todo.Steps)
		}
		seen[st.ID] = true
	}
	if len(s.Todo.Steps) != 3 {
		t.Fatalf("不应丢步: %+v", s.Todo.Steps)
	}
}
