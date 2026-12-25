package app

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// 跨会话检索的边界:命中条数、单条片段长度、扫描消息上限。
// 它给模型用,不是全文索引;上限保证一次调用不会把整个 state 塞进上下文。
const (
	MaxContextHits       = 50
	DefaultContextHits   = 20
	MaxContextSnippet    = 400
	contextSnippetRadius = 80
	MaxContextScan       = 20000
)

// BotContextQuery 是 bot/search 的过滤条件;零值表示不限。
type BotContextQuery struct {
	// To 是目标机器人 id;0 表示全部机器人。
	To int
	// SessionID 只搜这一条会话;0 表示该机器人的所有会话。
	SessionID int
	// Role 是内容角色:""/"all" 全部、user 用户消息、assistant 助手正文、
	// reasoning 思考、tool 工具调用/结果、context 上下文注入。
	Role string
	// Limit 是命中上限;<=0 用默认值。
	Limit int
	// IncludeArchived 为 true 时连归档会话一起搜。
	IncludeArchived bool
}

// BotContextHit 是一条命中:哪个机器人、哪条会话、哪一条消息。
type BotContextHit struct {
	BotID        int    `json:"botId"`
	BotName      string `json:"botName"`
	SessionID    int    `json:"sessionId"`
	SessionTitle string `json:"sessionTitle,omitempty"`
	MessageID    int    `json:"messageId"`
	Role         string `json:"role"`
	// Kind 是命中的内容块类型(role 的细分):text/reasoning/tool/context。
	Kind    string    `json:"kind,omitempty"`
	At      time.Time `json:"at,omitempty"`
	Snippet string    `json:"snippet"`
	// LeaderID/TaskID 非零时说明这条消息属于某个 leader 的托管任务会话。
	LeaderID int `json:"leaderId,omitempty"`
	TaskID   int `json:"taskId,omitempty"`
}

// BotContextResult 是 bot/search 的结果。
type BotContextResult struct {
	Query     string          `json:"query"`
	Total     int             `json:"total"`
	Hits      []BotContextHit `json:"hits"`
	Scanned   int             `json:"scanned"`
	Truncated bool            `json:"truncated,omitempty"`
}

// SearchBotContext 在所有（或指定）机器人的会话里做大小写不敏感的子串检索。
//
// 它只读会话快照,不改任何状态;身份由 RPC 会话绑定确定,模型只能选过滤条件。
func (a *App) SearchBotContext(query string, q BotContextQuery) (BotContextResult, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) > 200 {
		return BotContextResult{}, fmt.Errorf("检索内容不能超过 200 字符")
	}
	role := strings.ToLower(strings.TrimSpace(q.Role))
	if role == "all" {
		role = ""
	}
	switch role {
	case "", "user", "assistant", "reasoning", "tool", "context":
	default:
		return BotContextResult{}, fmt.Errorf("role 只能是 user/assistant/reasoning/tool/context/all")
	}
	// 只给 role 不给 query 是合法的:列出这个角色下的全部内容(如所有用户消息);
	// 两者都给时,先按角色收窄,再在角色内做关键词过滤。
	if query == "" && role == "" {
		return BotContextResult{}, fmt.Errorf("需要 query 或 role 至少一个")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultContextHits
	}
	if limit > MaxContextHits {
		limit = MaxContextHits
	}
	if q.To != 0 && a.BotByID(q.To) == nil {
		return BotContextResult{}, fmt.Errorf("目标机器人不存在")
	}
	res := BotContextResult{Query: query, Hits: []BotContextHit{}}
	// 命中按时间倒序：先收全部命中，排序后再截断，这样「最近发生的」一定在前。
	var all []BotContextHit
	for _, s := range a.Sessions {
		if s == nil {
			continue
		}
		if q.To != 0 && s.BotID != q.To {
			continue
		}
		if q.SessionID != 0 && s.ID != q.SessionID {
			continue
		}
		if s.Archived && !q.IncludeArchived {
			continue
		}
		bot := a.BotByID(s.BotID)
		if bot == nil {
			continue
		}
		for _, m := range s.Messages {
			if m == nil {
				continue
			}
			res.Scanned++
			if res.Scanned > MaxContextScan {
				res.Truncated = true
				break
			}
			msgRole := "user"
			if m.Role == RoleAssistant {
				msgRole = "assistant"
			}
			for _, seg := range contextSegments(m, role) {
				text := seg.text
				if strings.TrimSpace(text) == "" {
					continue
				}
				var snippet string
				if query == "" {
					// 只按角色列内容:给开头一段,不假装「命中」了某个词。
					snippet = contextHead(text, MaxContextSnippet)
				} else {
					var ok bool
					snippet, ok = contextSnippet(text, query, contextSnippetRadius)
					if !ok {
						continue
					}
				}
				hit := BotContextHit{
					BotID: bot.ID, BotName: bot.Name,
					SessionID: s.ID, SessionTitle: s.Title,
					MessageID: m.ID, Role: msgRole, Kind: seg.kind, At: m.At, Snippet: snippet,
					TaskID: s.TaskID,
				}
				if s.TaskID != 0 {
					if task := a.BotTaskByID(s.TaskID); task != nil {
						hit.LeaderID = task.LeaderID
					}
				}
				all = append(all, hit)
			}
		}
		if res.Scanned > MaxContextScan {
			break
		}
	}
	res.Total = len(all)
	// 时间倒序；同一时间用消息 id 兜底，保证结果稳定。
	sortHitsByTime(all)
	if len(all) > limit {
		all = all[:limit]
		res.Truncated = true
	}
	res.Hits = all
	return res, nil
}

// sortHitsByTime 是插入排序:命中条数有上限，且输入大多已按时间有序。
func sortHitsByTime(hits []BotContextHit) {
	for i := 1; i < len(hits); i++ {
		cur := hits[i]
		j := i - 1
		for j >= 0 && (hits[j].At.Before(cur.At) ||
			(hits[j].At.Equal(cur.At) && hits[j].MessageID < cur.MessageID)) {
			hits[j+1] = hits[j]
			j--
		}
		hits[j+1] = cur
	}
}

// contextSnippet 返回命中位置前后各 radius 个字符的片段（空白折叠），
// 没命中时 ok 为 false。大小写不敏感，但保留原文大小写。
func contextSnippet(text, query string, radius int) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	idx := strings.Index(strings.ToLower(text), strings.ToLower(query))
	if idx < 0 {
		return "", false
	}
	runes := []rune(text)
	start := utf8.RuneCountInString(text[:idx]) - radius
	if start < 0 {
		start = 0
	}
	end := utf8.RuneCountInString(text[:idx]) + utf8.RuneCountInString(query) + radius
	if end > len(runes) {
		end = len(runes)
	}
	out := strings.Join(strings.Fields(string(runes[start:end])), " ")
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	if utf8.RuneCountInString(out) > MaxContextSnippet {
		out = string([]rune(out)[:MaxContextSnippet]) + "…"
	}
	return out, true
}

// contextSegment 是一条消息里的一段可检索内容。
type contextSegment struct {
	kind string
	text string
}

// contextSegments 按 role 取出一段消息里的候选内容。
//
// role=user/assistant 只看消息主体;reasoning/tool/context 看对应的过程块。
// 这样「所有用户发送内容」与「只在工具结果里找」是同一套过滤,不需要两种接口。
func contextSegments(m *Message, role string) []contextSegment {
	out := make([]contextSegment, 0, 1+len(m.Parts))
	addText := func(kind, text string) {
		if strings.TrimSpace(text) != "" {
			out = append(out, contextSegment{kind: kind, text: text})
		}
	}
	addParts := func(kind PartKind, name string) {
		for _, p := range m.Parts {
			if p.Kind != kind {
				continue
			}
			text := p.Text
			if p.Detail != "" {
				text += "\n" + p.Detail
			}
			addText(name, text)
		}
	}
	switch role {
	case "user":
		if m.Role == RoleUser {
			addText("text", m.Text)
		}
	case "assistant":
		if m.Role == RoleAssistant {
			addText("text", m.Text)
			addParts(PartText, "text")
		}
	case "reasoning":
		addParts(PartReasoning, "reasoning")
	case "tool":
		addParts(PartTool, "tool")
	case "context":
		addParts(PartContext, "context")
	default:
		addText("text", m.Text)
		addParts(PartText, "text")
		addParts(PartReasoning, "reasoning")
		addParts(PartTool, "tool")
		addParts(PartContext, "context")
	}
	return out
}

// contextHead 取内容开头一段(按字符截断),用于「只按角色列内容」;换行折叠成空格。
func contextHead(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if max <= 0 || utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max]) + "…"
}
