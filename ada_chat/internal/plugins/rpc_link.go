package plugins

// rpc_link.go 是「RPC 连接」插件的宿主适配：把桌面上的机器人列表交给
// bot.Supervisor 启动带 -listen 或 -relay 的 ada rpc 进程，供移动端连接。
// 进程的生命周期、配置校验与日志解析在 bot/rpc_link.go；本文件只负责
// 从 UI 快照补当前机器人列表、把调用切回 UI 线程并做前后端类型桥接。

import (
	"errors"
	"fmt"

	"ada_chat/internal/app"
)

const (
	// RPCLinkModeLAN 表示由 ada rpc 监听 TCP，供同一局域网里的手机直连。
	RPCLinkModeLAN = "lan"
	// RPCLinkModeRelay 表示电脑端主动连中继并按房间配对。
	RPCLinkModeRelay = "relay"
)

// DefaultRPCLinkConfig 是首次打开 RPC 连接插件时的表单默认值。
func DefaultRPCLinkConfig() RPCLinkConfig {
	return RPCLinkConfig{Mode: RPCLinkModeLAN, Listen: "0.0.0.0:17890"}
}

// RPCLinkConfig 是「RPC 连接」的持久化配置。Token 是手机连接和注册中继
// 共用的访问令牌，只保存在本机配置目录的 rpc-link.json（0600）里。
// BotIDs 记录上一次多选启动的机器人，下次打开页面回填勾选。
type RPCLinkConfig struct {
	Mode   string `json:"mode"`
	Listen string `json:"listen,omitempty"`
	Relay  string `json:"relay,omitempty"`
	Room   string `json:"room,omitempty"`
	Token  string `json:"token,omitempty"`
	BotIDs []int  `json:"botIds,omitempty"`
}

// RPCLinkStartInput 是 host.rpclink.start 的入参：BotIDs 是多选的已有机器人。
type RPCLinkStartInput struct {
	BotIDs []int         `json:"botIds"`
	Config RPCLinkConfig `json:"config"`
}

// RPCLinkTargetInfo 是一个已选机器人对应的 RPC 连接。局域网多选时端口从
// Listen 的基础端口起依次 +1；中继多选时第一个用原房间，其余用 "房间-id"。
type RPCLinkTargetInfo struct {
	BotID     int    `json:"botId"`
	BotName   string `json:"botName"`
	Workspace string `json:"workspace,omitempty"`

	State   string `json:"state"` // stopped / starting / running / error
	Running bool   `json:"running"`
	PID     int    `json:"pid,omitempty"`

	Address   string   `json:"address,omitempty"`
	Addresses []string `json:"addresses,omitempty"`
	Relay     string   `json:"relay,omitempty"`
	Room      string   `json:"room,omitempty"`
	Message   string   `json:"message,omitempty"`
}

// RPCLinkInfo 返回给「RPC 连接」组件的完整状态。
//
// Bots 是桌面已有的机器人清单（供多选）；BotID/BotName/Workspace 是当前
// 活动会话的机器人（默认勾选候选）；Targets 是本轮启动后的逐机器人状态。
type RPCLinkInfo struct {
	Available bool                `json:"available"`
	State     string              `json:"state"`
	Running   bool                `json:"running"`
	Config    RPCLinkConfig       `json:"config"`
	Bots      []BotInfo           `json:"bots"`
	Targets   []RPCLinkTargetInfo `json:"targets"`

	BotID     int    `json:"botId,omitempty"`
	BotName   string `json:"botName,omitempty"`
	Workspace string `json:"workspace,omitempty"`

	Message   string `json:"message,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
}

// RPCLinkBackend 是桌面 RPC 连接的后端。bot.Supervisor 实现它，测试可注入替身。
type RPCLinkBackend interface {
	RPCLinkInfo() RPCLinkInfo
	RPCLinkStart(bots []*app.Bot, cfg RPCLinkConfig) (RPCLinkInfo, error)
	RPCLinkStop() (RPCLinkInfo, error)
	RPCLinkClose()
}

// SetRPCLinkBackend 注入后端；桌面入口在插件宿主创建后、Start 前调用。
func (h *Host) SetRPCLinkBackend(b RPCLinkBackend) {
	if h == nil {
		return
	}
	h.rpcLink = b
}

// rpcLinkCurrentBot 从 UI 快照取当前会话所属的机器人。只读快照，不跨线程访问 App。
func (h *Host) rpcLinkCurrentBot() (BotInfo, bool) {
	s := h.snapshot()
	for _, se := range s.Sessions {
		if se.ID != s.ActiveID {
			continue
		}
		for _, b := range s.Bots {
			if b.ID == se.BotID {
				return b, true
			}
		}
	}
	return BotInfo{}, false
}

// decorateRPCLinkInfo 补上桌面机器人清单与当前活动会话的候选机器人。后端
// 自己的目标列表（Targets）保留不变，插件页据此展示逐机器人连接状态。
func (h *Host) decorateRPCLinkInfo(info RPCLinkInfo) RPCLinkInfo {
	if info.Config.Mode == "" {
		info.Config = DefaultRPCLinkConfig()
	}
	if h != nil {
		s := h.snapshot()
		info.Bots = append([]BotInfo(nil), s.Bots...)
	}
	if h != nil {
		if b, ok := h.rpcLinkCurrentBot(); ok {
			info.BotID = b.ID
			info.BotName = b.Name
			info.Workspace = b.Resolved
			if info.Workspace == "" {
				info.Workspace = b.Workspace
			}
		}
	}
	info.Available = h != nil && h.rpcLink != nil
	if !info.Available {
		info.State = "stopped"
		info.Message = "RPC 连接后端未就绪"
	}
	return info
}

// rpcLinkGet 是 host.rpclink.get 的实现：读后端状态并补当前会话机器人。
func (h *Host) rpcLinkGet() RPCLinkInfo {
	if h == nil {
		return RPCLinkInfo{State: "stopped", Config: DefaultRPCLinkConfig(), Message: "RPC 连接后端未就绪"}
	}
	info := RPCLinkInfo{State: "stopped", Config: DefaultRPCLinkConfig()}
	if h.rpcLink != nil {
		info = h.rpcLink.RPCLinkInfo()
	}
	info = h.decorateRPCLinkInfo(info)
	return info
}

// rpcLinkStart 是 host.rpclink.start 的实现。取机器人和构造进程环境都必须在
// UI 线程上完成；Start 本身只拉起子进程，不等它加载完 preset，不会长时间卡 UI。
func (h *Host) rpcLinkStart(in RPCLinkStartInput) (RPCLinkInfo, error) {
	if h == nil || h.rpcLink == nil {
		return RPCLinkInfo{State: "stopped", Config: DefaultRPCLinkConfig()}, errors.New("RPC 连接后端未就绪")
	}
	if len(in.BotIDs) == 0 {
		return h.decorateRPCLinkInfo(h.rpcLink.RPCLinkInfo()), errors.New("至少选择一个已有的机器人")
	}
	var (
		out RPCLinkInfo
		err error
	)
	if !h.onUI(func() {
		seen := make(map[int]bool, len(in.BotIDs))
		bots := make([]*app.Bot, 0, len(in.BotIDs))
		for _, id := range in.BotIDs {
			if id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			b := h.app.BotByID(id)
			if b == nil {
				err = fmt.Errorf("机器人 %d 不存在，可能已被删除", id)
				return
			}
			bots = append(bots, b)
		}
		if len(bots) == 0 {
			err = errors.New("没有选择有效的机器人")
			return
		}
		out, err = h.rpcLink.RPCLinkStart(bots, in.Config)
	}) {
		return h.decorateRPCLinkInfo(h.rpcLink.RPCLinkInfo()), errors.New("宿主界面线程繁忙，稍后再试")
	}
	out = h.decorateRPCLinkInfo(out)
	return out, err
}

// rpcLinkStop 是 host.rpclink.stop 的实现；停止保留已保存的配置。
func (h *Host) rpcLinkStop() (RPCLinkInfo, error) {
	if h == nil || h.rpcLink == nil {
		return RPCLinkInfo{State: "stopped", Config: DefaultRPCLinkConfig()}, errors.New("RPC 连接后端未就绪")
	}
	out, err := h.rpcLink.RPCLinkStop()
	return h.decorateRPCLinkInfo(out), err
}
