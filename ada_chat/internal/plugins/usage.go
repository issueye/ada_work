package plugins

// 内置用量插件:输入框下方的「缓存命中率 / 上下文占比」以及点击后弹出的
// 明细面板都由 ada_t 的 UI 插件渲染,宿主只提供 host.usage.get 数据。
//
// 为什么做成插件:用量行的排版、进度条和弹层内容会随产品变化,放进插件
// 后宿主只保留「上下文上限优先用设置」这一条数据规则;插件按槽位贡献视图,
// 与任务面板(chat-todo)走同一条编译、能力白名单与事件通道。

import (
	_ "embed"
	"fmt"

	"github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
)

// SlotComposerStats 是输入框下方用量行的槽位(宿主自定义槽位)。
const SlotComposerStats = "composer.stats"

// UsageInfo 是最近一轮用量的只读快照。百分比与 token 缩写由插件计算,
// 宿主不把展示格式带进数据层。
type UsageInfo struct {
	Active        bool   `json:"active"`
	SessionID     int    `json:"sessionId"`
	InputTokens   int    `json:"inputTokens"`
	OutputTokens  int    `json:"outputTokens"`
	CacheRead     int    `json:"cacheRead"`
	ContextUsed   int    `json:"contextUsed"`
	ContextWindow int    `json:"contextWindow"`
	Model         string `json:"model"`
}

//go:embed UsageCard.aui
var usageAUI string

const usagePluginID = "chat-usage"

// loadBuiltinUsage 编译并装载内置用量插件;源码随二进制嵌入,属构建期资源。
func (h *Host) loadBuiltinUsage() error {
	pkg, err := adat.CompileSource("UsageCard.aui", usageAUI)
	if err != nil {
		return fmt.Errorf("编译用量组件: %w", err)
	}
	m := &plugin.Manifest{
		ID: usagePluginID, Name: "用量", Version: "0.1.0", Kind: "ui",
		Caps: []string{"ui"},
		UI: &ada_plugin.Spec{
			APIVersion: ada_plugin.APIVersion, Dir: ".", Entry: "UsageCard",
			Components:   []string{"UsageCard"},
			Slots:        []ada_plugin.Slot{{Slot: SlotComposerStats, Component: "UsageCard", Order: 10}},
			Capabilities: []string{"host.usage.get"},
		},
	}
	if err := h.checkCapabilities(m); err != nil {
		return err
	}
	if _, err := h.adat.LoadBuiltinPlugin(pkg, m); err != nil {
		return fmt.Errorf("装载用量插件: %w", err)
	}
	return nil
}

// usageInfoOf 把会话最近一轮用量转成插件可见的快照。
//
// 上下文上限优先用供应商设置里的值:agent 没拿到模型元数据时会报保守的
// 8192,否则 1M 上下文的模型会被算成 100%。
func usageInfoOf(a *app.App, s *app.Session) UsageInfo {
	if s == nil || s.Usage == nil {
		return UsageInfo{}
	}
	u := *s.Usage
	window := u.ContextWindow
	if w := a.ContextWindowFor(u.Model); w > 0 {
		window = w
	}
	return UsageInfo{
		Active: true, SessionID: s.ID,
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CacheRead: u.CacheRead, ContextUsed: u.ContextUsed,
		ContextWindow: window, Model: u.Model,
	}
}

// usageKeyOf 是变化检测键:同一会话的新一轮用量或设置里的上下文上限变化
// 都算一次更新。effective window 来自设置,所以键要一起算进去。
func usageKeyOf(a *app.App, s *app.Session) string {
	if s == nil || s.Usage == nil {
		return ""
	}
	info := usageInfoOf(a, s)
	return fmt.Sprintf("%d|%d|%d|%d|%d|%d|%d|%s", info.SessionID, s.Usage.At.UnixNano(),
		info.InputTokens, info.OutputTokens, info.CacheRead, info.ContextUsed,
		info.ContextWindow, info.Model)
}
