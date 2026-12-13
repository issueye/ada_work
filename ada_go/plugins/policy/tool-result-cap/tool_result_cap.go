// Package toolresultcap 是 `policy/tool-result-cap`:限制单个工具结果进入模型的字节数。
//
// 为什么必须有上限:工具结果会被写进会话,之后每一次模型请求都带着它。一次
// 200 KB 的文件读取不是「一次多花 200 KB」,而是之后每一轮都多 200 KB——上下文
// 被撑大一个数量级,上游前缀缓存的命中率随之塌下来(实测见 docs/prompt-cache.md)。
//
// 它只改模型看到的内容,不改执行结果本身:Status/Details/Usage 原样保留,
// UI 仍能拿到完整细节。截断用「头 + 省略标记 + 尾」,错误与汇总通常在一头一尾。
package toolresultcap

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "tool-result-cap"

// Priority 与其它 tools 策略一致;post-execute 链上目前只有它。
const Priority = 250

// DefaultMaxBytes 是单条工具结果的默认上限(32 KiB,约 1 万 token 的正文)。
//
// 选这个数的理由:一次工具调用通常只需要「够判断」的信息;更大的结果应该
// 分页读(read_file 的 offset/limit)或缩小搜索范围,而不是整段塞进历史。
const DefaultMaxBytes = 32 << 10

// minMaxBytes 是配置下限:再小就连省略标记都放不下。
const minMaxBytes = 512

// markerReserve 是省略标记的预留空间;标记里的数字最长十位数,320 字节留足了余量。
const markerReserve = 320

type config struct {
	// MaxBytes 是单条工具结果的字节上限;<=0 用 DefaultMaxBytes。
	MaxBytes int `json:"maxBytes,omitempty"`
}

// normalize 把配置夹到可用范围。
func normalize(n int) int {
	if n <= 0 {
		return DefaultMaxBytes
	}
	if n < minMaxBytes {
		return minMaxBytes
	}
	return n
}

// Cap 截断超过 maxBytes 的文本块,返回被截断的块数。
//
// 图片/结构化块不动:它们不是「一段正文」,截断会把语义坐坏。
func Cap(res *tools.Result, maxBytes int) int {
	if res == nil {
		return 0
	}
	maxBytes = normalize(maxBytes)
	cut := 0
	for i := range res.Content {
		b := &res.Content[i]
		if b.Kind != llm.BlockText || len(b.Text) <= maxBytes {
			continue
		}
		b.Text = truncate(b.Text, maxBytes)
		cut++
	}
	return cut
}

// truncate 保留头部与尾部,中间换成省略标记。
//
// 头尾比例 2:1:文件的尾部常有结论/错误,但头部决定「这是什么」,多留一点更省一次分页。
func truncate(s string, maxBytes int) string {
	total := len(s)
	budget := maxBytes - markerReserve
	if budget < maxBytes/3 {
		budget = maxBytes / 3
	}
	headLen := budget * 2 / 3
	tailLen := budget - headLen
	for {
		head := cutHead(s, headLen)
		tail := cutTail(s, tailLen)
		omitted := total - len(head) - len(tail)
		marker := fmt.Sprintf(
			"\n…（结果已截断：原文 %d 字节，保留头 %d 与尾 %d 字节，省略 %d 字节；需要完整内容请分页读取或缩小范围）\n",
			total, len(head), len(tail), omitted,
		)
		out := head + marker + tail
		if len(out) <= maxBytes || headLen == 0 {
			return out
		}
		// 标记比预留更长时从头里扣,不牺牲尾部(尾部常带错误与结论)。
		if over := len(out) - maxBytes; over < headLen {
			headLen -= over
		} else {
			headLen = 0
		}
	}
}

// cutHead 取前 n 字节,并在 UTF-8 字符边界上收口。
func cutHead(s string, n int) string {
	if n >= len(s) {
		return s
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cutTail 取后 n 字节,并在 UTF-8 字符边界上收口。
func cutTail(s string, n int) string {
	if n >= len(s) {
		return s
	}
	if n <= 0 {
		return ""
	}
	start := len(s) - n
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// Handler 返回 tools/post-execute waterfall handler:先让下游跑完,再截断结果。
func Handler(maxBytes int) kernel.WaterfallHandler {
	maxBytes = normalize(maxBytes)
	return func(_ context.Context, _ *kernel.Context, input any, next kernel.Next) (any, error) {
		out, err := next(input)
		if err != nil {
			return out, err
		}
		if res, ok := out.(*tools.Result); ok && res != nil {
			Cap(res, maxBytes)
		}
		return out, nil
	}
}

// Plugin 返回 tool-result-cap 插件:inject tools,注册 post-execute 截断。
func Plugin() kernel.Plugin {
	return kernel.Func(PolicyName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		if _, err := kernel.Service[*tools.Registry](ctx, "tools"); err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "tool-result-cap: 解析配置失败: %v", err)
		}
		return ctx.OnWaterfall(tools.EventPostExecute, Handler(conf.MaxBytes), kernel.WithPriority(Priority)), nil
	}).WithInject("tools")
}
