// Package hostmod 是 ada:prompt 的贡献者:shim 与 section 注册实现
// 随 seam/prompts 一起维护,bridge 不再认识 prompt 命名空间。住 seam
// 的子包是为了守住「seam 包只放类型/错误/事件名」(AGENTS §5.1)。
//
// ada:prompt 的纯函数部分(往 messages 里插系统段)全在 shim 里:
// 多个 llm/request 注入者共用同一套去重/定位逻辑,避免各自手写
// splice。两个位置是显式选择而不是随手 splice——提示词缓存是前缀
// 缓存,位置决定命中长度:
//   - insertSystemSection:插在第一条 system 之后(稳定内容,靠前=缓存前缀里)
//   - appendSystemSection:追加到最末尾(每轮易变的内容,靠后=只废掉它自己之后)
//
// section() 注册一条系统提示 section,只允许在消费插件 apply 期间
// 调用(CallInfo.Applying);实例按消费插件持有注册的 dispose,
// 插件卸载时随 hostSession 关闭一并撤销。pool 多槽位会重复 apply
// 同一份脚本:同 key 同内容视为幂等,同 key 不同内容仍报错。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sync"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:prompt 的宿主模块贡献。模块始终可导入;
// prompts 服务缺席时 section() 调用报错,与迁移前一致。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS:     "prompt",
		ShimJS: shimJS,
		New: func(consumer pluginhost.Consumer) (pluginhost.Instance, error) {
			return &instance{plugin: consumer.PluginID, sections: map[string]prompts.Section{}}, nil
		},
	}
}

const shimJS = `const host = globalThis.__adaHost;
const norm = (s) => s.replace(/^\s+/, "");
const injected = (m, marker) => {
  if (!m || m.role !== "system") return false;
  const blocks = Array.isArray(m.content) ? m.content : [];
  for (const b of blocks) if (b && typeof b.text === "string" && norm(b.text).indexOf(marker) === 0) return true;
  return false;
};
const blockAt = (m, marker) => {
  if (!m || m.role !== "system") return -1;
  const blocks = Array.isArray(m.content) ? m.content : [];
  for (let i = 0; i < blocks.length; i++) {
    const b = blocks[i];
    if (b && typeof b.text === "string" && norm(b.text).indexOf(marker) === 0) return i;
  }
  return -1;
};
export function hasSystemSection(messages, marker) {
  if (!Array.isArray(messages) || typeof marker !== "string" || marker === "") return false;
  for (const m of messages) if (injected(m, marker)) return true;
  return false;
}
export function section(title, body, order, key) {
  host.dispatch("prompt", "section", JSON.stringify({
    title: String(title), body: String(body), order: Number(order) || 0,
    key: key === undefined || key === null ? "" : String(key),
  }));
}
export function insertSystemSection(messages, marker, text) {
  if (!Array.isArray(messages) || typeof marker !== "string" || marker === "" ||
      typeof text !== "string" || text === "") return messages;
  if (hasSystemSection(messages, marker)) return messages;
  const at = messages.length > 0 && messages[0] && messages[0].role === "system" ? 1 : 0;
  messages.splice(at, 0, { role: "system", content: [{ kind: "text", text: text }] });
  return messages;
}

// appendSystemSection 把一段系统内容放到**请求最末尾**,已有同名段时原位替换。
// 用在「每轮都可能变」的注入上(记忆召回、后台结果、会话回顾):它们排在所有稳定内容和
// 历史对话之后,变动只让自身之后的一小段重算,前面整段仍命中前缀缓存。
export function appendSystemSection(messages, marker, text) {
  if (!Array.isArray(messages) || typeof marker !== "string" || marker === "" ||
      typeof text !== "string" || text === "") return messages;
  for (let i = 0; i < messages.length; i++) {
    const at = blockAt(messages[i], marker);
    if (at < 0) continue;
    const kept = messages[i].content.slice();
    kept[at] = { kind: "text", text: text };
    messages[i] = { role: "system", content: kept };
    return messages;
  }
  messages.push({ role: "system", content: [{ kind: "text", text: text }] });
  return messages;
}
`

// instance 是一个消费插件的 ada:prompt 实例:持有它注册的 section。
type instance struct {
	plugin string

	mu       sync.Mutex
	sections map[string]prompts.Section
	disposes []contract.Dispose
}

func (in *instance) Call(_ context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "section" {
		return nil, fmt.Errorf("ada:prompt 没有方法 %q", method)
	}
	if !info.Applying {
		return nil, fmt.Errorf("prompt.section 只能在 apply 期间调用")
	}
	var req struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Order int    `json:"order"`
		Key   string `json:"key"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("prompt.section 的参数不是合法 JSON: %w", err)
	}
	if req.Title == "" {
		return nil, fmt.Errorf("prompt.section 的 title 必须是非空字符串")
	}
	if req.Body == "" {
		return nil, fmt.Errorf("prompt.section 的 body 必须是非空字符串")
	}
	var engine *prompts.Engine
	if info.Services != nil {
		if v, ok := info.Services("prompts"); ok {
			engine, _ = v.(*prompts.Engine)
		}
	}
	if engine == nil {
		return nil, fmt.Errorf("prompts 服务不可用:请挂载 seam-prompts")
	}
	key := req.Key
	if key == "" {
		key = in.plugin + "/" + req.Title
	}
	sec := prompts.Section{
		Key: key, Title: req.Title, Body: req.Body,
		Order: req.Order, Scope: prompts.ScopeSession,
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if prev, ok := in.sections[key]; ok {
		// pool 槽位重复 apply 同一份脚本:同 key 同内容幂等放行;
		// 内容不同说明脚本按槽位分叉,仍按重复注册报错。
		if prev.Key == sec.Key && prev.Title == sec.Title && prev.Body == sec.Body && prev.Order == sec.Order && prev.Scope == sec.Scope {
			return []byte("{}"), nil
		}
		return nil, fmt.Errorf("section key 已存在: %s", key)
	}
	dispose, err := engine.Section(sec)
	if err != nil {
		return nil, err
	}
	in.sections[key] = sec
	in.disposes = append(in.disposes, dispose)
	return []byte("{}"), nil
}

// Dispose 撤销本消费插件注册的全部 section(插件卸载时调用)。
func (in *instance) Dispose(ctx context.Context) error {
	in.mu.Lock()
	disposes := in.disposes
	in.disposes = nil
	in.sections = map[string]prompts.Section{}
	in.mu.Unlock()
	var first error
	for i := len(disposes) - 1; i >= 0; i-- {
		if err := disposes[i](ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}
