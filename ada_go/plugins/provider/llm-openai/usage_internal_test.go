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
