// Package askcli 是 `provider/ask-cli`:命令行交互式提问通道。
//
// 一次可能有多题:逐题打印、逐题读一行,全部答完才返回;中途超时/EOF 都按
// 错误返回,由 seam 映射成 ETIMEOUT / EINVALID。选项既可按编号回答,也可以
// 输入选项 id/label;允许自由输入时,其它文本原样作为回答。
package askcli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel"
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
				fmt.Fprint(a.out, "回答(编号/选项名,或直接输入): ")
			} else {
				fmt.Fprint(a.out, "回答: ")
			}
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
func PluginWithIO(r io.Reader, out io.Writer) kernel.Plugin {
	return kernel.Func(ProviderName, func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*ask.Registry](ctx, ask.ServiceName)
		if err != nil {
			return nil, err
		}
		return reg.Register(NewAsker(r, out))
	}).WithInject(ask.ServiceName)
}

// Plugin 返回使用标准输入输出的 ask-cli 插件。
func Plugin() kernel.Plugin {
	return PluginWithIO(os.Stdin, os.Stdout)
}

// 编译期确认实现满足 seam 契约。
var _ ask.Asker = (*Asker)(nil)
