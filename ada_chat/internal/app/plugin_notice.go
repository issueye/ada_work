package app

// 插件动态激活通知的桌面宿主识别(批 G3)。
//
// 机器人进程激活成功/待同意时,经桌面 bus.publish 通道发
// topic/plugin/activated 与 topic/plugin/consent-pending(正文
// JSON,契约见 ada_go/docs/plugin-authoring.md §5.2)。宿主在
// BusPublish 处理里识别这两个主题并回调注册的钩子,不依赖任何
// UI 插件订阅——没有面板订阅时桌面也要重扫/展示待同意。
//
// 事件只是通知不是门禁:门禁在机器人进程的 Activator 与
// consent 记录里。agent 自己也能往同一主题发消息,所以钩子
// 收到 activated 后装载面板前必须查 consent 记录
// (PluginConsentBlocked),不能只认通知。
//
// 只认 agent 身份的 BusPublish:UI 插件经 BusPublishPlugin 也能
// 发 topic/*,那条路径不触发宿主重扫,免得插件冒充激活通知。

import (
	"encoding/json"
	"log"
)

// 激活通知主题,与机器人进程 assemble 的常量同值(桌面不 import
// 装配实现,主题字符串就是契约)。
const (
	TopicPluginActivated      = "topic/plugin/activated"
	TopicPluginConsentPending = "topic/plugin/consent-pending"
)

// PluginNotice 是一条激活/待同意通知:BotID 是发布它的机器人
// (bus 身份绑定,不是正文自报),其余字段来自正文 JSON。
type PluginNotice struct {
	BotID       int
	Topic       string
	PluginID    string   `json:"pluginId"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	Dir         string   `json:"dir"`
	Scope       string   `json:"scope"`
	Status      string   `json:"status"`
	Generation  int      `json:"generation,omitempty"`
	Expansion   []string `json:"expansion,omitempty"`
	ConsentPath string   `json:"consentPath,omitempty"`
	SessionID   string   `json:"sessionId,omitempty"`
}

// SetPluginNoticeHook 注册激活通知钩子(界面层注册:重扫插件
// 目录、刷新列表与工具明细)。钩子在 UI 线程被调用(BusPublish
// 经 OnUI 投递),实现必须快速返回,重活自己异步做。
func (a *App) SetPluginNoticeHook(fn func(PluginNotice)) {
	if a == nil {
		return
	}
	a.onPluginNotice = fn
}

// notePluginNotice 在 BusPublish 成功投递后识别插件主题并回调
// 钩子。正文解析失败时仍回调(带 attrs 里的 plugin/status):
// 重扫与重读记录不依赖正文完整,宁可多刷一次也不能漏掉
// 待同意展示。
func (a *App) notePluginNotice(botID int, topic, text string, attrs map[string]string) {
	if topic != TopicPluginActivated && topic != TopicPluginConsentPending {
		return
	}
	notice := PluginNotice{BotID: botID, Topic: topic}
	if err := json.Unmarshal([]byte(text), &notice); err != nil {
		log.Printf("[plugin] 激活通知正文解析失败(topic=%s): %v", topic, err)
		notice.PluginID = attrs["plugin"]
		notice.Status = attrs["status"]
	}
	notice.BotID = botID
	notice.Topic = topic
	log.Printf("[plugin] 收到 %s: bot=%d plugin=%s status=%s scope=%s dir=%s",
		topic, botID, notice.PluginID, notice.Status, notice.Scope, notice.Dir)
	if a.onPluginNotice != nil {
		a.onPluginNotice(notice)
	}
}
