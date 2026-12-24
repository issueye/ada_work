// Package askcli 是 `provider/ask-cli`:命令行交互式提问通道。
//
// 一次可能有多题:逐题打印、逐题读一行,全部答完才返回;中途超时/EOF 都按
// 错误返回,由 seam 映射成 ETIMEOUT / EINVALID。选项既可按编号回答,也可以
// 输入选项 id/label;允许自由输入时,其它文本原样作为回答。
//
// 多选(Multiple)在同一行里用逗号/顿号分隔多个编号或名称,例如 `1,3` 或
// `继续、停止`;整行都解析成选项才算多选,只要有一个认不出来就退回自由输入
// (允许自由输入时)或报错,不做「猜一半」。
package askcli

import (
	"bufio"
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ProviderName 是插件 id。
const ProviderName = "ask-cli"

// Name 是提问通道的名字(注册表里按名字排序;只有一个时就是它)。
const Name = "cli"

// Asker 从命令行读回答。
type Asker struct {
	reader *bufio.Reader
	out    io.Writer

	mu sync.Mutex
}

// NewAsker 构造提问通道(测试/嵌入可注入 reader 与 writer)。
func NewAsker(r io.Reader, out io.Writer) *Asker {
	return &Asker{reader: bufio.NewReader(r), out: out}
}

// Name 实现 ask.Asker。
func (a *Asker) Name() string { return Name }

// Ask 逐题展示并读取回答。
func (a *Asker) Ask(ctx context.Context, req ask.Request) (ask.Answer, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ans := ask.Answer{Answers: make([]ask.ItemAnswer, 0, len(req.Questions))}
	for i, q := range req.Questions {
		if len(req.Questions) > 1 {
			fmt.Fprintf(a.out, "\n[%d/%d] ", i+1, len(req.Questions))
		} else {
			fmt.Fprintln(a.out)
		}
		fmt.Fprintf(a.out, "提问: %s\n", q.Question)
		for j, o := range q.Options {
			line := fmt.Sprintf("  %d) %s", j+1, o.Label)
			if o.Description != "" {
				line += " — " + o.Description
			}
			fmt.Fprintln(a.out, line)
		}
		if q.AllowFreeText {
			if len(q.Options) > 0 {
				fmt.Fprint(a.out, answerPrompt(q))
			} else {
				fmt.Fprint(a.out, "回答: ")
			}
		} else if q.Multiple {
			fmt.Fprint(a.out, "选择编号(多个用逗号分隔): ")
		} else {
			fmt.Fprint(a.out, "选择编号: ")
		}
		line, err := a.readLine(ctx)
		if err != nil {
			return ask.Answer{}, err
		}
		item, ierr := parseAnswer(q, line)
		if ierr != nil {
			return ask.Answer{}, ierr
		}
		ans.Answers = append(ans.Answers, item)
	}
	return ans, nil
}

// readLine 读一行;超时返回 ctx 错误,EOF 返回 ECANCELED。
func (a *Asker) readLine(ctx context.Context) (string, error) {
	type readResult struct {
		line string
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		line, err := a.reader.ReadString('\n')
		ch <- readResult{line: line, err: err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(a.out, "(提问超时)")
		return "", ctx.Err()
	case rr := <-ch:
		line := strings.TrimSpace(rr.line)
		if line == "" {
			if rr.err != nil {
				return "", seamerr.New(seamerr.ErrCanceled, "ask", "没有输入", false)
			}
			return "", seamerr.New(seamerr.ErrInvalid, "ask", "回答不能为空", false)
		}
		return line, nil
	}
}

// parseAnswer 把一行输入映射成某题的回答。
func parseAnswer(q ask.Question, line string) (ask.ItemAnswer, error) {
	if q.Multiple {
		if item, ok := parseMultiple(q, line); ok {
			return item, nil
		}
		if q.AllowFreeText {
			return ask.ItemAnswer{ID: q.ID, Text: line}, nil
		}
		return ask.ItemAnswer{}, seamerr.New(seamerr.ErrInvalid, "ask", "无效选择: "+line, false)
	}
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(q.Options) {
		return ask.ItemAnswer{ID: q.ID, OptionID: q.Options[n-1].ID, Text: q.Options[n-1].Label}, nil
	}
	if opt, ok := ask.FindOption(q.Options, line); ok {
		return ask.ItemAnswer{ID: q.ID, OptionID: opt.ID, Text: opt.Label}, nil
	}
	if q.AllowFreeText {
		return ask.ItemAnswer{ID: q.ID, Text: line}, nil
	}
	return ask.ItemAnswer{}, seamerr.New(seamerr.ErrInvalid, "ask", "无效选择: "+line, false)
}

// parseMultiple 按逗号/顿号拆分并逐个解析成选项;有一个认不出就整体失败,
// 由调用方决定退回自由输入还是报错。Text 记选中的 label,便于通道/日志阅读。
func parseMultiple(q ask.Question, line string) (ask.ItemAnswer, bool) {
	if len(q.Options) == 0 {
		return ask.ItemAnswer{}, false
	}
	tokens := splitList(line)
	if len(tokens) == 0 {
		return ask.ItemAnswer{}, false
	}
	ids := make([]string, 0, len(tokens))
	labels := make([]string, 0, len(tokens))
	for _, tk := range tokens {
		if n, err := strconv.Atoi(tk); err == nil {
			if n < 1 || n > len(q.Options) {
				return ask.ItemAnswer{}, false
			}
			ids = append(ids, q.Options[n-1].ID)
			labels = append(labels, q.Options[n-1].Label)
			continue
		}
		opt, ok := ask.FindOption(q.Options, tk)
		if !ok {
			return ask.ItemAnswer{}, false
		}
		ids = append(ids, opt.ID)
		labels = append(labels, opt.Label)
	}
	ids = dedupeIDs(ids)
	return ask.ItemAnswer{ID: q.ID, OptionID: ids[0], OptionIDs: ids, Text: strings.Join(labels, "、")}, true
}

// splitList 按半角/全角逗号与顿号拆开,并去掉空白项。
func splitList(line string) []string {
	fields := strings.FieldsFunc(line, func(r rune) bool {
		return r == ',' || r == '，' || r == '、'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if v := strings.TrimSpace(f); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// dedupeIDs 去掉重复选中的编号(用户手滑写成 `1,1` 时不该算两项)。
func dedupeIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := ids[:0]
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// answerPrompt 是「有选项 + 允许自由输入」时的提示语;多选要明说可勾多个。
func answerPrompt(q ask.Question) string {
	if q.Multiple {
		return "回答(编号/选项名可多选,用逗号分隔,或直接输入): "
	}
	return "回答(编号/选项名,或直接输入): "
}

// Notify 打印一条通知。
func (a *Asker) Notify(_ context.Context, n ask.Notification) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	title := n.Title
	if title == "" {
		title = "通知"
	}
	fmt.Fprintf(a.out, "\n[%s] %s\n", title, n.Text)
	return nil
}

// PluginWithIO 返回使用指定 IO 的 ask-cli 插件。
func PluginWithIO(r io.Reader, out io.Writer) contract.Plugin {
	return contract.Func(ProviderName, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*ask.Registry](ctx, ask.ServiceName)
		if err != nil {
			return nil, err
		}
		return reg.Register(NewAsker(r, out))
	}).WithInject(ask.ServiceName)
}

// Plugin 返回使用标准输入输出的 ask-cli 插件。
func Plugin() contract.Plugin {
	return PluginWithIO(os.Stdin, os.Stdout)
}

// 编译期确认实现满足 seam 契约。
var _ ask.Asker = (*Asker)(nil)
