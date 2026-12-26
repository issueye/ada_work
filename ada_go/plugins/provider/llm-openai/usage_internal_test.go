package openai

import "testing"

// TestUsageFromWireCache 守住缓存命中数的三种写法:OpenAI 顶层、DeepSeek
// prompt_cache_hit_tokens、OpenAI 新版嵌套 prompt_tokens_details。
// 取值直接影响宿主显示的「缓存命中率」,不能因为写法不同就显示 0。
func TestUsageFromWireCache(t *testing.T) {
	cases := []struct {
		name string
		wire wireUsage
		want int
	}{
		{"OpenAI 顶层", wireUsage{PromptTokens: 100, CachedTokens: 42}, 42},
		{"DeepSeek 命中字段", wireUsage{PromptTokens: 100, PromptCacheHitTokens: 37}, 37},
		{"OpenAI 嵌套", wireUsage{PromptTokens: 100, PromptTokensDetails: &struct {
			CachedTokens int `json:"cached_tokens"`
		}{CachedTokens: 21}}, 21},
		{"顶层优先于嵌套", wireUsage{PromptTokens: 100, CachedTokens: 9, PromptCacheHitTokens: 7}, 9},
		{"没有缓存信息", wireUsage{PromptTokens: 100}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := usageFromWire(c.wire)
			if got.InputTokens != 100 || got.CacheRead != c.want {
				t.Fatalf("usageFromWire = %+v,期望 input=100 cacheRead=%d", got, c.want)
			}
		})
	}
}

// TestUsageFromWireReasoning 守批 S 思考 token 口径:OpenAI 嵌套
// completion_tokens_details.reasoning_tokens 与顶层 reasoning_tokens
// 两种写法,嵌套优先,超 completion 夹住,不报为 0(未知不是 0%)。
func TestUsageFromWireReasoning(t *testing.T) {
	details := func(n int) *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} {
		return &struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		}{ReasoningTokens: n}
	}
	cases := []struct {
		name string
		wire wireUsage
		want int
	}{
		{"OpenAI 嵌套", wireUsage{CompletionTokens: 293000, CompletionTokensDetails: details(284000)}, 284000},
		{"顶层平铺", wireUsage{CompletionTokens: 1000, ReasoningTokens: 900}, 900},
		{"嵌套优先", wireUsage{CompletionTokens: 1000, ReasoningTokens: 1, CompletionTokensDetails: details(900)}, 900},
		{"超 completion 夹住", wireUsage{CompletionTokens: 100, CompletionTokensDetails: details(150)}, 100},
		{"没报为未知 0", wireUsage{CompletionTokens: 100}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := usageFromWire(c.wire); got.ReasoningTokens != c.want {
				t.Fatalf("usageFromWire = %+v,期望 reasoning=%d", got, c.want)
			}
		})
	}
}
