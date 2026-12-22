package app

// 插件启用/停用:插件列表页的唯一写入口。
//
// 两侧的机制不同,这里只维护「意图」(Prefs.DisabledPlugins),由各自宿主实现:
//   - 桌面插件:装载时跳过,或运行期 Unload(下一帧起不再画它的槽位);
//   - 机器人插件:折算成 ADA_RPC_DISABLE_PLUGINS 注入**新起**的进程,
//     已运行的进程不受影响(装配在进程启动时定死,与其它进程级设置一致)。
//
// 为什么不做「运行期热改机器人插件」:agent 的装配是依赖图的拓扑序,
// 中途摘掉一个 provider 会让依赖它的 fiber 进 pending;那需要整进程重建,
// 而重建就是「重启进程」——用户点一下开关就杀掉他正在跑的回合,不可接受。
// 所以这里如实标注「重启进程后生效」,由界面提醒。

import (
	"fmt"
	"sort"
	"strings"
)

// DisabledPluginSlot 是「停用某个桌面插件的一个槽位」的持久化记录。
type DisabledPluginSlot struct {
	PluginID string `json:"pluginId"`
	Slot     string `json:"slot"`
}

// PluginEnabled 报告某个插件是否被用户停用。
func (a *App) PluginEnabled(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return true
	}
	for _, v := range a.Prefs.DisabledPlugins {
		if v == id {
			return false
		}
	}
	return true
}

// DisabledPluginIDs 返回被停用的插件 id(排序副本,便于展示)。
func (a *App) DisabledPluginIDs() []string {
	out := append([]string(nil), a.Prefs.DisabledPlugins...)
	sort.Strings(out)
	return out
}

// SetPluginEnabled 启用或停用一个插件并落盘;返回是否有变化。
//
// 幂等:重复设置同一个值不写盘,调用方可以每帧调用。
func (a *App) SetPluginEnabled(id string, enabled bool) (bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, fmt.Errorf("插件 id 不能为空")
	}
	current := a.PluginEnabled(id)
	if current == enabled {
		return false, nil
	}
	// 插件列表的点击在 UI 线程执行，调用方随后就在同一帧读取启用状态并重载插件。
	// 这里不能走 a.apply：窗口的 Update 只是把闭包排到下一帧，旧实现会先按旧值写盘，
	// 宿主重载时也仍读到「用户停用」而跳过，下一帧界面便因既未装载也不在停用表而丢行。
	old := append([]string(nil), a.Prefs.DisabledPlugins...)
	kept := make([]string, 0, len(old)+1)
	for _, v := range old {
		if v != id {
			kept = append(kept, v)
		}
	}
	if !enabled {
		kept = append(kept, id)
	}
	sort.Strings(kept)
	a.Prefs.DisabledPlugins = kept
	if err := a.SavePrefs(); err != nil {
		a.Prefs.DisabledPlugins = old
		return true, err
	}
	return true, nil
}

// DisabledPluginsCSV 返回逗号分隔的停用列表,供 ADA_RPC_DISABLE_PLUGINS 使用。
//
// 空列表返回空串:宿主要按「空值不注入」处理,而不是注入一个空串
// (后者在 ada_go 侧会被当成「没有停用」,但多一个环境变量没有意义)。
func (a *App) DisabledPluginsCSV() string {
	list := a.DisabledPluginIDs()
	return strings.Join(list, ",")
}

// PluginSlotEnabled 报告某个桌面插件的某个槽位是否启用（未在停用表中即启用）。
// 它与 PluginEnabled 独立：插件仍装载、其他槽位照常工作。
func (a *App) PluginSlotEnabled(pluginID, slot string) bool {
	pluginID, slot = strings.TrimSpace(pluginID), strings.TrimSpace(slot)
	if pluginID == "" || slot == "" {
		return true
	}
	for _, v := range a.Prefs.DisabledPluginSlots {
		if v.PluginID == pluginID && v.Slot == slot {
			return false
		}
	}
	return true
}

// SetPluginSlotEnabled 启用或停用一个桌面插件的槽位并落盘；返回是否有变化。
// 写盘失败时回滚内存，行为与 SetPluginEnabled 一致。
func (a *App) SetPluginSlotEnabled(pluginID, slot string, enabled bool) (bool, error) {
	pluginID, slot = strings.TrimSpace(pluginID), strings.TrimSpace(slot)
	if pluginID == "" || slot == "" {
		return false, fmt.Errorf("插件 id 与槽位名不能为空")
	}
	current := a.PluginSlotEnabled(pluginID, slot)
	if current == enabled {
		return false, nil
	}
	old := append([]DisabledPluginSlot(nil), a.Prefs.DisabledPluginSlots...)
	kept := make([]DisabledPluginSlot, 0, len(old)+1)
	for _, v := range old {
		if v.PluginID != pluginID || v.Slot != slot {
			kept = append(kept, v)
		}
	}
	if !enabled {
		kept = append(kept, DisabledPluginSlot{PluginID: pluginID, Slot: slot})
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].PluginID != kept[j].PluginID {
			return kept[i].PluginID < kept[j].PluginID
		}
		return kept[i].Slot < kept[j].Slot
	})
	a.Prefs.DisabledPluginSlots = kept
	if err := a.SavePrefs(); err != nil {
		a.Prefs.DisabledPluginSlots = old
		return true, err
	}
	return true, nil
}
