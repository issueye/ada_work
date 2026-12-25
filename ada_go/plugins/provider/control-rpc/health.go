package controlrpc

// 插件健康面:plugin.health 方法的拦截与 Inspect 快照聚合。
//
// 为什么在协议适配层拦截而不是交给 control.Invoker:健康数据是装配
// 快照(内核 Inspect),控制层实现(agent-control / TS)手里没有它;
// 与 hello 同理,能力/快照类方法由宿主入口汇总、适配层上线。数据源
// 经 BindHealth 注入:宿主入口把 app.Inspect() 折成本包的镜像类型
// 再聚合——本包是插件,只许依赖 kernel/contract,拿不到 *kernel.App,
// 镜像类型就是这条边界的形状(字段与 kernel 的 FiberInfo/ServiceInfo/
// EffectInfo 对齐,Error/Reloads 是健康面补的最小计数)。

import (
	"encoding/json"
	"sort"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// HealthSource 返回当前插件健康快照。宿主入口注入;未注入时
// plugin.health 明示未实现,不编造空清单冒充「全健康」。
type HealthSource func() (control.PluginHealthReply, error)

// SnapshotFiber 是 Inspect 里一个插件实例的镜像。
type SnapshotFiber struct {
	ID      string
	Plugin  string
	State   string // pending/loading/active/failed/unloading/disposed
	Error   string // 最近一次装配/重载失败;从未失败为空
	Reloads int    // 累计重载次数(首次装配不算)
}

// SnapshotService 是 Inspect 里一个已注册服务的镜像。
type SnapshotService struct {
	Name     string
	Provider string // 提供者插件 id;无归属为空
}

// SnapshotEffect 是 Inspect 里一个副作用登记的镜像(只数个数)。
type SnapshotEffect struct {
	Plugin string
}

// HealthSnapshot 是 Inspect 快照的镜像入参,见包头注释。
type HealthSnapshot struct {
	Fibers   []SnapshotFiber
	Services []SnapshotService
	Effects  []SnapshotEffect
}

// stateRank 是聚合时「最差状态」的排序:失败最差,其次等依赖。
func stateRank(state string) int {
	switch state {
	case "failed":
		return 5
	case "pending":
		return 4
	case "loading":
		return 3
	case "unloading":
		return 2
	case "disposed":
		return 1
	default: // active 与未知词表按最好处理,不掩盖已知坏状态
		return 0
	}
}

// HealthFromSnapshot 把 Inspect 镜像聚合成每插件一行:同名多实例取
// 最差状态、重载求和、最近错误取第一个非空;服务按提供者归属,
// 副作用只计数。结果按插件 id 升序,Plugins 恒非 nil。
func HealthFromSnapshot(snap HealthSnapshot) control.PluginHealthReply {
	byID := map[string]*control.PluginHealth{}
	get := func(id string) *control.PluginHealth {
		h, ok := byID[id]
		if !ok {
			h = &control.PluginHealth{ID: id, State: "active"}
			byID[id] = h
		}
		return h
	}
	for _, f := range snap.Fibers {
		h := get(f.Plugin)
		h.Fibers++
		h.Reloads += f.Reloads
		if stateRank(f.State) > stateRank(h.State) || h.Fibers == 1 {
			h.State = f.State
		}
		if h.Error == "" {
			h.Error = f.Error
		}
	}
	for _, s := range snap.Services {
		if s.Provider != "" {
			h := get(s.Provider)
			h.Services = append(h.Services, s.Name)
		}
	}
	for _, e := range snap.Effects {
		get(e.Plugin).Effects++
	}
	out := control.PluginHealthReply{Plugins: make([]control.PluginHealth, 0, len(byID))}
	for _, h := range byID {
		sort.Strings(h.Services)
		out.Plugins = append(out.Plugins, *h)
	}
	sort.Slice(out.Plugins, func(i, j int) bool { return out.Plugins[i].ID < out.Plugins[j].ID })
	return out
}

// BindHealth 注入健康数据源(宿主入口在 Serve 前调用)。重复绑定以
// 最后一次为准;传 nil 解除绑定,plugin.health 回到未实现明示。
func (s *Server) BindHealth(src HealthSource) {
	s.healthMu.Lock()
	s.health = src
	s.healthMu.Unlock()
}

func (s *Server) healthSource() HealthSource {
	s.healthMu.RLock()
	defer s.healthMu.RUnlock()
	return s.health
}

// handleHealth 回答 plugin.health;params 只认可选 botId(网关路由用,
// 直连忽略),形状非法明示报错而不是当空参吞掉。
func (s *Server) handleHealth(params json.RawMessage) (json.RawMessage, error) {
	if len(params) > 0 && string(params) != "null" {
		var req control.PluginHealthRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, seamerr.New(seamerr.ErrInvalid, "control-rpc", "plugin.health 参数非法: "+err.Error(), false)
		}
	}
	src := s.healthSource()
	if src == nil {
		return nil, seamerr.Unimplemented("control-rpc", "plugin.health 没有健康数据源(宿主入口未注入 Inspect)")
	}
	rep, err := src()
	if err != nil {
		return nil, err
	}
	if rep.Plugins == nil {
		rep.Plugins = []control.PluginHealth{}
	}
	return json.Marshal(rep)
}
