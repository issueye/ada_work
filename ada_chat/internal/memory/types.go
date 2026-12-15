// Package memory 定义「统一记忆」的存储契约与内置实现。
//
// 为什么要有接口:记忆的存放方式会变(JSON 快照、SQLite、向量库、远程服务),
// 但「谁能读、写什么、怎么检索」是宿主与 agent 之间的稳定约定。宿主只依赖
// memory.Store,换实现不需要动 host.memory.* 与 memory-helper。
//
// 生命周期:实现由宿主创建并持有;宿主是唯一写者。agent 不直接接触存储。
package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Scope 是记录的可见性单位,不是存储分片。
type Scope string

// Global 是所有机器人都能读的作用域。
const Global Scope = "global"

// Record 是一条记忆。
type Record struct {
	ID         string   `json:"id"`
	Scope      Scope    `json:"scope"`
	Text       string   `json:"text"`
	Tags       []string `json:"tags,omitempty"`
	Importance int      `json:"importance,omitempty"`
	Source     string   `json:"source,omitempty"`
	// Meta 是写入方附带的轻量元数据（如团队记忆的登记人、幂等键）。
	// Store 只负责原样保存和返回；检索只使用正文与标签，不索引 Meta。
	Meta      map[string]string `json:"meta,omitempty"`
	Hash      string            `json:"hash"`
	CreatedAt time.Time         `json:"createdAt"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

// Stats 是只读统计。
type Stats struct {
	Total       int            `json:"total"`
	ByScope     map[string]int `json:"byScope"`
	Bytes       int64          `json:"bytes"`
	LastWriteAt time.Time      `json:"lastWriteAt,omitempty"`
}

// BotScope 返回机器人的私有作用域。
func BotScope(botID int) Scope { return Scope(fmt.Sprintf("bot:%d", botID)) }

// TeamScope 返回项目组的作用域。
func TeamScope(teamID int) Scope { return Scope(fmt.Sprintf("team:%d", teamID)) }

// SessionScope 返回一次会话的临时作用域。
func SessionScope(sessionID int) Scope { return Scope(fmt.Sprintf("session:%d", sessionID)) }

// ParseScope 校验并拆解作用域;kind 为 global/bot/team/session。
func ParseScope(raw string) (kind string, id int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == string(Global) {
		return "global", 0, true
	}
	i := strings.IndexByte(raw, ':')
	if i <= 0 || i == len(raw)-1 {
		return "", 0, false
	}
	kind = raw[:i]
	if kind != "bot" && kind != "team" && kind != "session" {
		return "", 0, false
	}
	if _, err := fmt.Sscanf(raw[i+1:], "%d", &id); err != nil || id <= 0 {
		return "", 0, false
	}
	return kind, id, true
}

// ValidScope 报告作用域字符串是否合法。
func ValidScope(raw string) bool {
	_, _, ok := ParseScope(raw)
	return ok
}

// Visible 判断一条记录是否落在给定可见作用域里。
func Visible(scope Scope, scopes []string) bool {
	for _, s := range scopes {
		if s == string(scope) {
			return true
		}
	}
	return false
}

// Hash 按正文算稳定 hash:同作用域下正文相同视为同一条记忆。
func Hash(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:8])
}

// Tags 去掉空白标签并去重。
func Tags(tags []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// tokenMin 是最短索引词长:CJK 用二元组,ASCII 用整词。
const tokenMin = 2

// Tokens 生成检索词:ASCII 走整词,CJK 走相邻二元组;统一小写。
func Tokens(text string) []string {
	text = strings.ToLower(text)
	seen := map[string]bool{}
	var out []string
	var ascii strings.Builder
	var cjk []rune
	flushASCII := func() {
		if ascii.Len() >= tokenMin {
			tok := ascii.String()
			if !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
		ascii.Reset()
	}
	flushCJK := func() {
		for i := 0; i+1 < len(cjk); i++ {
			tok := string(cjk[i : i+2])
			if !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
		cjk = cjk[:0]
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			flushASCII()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			ascii.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return out
}
