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
	// Role 是 "user" / "assistant";空表示两者都算。
	Role string
	// Limit 是命中上限;<=0 用默认值。
	Limit int
	// IncludeArchived 为 true 时连归档会话一起搜。
	IncludeArchived bool
}

// BotContextHit 是一条命中:哪个机器人、哪条会话、哪一条消息。
type BotContextHit struct {
	BotID        int       `json:"botId"`
	BotName      string    `json:"botName"`
	SessionID    int       `json:"sessionId"`
	SessionTitle string    `json:"sessionTitle,omitempty"`
	MessageID    int       `json:"messageId"`
	Role         string    `json:"role"`
	At           time.Time `json:"at,omitempty"`
	Snippet      string    `json:"snippet"`
	// TeamID/TaskID 非零时说明这条消息属于项目组/托管任务会话。
	TeamID int `json:"teamId,omitempty"`
	TaskID int `json:"taskId,omitempty"`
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
	if query == "" {
		return BotContextResult{}, fmt.Errorf("检索内容不能为空")
	}
	if utf8.RuneCountInString(query) > 200 {
		return BotContextResult{}, fmt.Errorf("检索内容不能超过 200 字符")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultContextHits
	}
	if limit > MaxContextHits {
		limit = MaxContextHits
	}
	role := strings.ToLower(strings.TrimSpace(q.Role))
	if role != "" && role != "user" && role != "assistant" {
		return BotContextResult{}, fmt.Errorf("role 只能是 user 或 assistant")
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
			if role != "" && msgRole != role {
				continue
			}
			// 结论性文本在 Text；工具/思考不进检索结果，避免命中噪声。
			snippet, ok := contextSnippet(m.Text, query, contextSnippetRadius)
			if !ok {
				continue
			}
			all = append(all, BotContextHit{
				BotID: bot.ID, BotName: bot.Name,
				SessionID: s.ID, SessionTitle: s.Title,
				MessageID: m.ID, Role: msgRole, At: m.At, Snippet: snippet,
				TeamID: s.TeamID, TaskID: s.TaskID,
			})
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
