// Package promptsprovider 是 prompts seam 的组装引擎实现
// (provider/prompts,下沉批D 自 seam/prompts 搬家):section
// 注册/稳定排序/Scope 门控/预算裁剪/assemble waterfall。
// 裁剪与预算是策略,误放 seam 会让契约包带实现、无法替换,
// 故搬 provider;插件 id 仍 seam-prompts、服务名仍 prompts、
// 配置 budget 不变,preset 与装配零改动(搬家不是下沉)。
// 消费方经 seam/prompts.Prompts 接口注入,不认本包类型。
package promptsprovider

import (
	"context"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// PluginName 是插件 id:搬家后保留 seam-prompts,旧 preset 的
// enable/disable/patch 全部继续有效。
const PluginName = "seam-prompts"

// Engine 是组装引擎。它不调用模型,只做 section 注册/排序/
// Scope 门控/预算裁剪/事件。
type Engine struct {
	mu       sync.RWMutex
	sections map[string]prompts.Section
	budget   int
	ctx      contract.Context
}

var _ prompts.Prompts = (*Engine)(nil)

// NewEngine 构造组装引擎;budget<=0 时取 4096。
func NewEngine(budget int) *Engine {
	if budget <= 0 {
		budget = 4096
	}
	return &Engine{sections: make(map[string]prompts.Section), budget: budget}
}

// Attach 绑定插件作用域,用于发事件;必须在插件 apply 内调用一次。
func (e *Engine) Attach(ctx contract.Context) {
	e.mu.Lock()
	e.ctx = ctx
	e.mu.Unlock()
}

// Section 注册一段提示;key 全局唯一,重复注册返回错误。
func (e *Engine) Section(s prompts.Section) (contract.Dispose, error) {
	if strings.TrimSpace(s.Key) == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "prompts", "section key 不能为空", false)
	}
	if s.Scope == "" {
		s.Scope = prompts.ScopeSession
	}
	switch s.Scope {
	case prompts.ScopeSession, prompts.ScopeTurn, prompts.ScopeStep:
	default:
		return nil, seamerr.New(seamerr.ErrInvalid, "prompts", "未知 scope: "+string(s.Scope), false)
	}
	e.mu.Lock()
	if _, ok := e.sections[s.Key]; ok {
		e.mu.Unlock()
		return nil, seamerr.New(seamerr.ErrInvalid, "prompts", "section key 已存在: "+s.Key, false)
	}
	e.sections[s.Key] = s
	e.mu.Unlock()
	return func(context.Context) error {
		e.mu.Lock()
		delete(e.sections, s.Key)
		e.mu.Unlock()
		return nil
	}, nil
}

// scopeMatches 判定注册 section 在本次组装坐标下是否出现
// (Scope 真生效,下沉批D):session 稳定段恒出现;turn 段只在
// 带 TurnID 的组装出现;step 段只在带 StepID 的组装出现。
// 生产路径 agent-loop 每步都带三坐标,既有注册段全是 session
// 作用域,行为与搬家前等价;无坐标的预览/探针组装不再误带
// 轮次/步级段。
func scopeMatches(scope prompts.Scope, in prompts.AssembleInput) bool {
	switch scope {
	case prompts.ScopeTurn:
		return in.TurnID != ""
	case prompts.ScopeStep:
		return in.StepID != ""
	default:
		return true
	}
}

// Assemble 按 Order,Key 排序并渲染;超预算时从尾部裁剪。
func (e *Engine) Assemble(ctx context.Context, in prompts.AssembleInput) (prompts.Assembly, error) {
	if err := ctx.Err(); err != nil {
		return prompts.Assembly{}, seamerr.Wrap(seamerr.ErrCanceled, "prompts", "组装前已取消", err)
	}
	budget := in.Budget
	if budget <= 0 {
		budget = e.budget
	}

	e.mu.RLock()
	list := make([]prompts.Section, 0, len(e.sections)+len(in.Extra))
	for _, s := range e.sections {
		if scopeMatches(s.Scope, in) {
			list = append(list, s)
		}
	}
	for _, s := range in.Extra {
		if strings.TrimSpace(s.Key) == "" || strings.TrimSpace(s.Body) == "" {
			continue
		}
		if s.Scope == "" {
			s.Scope = prompts.ScopeTurn
		}
		// Extra 是调用方显式为本次组装传入,恒参与(不走坐标
		// 门控):子代理角色段在无坐标探针组装里同样成立。
		list = append(list, s)
	}
	bus := e.ctx
	e.mu.RUnlock()

	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Order != list[j].Order {
			return list[i].Order < list[j].Order
		}
		return list[i].Key < list[j].Key
	})

	asm := prompts.Assembly{Sections: list}
	asm.Text, asm.Tokens = render(list)

	// 先给策略整体替换点;替换后的结果仍要经过预算裁剪,避免策略绕过预算。
	if bus != nil {
		if v, err := bus.Waterfall(ctx, prompts.EventAssemble, &asm); err != nil {
			return prompts.Assembly{}, err
		} else if repl, ok := v.(*prompts.Assembly); ok && repl != nil {
			asm = *repl
		}
	}

	if budget > 0 && asm.Tokens > budget {
		asm = trim(asm, budget)
	}
	if bus != nil {
		bus.EmitContext(ctx, prompts.EventAssembled, &asm)
	}
	return asm, nil
}

// Budget 返回当前提示预算(tokens)。
func (e *Engine) Budget(context.Context) (int, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.budget, nil
}

func render(list []prompts.Section) (string, int) {
	var b strings.Builder
	total := 0
	for i, s := range list {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if s.Title != "" {
			b.WriteString("## ")
			b.WriteString(s.Title)
			b.WriteString("\n")
		}
		b.WriteString(s.Body)
		total += estimateTokens(s.Title) + estimateTokens(s.Body) + 1
	}
	return b.String(), total
}

// estimateTokens 用「4 个 UTF-8 字符 ≈ 1 token」的保守估算;真实计数由 provider 负责。
func estimateTokens(s string) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

func trim(asm prompts.Assembly, budget int) prompts.Assembly {
	for len(asm.Sections) > 0 && asm.Tokens > budget {
		last := asm.Sections[len(asm.Sections)-1]
		asm.Sections = asm.Sections[:len(asm.Sections)-1]
		asm.Dropped = append([]string{last.Key}, asm.Dropped...)
		asm.Text, asm.Tokens = render(asm.Sections)
	}
	asm.Text, asm.Tokens = render(asm.Sections)
	return asm
}

// Plugin 返回 prompts provider 插件:以 Prompts 接口形态提供
// prompts 服务(消费方接口注入,不绑 Engine 具体类型)。
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		engine := NewEngine(cfg.Int("budget"))
		engine.Attach(ctx)
		var svc prompts.Prompts = engine
		_, err := ctx.Provide("prompts", svc, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("prompts")
}
