// Package hostmod 是 ada:ask 的贡献者:shim 与方法实现随 seam/ask
// 一起维护,bridge 不再认识 ask 命名空间。住 seam 的子包是为了守住
// 「seam 包只放类型/错误/事件名」(AGENTS §5.1);实现只经 seam 的
// Registry 把问答交给已注册通道,会话取自 CallInfo(当前工具调用)。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:ask 的宿主模块贡献。
// ask 服务缺席时模块不进模块表(静态 import 失败),与迁移前一致。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "ask",
		ShimJS: `const host = globalThis.__adaHost;
export function ask(spec) { return JSON.parse(host.dispatch("ask", "ask", JSON.stringify(spec === undefined ? {} : spec))); }
export function notify(spec) { return JSON.parse(host.dispatch("ask", "notify", JSON.stringify(spec === undefined ? {} : spec))); }
`,
		AvailableWhen: func(lookup pluginhost.ServiceLookup) bool {
			_, ok := lookup(ask.ServiceName)
			return ok
		},
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(call), nil
		},
	}
}

type questionSpec struct {
	ID            string `json:"id"`
	Question      string `json:"question"`
	AllowFreeText bool   `json:"allowFreeText"`
	Multiple      bool   `json:"multiple"`
	Options       []struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

type askSpec struct {
	Questions []questionSpec `json:"questions"`
	TimeoutMs int64          `json:"timeoutMs"`
}

type notifySpec struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Level string `json:"level"`
}

func registry(info pluginhost.CallInfo) (*ask.Registry, error) {
	if info.Services != nil {
		if v, ok := info.Services(ask.ServiceName); ok {
			if reg, ok := v.(*ask.Registry); ok && reg != nil {
				return reg, nil
			}
		}
	}
	return nil, fmt.Errorf("ask 服务不可用:请挂载 seam-ask")
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	reg, err := registry(info)
	if err != nil {
		return nil, err
	}
	switch method {
	case "ask":
		var spec askSpec
		if err := json.Unmarshal(payload, &spec); err != nil {
			return nil, fmt.Errorf("ada:ask 参数不是合法 JSON: %w", err)
		}
		questions := make([]ask.Question, 0, len(spec.Questions))
		for _, q := range spec.Questions {
			item := ask.Question{ID: q.ID, Question: q.Question, AllowFreeText: q.AllowFreeText, Multiple: q.Multiple}
			for _, o := range q.Options {
				item.Options = append(item.Options, ask.Option{ID: o.ID, Label: o.Label, Description: o.Description})
			}
			questions = append(questions, item)
		}
		var timeout time.Duration
		if spec.TimeoutMs > 0 {
			timeout = time.Duration(spec.TimeoutMs) * time.Millisecond
		}
		ans, err := ask.Ask(ctx, reg, "", ask.Request{SessionID: info.SessionID, Questions: questions, Timeout: timeout})
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(ans.Answers)
		if err != nil {
			return nil, fmt.Errorf("ada:ask 结果编码失败: %w", err)
		}
		return body, nil
	case "notify":
		var spec notifySpec
		if err := json.Unmarshal(payload, &spec); err != nil {
			return nil, fmt.Errorf("ada:ask.notify 参数不是合法 JSON: %w", err)
		}
		level := strings.TrimSpace(spec.Level)
		if level == "" {
			level = "info"
		}
		if err := ask.Notify(ctx, reg, "", ask.Notification{
			SessionID: info.SessionID, Title: strings.TrimSpace(spec.Title),
			Text: strings.TrimSpace(spec.Text), Level: level,
		}); err != nil {
			return nil, err
		}
		return []byte("{}"), nil
	default:
		return nil, fmt.Errorf("ada:ask 没有方法 %q", method)
	}
}
