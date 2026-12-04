// Package ask 是「向用户提问/通知」的 seam:接口、错误与注册表,不含实现。
//
// 提问是**交互**,不是审批:审批是 fail-closed 的门禁(拒绝是安全结果),
// 提问的「用户没回答」只是超时/取消,由工具层决定怎么回给模型。
// 谁来问由宿主决定(CLI 终端、桌面弹窗、ACP 客户端),插件只声明问题与选项。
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

// Option 是问题的一个可选项。
type Option struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Request 是一次提问。
type Request struct {
	SessionID     string         `json:"sessionId"`
	Question      string         `json:"question"`
	Options       []Option       `json:"options,omitempty"`
	AllowFreeText bool           `json:"allowFreeText,omitempty"`
	Timeout       time.Duration  `json:"timeout,omitempty"`
	Details       map[string]any `json:"details,omitempty"`
}

// Answer 是用户的回答:选项(OptionID)或自由文本(Text),两者可同时有。
type Answer struct {
	OptionID string `json:"optionId,omitempty"`
	Text     string `json:"text,omitempty"`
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
func Ask(ctx context.Context, reg *Registry, backend string, req Request) (Answer, error) {
	if reg == nil {
		return Answer{}, seamerr.Unimplemented("ask", "ask 服务不可用")
	}
	req.Question = strings.TrimSpace(req.Question)
	if req.Question == "" {
		return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "question 不能为空", false)
	}
	if len(req.Options) == 0 && !req.AllowFreeText {
		return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "提问需要选项或允许自由输入", false)
	}
	seen := map[string]bool{}
	for i := range req.Options {
		req.Options[i].ID = strings.TrimSpace(req.Options[i].ID)
		req.Options[i].Label = strings.TrimSpace(req.Options[i].Label)
		if req.Options[i].ID == "" || req.Options[i].Label == "" {
			return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "选项的 id 与 label 不能为空", false)
		}
		if seen[req.Options[i].ID] {
			return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "选项 id 重复: "+req.Options[i].ID, false)
		}
		seen[req.Options[i].ID] = true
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
		case errors.Is(err, context.DeadlineExceeded):
			return Answer{}, seamerr.New(seamerr.ErrTimeout, "ask", "等待用户回答超时", true)
		case errors.Is(err, context.Canceled):
			return Answer{}, seamerr.New(seamerr.ErrCanceled, "ask", "等待用户回答被取消", false)
		}
		return Answer{}, err
	}
	if ans.OptionID == "" && strings.TrimSpace(ans.Text) == "" {
		return Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "通道返回了空回答", true)
	}
	return ans, nil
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

// Plugin 返回 seam/ask 插件:只提供 Registry 服务,不连接任何通道。
func Plugin() kernel.Plugin {
	return kernel.Func("seam-ask", func(ctx *kernel.Context, _ kernel.Config) (kernel.Dispose, error) {
		_, err := ctx.Provide(ServiceName, NewRegistry(), kernel.WithVersion(1), kernel.WithKind("object"))
		return nil, err
	}).WithProvide(ServiceName)
}
