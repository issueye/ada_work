// Package prompts 是 `seam/prompts` 的契约层:Section、Assemble
// 输入输出与 Prompts 接口,只放类型/事件名,不放实现(AGENTS
// §5.1)。组装引擎(排序/预算裁剪/Scope 门控)是策略实现,住
// provider/prompts(下沉批D 自 seam 搬家,插件 id 仍
// seam-prompts、服务名仍 prompts,preset 不变);消费方只认
// Prompts 接口注入,不认具体引擎类型。
package prompts

import (
	"context"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// Scope 是 section 的生命周期范围,组装时真生效(下沉批D):
//   - ScopeSession(注册缺省):稳定段,每次组装都出现;
//   - ScopeTurn:只在带 TurnID 的组装(真实轮次)出现,无轮次
//     坐标的预览/探针组装不带它;
//   - ScopeStep:只在带 StepID 的组装出现。
//
// Extra 是调用方显式为本次组装传入的段(缺省 ScopeTurn),
// 恒参与本次组装不受坐标门控——调用方已经替它定了范围。
type Scope string

const (
	ScopeSession Scope = "session"
	ScopeTurn    Scope = "turn"
	ScopeStep    Scope = "step"
)

// Section 是一段系统提示。
type Section struct {
	Key   string      `json:"key"`
	Title string      `json:"title,omitempty"`
	Body  string      `json:"body"`
	Order int         `json:"order,omitempty"`
	Scope Scope       `json:"scope,omitempty"`
	Media []llm.Block `json:"media,omitempty"`
}

// AssembleInput 是组装一次的输入。SessionID/TurnID/StepID 是
// 本次组装坐标,Scope 门控按它判定(见 Scope)。
type AssembleInput struct {
	SessionID string        `json:"sessionId,omitempty"`
	TurnID    string        `json:"turnId,omitempty"`
	StepID    string        `json:"stepId,omitempty"`
	Model     llm.ModelInfo `json:"model"`
	Budget    int           `json:"budget,omitempty"`
	// Extra 是本次运行临时追加的 section(例如子代理角色),不注册到全局
	// 引擎;与注册 section 一起排序,并经过同一份预算裁剪。
	Extra []Section `json:"extra,omitempty"`
}

// Assembly 是组装结果。
type Assembly struct {
	Sections []Section `json:"sections"`
	Text     string    `json:"text"`
	Tokens   int       `json:"tokens"`
	Dropped  []string  `json:"dropped,omitempty"`
}

// Prompts 是系统提示契约:provider/prompts 实现,agent-loop 与
// ada:prompt hostmod 只经本接口注入消费。
type Prompts interface {
	Section(s Section) (contract.Dispose, error)
	Assemble(ctx context.Context, in AssembleInput) (Assembly, error)
	Budget(ctx context.Context) (int, error)
}

// EventAssemble 是整体替换点(waterfall,输入 *Assembly);默认必须调 next。
const EventAssemble = "prompts/assemble"

// EventAssembled 是组装后的观察点(emit,输入 *Assembly)。
const EventAssembled = "prompts/assembled"
