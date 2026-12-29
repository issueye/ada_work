package plugins

// 用量数据面:宿主只提供 host.usage.get 只读快照给插件。界面上
// 上下文只在输入框内右下出现一处,缓存命中在汇报用量行;此前的
// 框下整行用量插件与框上上下文浮标已整删,不再有重复展示面。
// 宿主保留「上下文上限优先用设置」这一条数据规则。

import (
	"fmt"

	"ada_chat/internal/app"
)

// UsageInfo 是最近一轮用量的只读快照。百分比与 token 缩写由插件计算,
// 宿主不把展示格式带进数据层。
type UsageInfo struct {
	Active          bool   `json:"active"`
	SessionID       int    `json:"sessionId"`
	InputTokens     int    `json:"inputTokens"`
	OutputTokens    int    `json:"outputTokens"`
	ReasoningTokens int    `json:"reasoningTokens"`
	CacheRead       int    `json:"cacheRead"`
	LastInputTokens int    `json:"lastInputTokens"`
	LastCacheRead   int    `json:"lastCacheRead"`
	ContextUsed     int    `json:"contextUsed"`
	ContextWindow   int    `json:"contextWindow"`
	Model           string `json:"model"`
}

// usageInfoOf 把会话最近一轮用量转成插件可见的快照。
//
// 上下文上限优先用供应商设置里的值:agent 没拿到模型元数据时窗口报未知(0,旧运行时曾伪造
// 8192),否则 1M 上下文的模型会被算成 100%。
func usageInfoOf(a *app.App, s *app.Session) UsageInfo {
	if s == nil || s.Usage == nil {
		return UsageInfo{}
	}
	u := *s.Usage
	window := u.ContextWindow
	if w := a.ContextWindowFor(u.Model); w > 0 {
		window = w
	}
	return UsageInfo{
		Active: true, SessionID: s.ID,
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, ReasoningTokens: u.ReasoningTokens,
		CacheRead: u.CacheRead, LastInputTokens: u.LastInputTokens, LastCacheRead: u.LastCacheRead,
		ContextUsed:   u.ContextUsed,
		ContextWindow: window, Model: u.Model,
	}
}

// usageKeyOf 是变化检测键:同一会话的新一轮用量或设置里的上下文上限变化
// 都算一次更新。effective window 来自设置,所以键要一起算进去。
func usageKeyOf(a *app.App, s *app.Session) string {
	if s == nil || s.Usage == nil {
		return ""
	}
	info := usageInfoOf(a, s)
	return fmt.Sprintf("%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%s", info.SessionID, s.Usage.At.UnixNano(),
		info.InputTokens, info.OutputTokens, info.ReasoningTokens, info.CacheRead, info.LastInputTokens, info.LastCacheRead, info.ContextUsed,
		info.ContextWindow, info.Model)
}
