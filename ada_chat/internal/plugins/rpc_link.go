package plugins

// rpc_link.go 是「RPC 连接」插件的宿主适配：把桌面上的当前机器人交给
// bot.Supervisor 启动一个带 -listen 或 -relay 的 ada rpc 进程，供移动端连接。
// 进程的生命周期、配置校验与日志解析在 bot/rpc_link.go；本文件只负责
// 从 UI 快照补当前机器人信息、把调用切回 UI 线程并做前后端类型桥接。

import (
	"errors"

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
type RPCLinkConfig struct {
	Mode   string `json:"mode"`
	Listen string `json:"listen,omitempty"`
	Relay  string `json:"relay,omitempty"`
	Room   string `json:"room,omitempty"`
	Token  string `json:"token,omitempty"`
}

// RPCLinkStartInput 是 host.rpclink.start 的入参：BotID 决定工作区与运行时环境。
type RPCLinkStartInput struct {
	BotID  int           `json:"botId"`
	Config RPCLinkConfig `json:"config"`
}

// RPCLinkInfo 返回给「RPC 连接」组件的完整状态。
//
// BotID/BotName/Workspace 是当前活动会话的机器人（下一次启动的候选），
// Target* 是当前或最近一次实际启动的服务对象；二者在切换会话后可能不同。
type RPCLinkInfo struct {
	Available bool          `json:"available"`
	State     string        `json:"state"`   // stopped / starting / running / error
	Running   bool          `json:"running"` // 进程仍在（含启动中）
	PID       int           `json:"pid,omitempty"`
	Config    RPCLinkConfig `json:"config"`

	BotID           int    `json:"botId,omitempty"`
	BotName         string `json:"botName,omitempty"`
	Workspace       string `json:"workspace,omitempty"`
	TargetBotID     int    `json:"targetBotId,omitempty"`
	TargetBotName   string `json:"targetBotName,omitempty"`
	TargetWorkspace string `json:"targetWorkspace,omitempty"`

	Address   string   `json:"address,omitempty"`
	Addresses []string `json:"addresses,omitempty"`
	Message   string   `json:"message,omitempty"`
	StartedAt string   `json:"startedAt,omitempty"`
}

// RPCLinkBackend 是桌面 RPC 连接的后端。bot.Supervisor 实现它，测试可注入替身。
type RPCLinkBackend interface {
	RPCLinkInfo() RPCLinkInfo
	RPCLinkStart(bot *app.Bot, cfg RPCLinkConfig) (RPCLinkInfo, error)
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

// decorateRPCLinkInfo 补上当前活动会话的候选机器人。后端自己的目标机器人
// 字段（Target*）保留不变，插件页据两者对比显示“服务对象”。
func (h *Host) decorateRPCLinkInfo(info RPCLinkInfo) RPCLinkInfo {
	if info.Config.Mode == "" {
		info.Config = DefaultRPCLinkConfig()
	}
	if b, ok := h.rpcLinkCurrentBot(); ok {
		info.BotID = b.ID
		info.BotName = b.Name
		info.Workspace = b.Resolved
		if info.Workspace == "" {
			info.Workspace = b.Workspace
		}
	}
	info.Available = h.rpcLink != nil
	if !info.Available {
		info.State = "stopped"
		info.Message = "RPC 连接后端未就绪"
	}
	return info
}

// rpcLinkGet 是 host.rpclink.get 的实现：读后端状态并补当前会话机器人。
func (h *Host) rpcLinkGet() RPCLinkInfo {
	if h == nil || h.rpcLink == nil {
		return RPCLinkInfo{State: "stopped", Config: DefaultRPCLinkConfig(), Message: "RPC 连接后端未就绪"}
	}
	return h.decorateRPCLinkInfo(h.rpcLink.RPCLinkInfo())
}

// rpcLinkStart 是 host.rpclink.start 的实现。取机器人和构造进程环境都必须在
// UI 线程上完成；Start 本身只拉起子进程，不等它加载完 preset，不会长时间卡 UI。
func (h *Host) rpcLinkStart(in RPCLinkStartInput) (RPCLinkInfo, error) {
	if h == nil || h.rpcLink == nil {
		return RPCLinkInfo{State: "stopped", Config: DefaultRPCLinkConfig()}, errors.New("RPC 连接后端未就绪")
	}
	if in.BotID <= 0 {
		return h.decorateRPCLinkInfo(h.rpcLink.RPCLinkInfo()), errors.New("先在左侧选择一个会话，确定要开放哪个机器人的工作区")
	}
	var (
		out RPCLinkInfo
		err error
	)
	if !h.onUI(func() {
		b := h.app.BotByID(in.BotID)
		if b == nil {
			err = errors.New("机器人不存在，可能已被删除")
			return
		}
		out, err = h.rpcLink.RPCLinkStart(b, in.Config)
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
