package bot

// 插件健康面(桌面侧取数):经现有 bot RPC 通道向当前机器人的 agent
// 进程发 plugin.health,折成 app 的展示形状。只读已运行实例,绝不
// 为看健康强行拉起进程——没在跑就明示空态(ErrNoRunningBotProcess)。

import (
	"context"
	"fmt"
	"time"

	"ada_chat/internal/app"
)

// pluginHealthTimeout 是健康拉取的上限:它是本地 stdio 往返,超时
// 说明对端卡住,明示失败比让列表页一直转圈好。
const pluginHealthTimeout = 5 * time.Second

// PluginHealth 实现 app.BotHealthEngine:找承载该机器人的运行中实例,
// 经它的 RPC 通道拉健康快照。同工作区多机器人共享一个 agent 进程,
// 健康是进程级的,任一成员问到的都是同一份。
func (s *Supervisor) PluginHealth(botID int) ([]app.PluginHealthInfo, error) {
	if s == nil {
		return nil, app.ErrNoRunningBotProcess
	}
	s.mu.Lock()
	var eng engine
	for _, r := range s.instances {
		if r == nil || r.rpc == nil || r.stopping.Load() {
			continue
		}
		if _, ok := r.bots[botID]; ok {
			eng = r.rpc
			break
		}
	}
	s.mu.Unlock()
	if eng == nil {
		return nil, app.ErrNoRunningBotProcess
	}
	ctx, cancel := context.WithTimeout(context.Background(), pluginHealthTimeout)
	defer cancel()
	rep, err := eng.PluginHealth(ctx)
	if err != nil {
		return nil, fmt.Errorf("拉取插件健康失败: %w", err)
	}
	out := make([]app.PluginHealthInfo, 0, len(rep.Plugins))
	for _, p := range rep.Plugins {
		out = append(out, app.PluginHealthInfo{
			ID: p.ID, State: p.State, Error: p.Error, Reloads: p.Reloads,
			Fibers: p.Fibers, Services: p.Services, Effects: p.Effects,
		})
	}
	return out, nil
}

var _ app.BotHealthEngine = (*Supervisor)(nil)
