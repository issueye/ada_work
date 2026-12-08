// Package ask 是「向用户提问/通知」的 seam:接口、错误与注册表,不含实现。
//
// 提问是**交互**,不是审批:审批是 fail-closed 的门禁(拒绝是安全结果),
// 提问的「用户没回答」只是超时/取消,由工具层决定怎么回给模型。
// 一次可以问多题(表单式),通道负责一次收齐所有回答;谁来问由宿主决定
// (CLI 终端、桌面弹窗、ACP 客户端),插件只声明问题与选项。
package ask

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ServiceName 是 ask 服务在 kernel 里的名字。
const ServiceName = "ask"

// DefaultTimeout 是没写超时的提问默认等多久。人回答比审批慢,给足时间。
const DefaultTimeout = 5 * time.Minute

// MaxQuestions 是一次提问最多的题数;再多就该分几次问。
const MaxQuestions = 10

// Option 是问题的一个可选项。
type Option struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Question 是一道题:题干 + 选项 + 是否允许自由输入。
type Question struct {
	ID            string   `json:"id"`
	Question      string   `json:"question"`
	Options       []Option `json:"options,omitempty"`
	AllowFreeText bool     `json:"allowFreeText,omitempty"`
}

// Request 是一次提问(一题或多题)。
type Request struct {
	SessionID string         `json:"sessionId"`
	Questions []Question     `json:"questions"`
	Timeout   time.Duration  `json:"timeout,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

// ItemAnswer 是一道题的回答:选项(OptionID)或自由文本(Text)。
type ItemAnswer struct {
	ID       string `json:"id"`
	OptionID string `json:"optionId,omitempty"`
	Text     string `json:"text,omitempty"`
}

// Answer 是一次提问的回答集合,顺序与题目一致。
type Answer struct {
	Answers []ItemAnswer `json:"answers"`
}

// Notification 是单向通知,不等回答。
type Notification struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text"`
	Level     string `json:"level,omitempty"` // info | success | warning | error
}

// Asker 是提问通道的实现(CLI 终端、桌面弹窗、ACP 客户端)。
type Asker interface {
	Name() string
	Ask(ctx context.Context, req Request) (Answer, error)
	Notify(ctx context.Context, n Notification) error
}

// Registry 是 ask 插件提供的服务值:通道注册于此。
//
// 选择规则固定:默认取名字排序后的第一个;没有通道时调用方必须如实报错,
// 不能假装用户回答了。
type Registry struct {
	mu     sync.RWMutex
	askers map[string]Asker
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{askers: make(map[string]Asker)}
}

// Register 注册提问通道;dispose 时注销。
func (r *Registry) Register(impl Asker) (kernel.Dispose, error) {
	if impl == nil || impl.Name() == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "ask", "提问通道不能为空", false)
	}
	name := impl.Name()
	r.mu.Lock()
	if r.askers == nil {
		r.askers = make(map[string]Asker)
	}
	if _, exists := r.askers[name]; exists {
		r.mu.Unlock()
		return nil, seamerr.New(seamerr.ErrInvalid, "ask", "提问通道已注册: "+name, false)
	}
	r.askers[name] = impl
	r.mu.Unlock()
	return func(context.Context) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.askers, name)
		return nil
	}, nil
}

// Names 返回已注册通道的名字(排序后)。
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.askers))
	for name := range r.askers {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Get 按名字取通道;name 为空时取排序后的第一个。
func (r *Registry) Get(name string) (Asker, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.askers) == 0 {
		return nil, seamerr.Unimplemented("ask", "没有可用的提问通道")
	}
	if name == "" {
		names := make([]string, 0, len(r.askers))
		for n := range r.askers {
			names = append(names, n)
		}
		sort.Strings(names)
		return r.askers[names[0]], nil
	}
	if impl, ok := r.askers[name]; ok {
		return impl, nil
	}
	return nil, seamerr.Unimplemented("ask", "找不到提问通道: "+name)
}

// Ask 校验请求并交给通道;超时与取消在这里统一映射成错误码。
//
// 返回的回答必须覆盖每一道题;缺题、选项越界都按 EINVALID 拒绝,
// 避免调用方把「没答」误当成「用户选了空」。
func Ask(ctx context.Context, reg *Registry, backend string, req Request) (Answer, error) {
	if reg == nil {
		return Answer{}, seamerr.Unimplemented("ask", "ask 服务不可用")
	}
	if err := normalize(&req); err != nil {
		return Answer{}, err
	}
	impl, err := reg.Get(backend)
	if err != nil {
		return Answer{}, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ans, err := impl.Ask(actx, req)
	if err != nil {
		switch {
		case errorsIsTimeout(err):
			return Answer{}, seamerr.New(seamerr.ErrTimeout, "ask", "等待用户回答超时", true)
		case errorsIsCanceled(err):
			return Answer{}, seamerr.New(seamerr.ErrCanceled, "ask", "等待用户回答被取消", false)
		}
		return Answer{}, err
	}
	return validateAnswers(req.Questions, ans)
}

// normalize 清理并校验题目:补 id、去空、检查选项与自由输入。
func normalize(req *Request) error {
	if len(req.Questions) == 0 {
		return seamerr.New(seamerr.ErrInvalid, "ask", "至少需要一道题", false)
	}
	if len(req.Questions) > MaxQuestions {
		return seamerr.New(seamerr.ErrInvalid, "ask", fmt.Sprintf("一次最多 %d 道题", MaxQuestions), false)
	}
	seen := map[string]bool{}
	for i := range req.Questions {
		q := &req.Questions[i]
		q.ID = strings.TrimSpace(q.ID)
		if q.ID == "" {
			q.ID = fmt.Sprintf("q%d", i+1)
		}
		if seen[q.ID] {
			return seamerr.New(seamerr.ErrInvalid, "ask", "题目 id 重复: "+q.ID, false)
		}
		seen[q.ID] = true
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" {
			return seamerr.New(seamerr.ErrInvalid, "ask", "question 不能为空", false)
		}
		optSeen := map[string]bool{}
		for j := range q.Options {
			o := &q.Options[j]
			o.ID = strings.TrimSpace(o.ID)
			o.Label = strings.TrimSpace(o.Label)
			if o.ID == "" || o.Label == "" {
				return seamerr.New(seamerr.ErrInvalid, "ask", "选项的 id 与 label 不能为空", false)
			}
			if optSeen[o.ID] {
				return seamerr.New(seamerr.ErrInvalid, "ask", "选项 id 重复: "+o.ID, false)
			}
			optSeen[o.ID] = true
		}
		if len(q.Options) == 0 && !q.AllowFreeText {
			return seamerr.New(seamerr.ErrInvalid, "ask", "题目需要选项或允许自由输入: "+q.ID, false)
		}
	}
	return nil
}

// validateAnswers 检查每个问题都有回答,且选项属于该题。
func validateAnswers(questions []Question, ans Answer) (Answer, error) {
	byID := make(map[string]ItemAnswer, len(ans.Answers))
	for _, a := range ans.Answers {
		byID[a.ID] = a
	}
	out := Answer{Answers: make([]ItemAnswer, 0, len(questions))}
	for _, q := range questions {
		a, ok := byID[q.ID]
		if !ok {
			return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "有一道题没有回答: "+q.ID, true)
		}
		a.Text = strings.TrimSpace(a.Text)
		if a.OptionID == "" && a.Text == "" {
			return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "有一道题回答为空: "+q.ID, true)
		}
		if a.OptionID != "" {
			if _, ok := FindOption(q.Options, a.OptionID); !ok {
				return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "选项不属于该题: "+a.OptionID, false)
			}
		}
		out.Answers = append(out.Answers, a)
	}
	return out, nil
}

// Notify 发一条单向通知;没有通道时返回错误,由调用方决定是否忽略。
func Notify(ctx context.Context, reg *Registry, backend string, n Notification) error {
	if reg == nil {
		return seamerr.Unimplemented("ask", "ask 服务不可用")
	}
	n.Text = strings.TrimSpace(n.Text)
	if n.Text == "" {
		return seamerr.New(seamerr.ErrInvalid, "ask", "通知内容不能为空", false)
	}
	impl, err := reg.Get(backend)
	if err != nil {
		return err
	}
	if err := impl.Notify(ctx, n); err != nil {
		return fmt.Errorf("发送通知失败: %w", err)
	}
	return nil
}

// FindOption 按 id 或 label 找选项(大小写不敏感);找不到返回 false。
func FindOption(options []Option, value string) (Option, bool) {
	v := strings.TrimSpace(value)
	for _, o := range options {
		if o.ID == v || strings.EqualFold(o.Label, v) {
			return o, true
		}
	}
	return Option{}, false
}

// Single 构造一题的请求,方便调用方(confirm 等)。
func Single(sessionID, question string, options []Option, allowFreeText bool) Request {
	return Request{SessionID: sessionID, Questions: []Question{{
		Question: question, Options: options, AllowFreeText: allowFreeText,
	}}}
}

func errorsIsTimeout(err error) bool  { return errors.Is(err, context.DeadlineExceeded) }
func errorsIsCanceled(err error) bool { return errors.Is(err, context.Canceled) }

// Plugin 返回 seam/ask 插件:只提供 Registry 服务,不连接任何通道。
func Plugin() kernel.Plugin {
	return kernel.Func("seam-ask", func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		_, err := ctx.Provide(ServiceName, NewRegistry(), kernel.WithVersion(1), kernel.WithKind("object"))
		return nil, err
	}).WithProvide(ServiceName)
}
