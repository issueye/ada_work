package app

// 插件启用/停用:等级模型的两层意图(见 docs/plugin-levels.md)。
//
//   - 全局层默认:Prefs.DisabledPlugins,插件列表页的唯一写入口
//     (PluginEnabled/SetPluginEnabled);
//   - 机器人层覆盖:Bot.PluginOverrides 三态(跟随/显式开/显式关),
//     BotPluginOverride/SetBotPluginOverride 读写。
//
// 两侧的机制不同,这里只维护「意图」,由各自宿主实现:
//   - 桌面插件:装载时跳过,或运行期 Unload(下一帧起不再画它的槽位),
//     只看全局层;
//   - 机器人插件:按机器人折算有效停用集(EffectiveDisabledPluginIDs)
//     注入**新起**的进程,已运行的进程不受影响(装配在进程启动时定死,
//     与其它进程级设置一致)。固定停用(数据一致性硬约束)在 supervisor
//     注入时与有效集取并集,机器人显式开覆盖不了它。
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

// PluginEnabled 报告全局层默认是否停用某个插件(不看机器人覆盖)。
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
	if !enabled {
		// 配置移除即回收 preamble 登记:桌面来源摘掉,agent 来源
		// 按机器人有效状态摘(显式开覆盖全局关的机器人保留)。
		// 已运行进程的装配不受影响(见文件头),但桌面注入面
		// 不再给已停用插件留段。
		a.RemoveUIPreambleContributions(id)
		for _, b := range a.Bots {
			if b != nil && !a.EffectivePluginEnabled(b, id) {
				a.RemoveBotPluginPreamble(b.ID, id)
			}
		}
	}
	return true, nil
}

// PluginOverride 是机器人对单个插件启停的三态覆盖。
type PluginOverride int

const (
	// OverrideFollow 跟随全局层默认(覆盖表里缺席)。
	OverrideFollow PluginOverride = iota
	// OverrideOn 显式开:覆盖全局停用。
	OverrideOn
	// OverrideOff 显式关:优先于全局启用。
	OverrideOff
)

// BotPluginOverride 查询机器人对某插件的三态覆盖;机器人不存在按跟随处理。
func (a *App) BotPluginOverride(botID int, pluginID string) PluginOverride {
	b := a.BotByID(botID)
	pluginID = strings.TrimSpace(pluginID)
	if b == nil || pluginID == "" {
		return OverrideFollow
	}
	on, ok := b.PluginOverrides[pluginID]
	if !ok {
		return OverrideFollow
	}
	if on {
		return OverrideOn
	}
	return OverrideOff
}

// SetBotPluginOverride 设置机器人的三态覆盖并落盘;返回是否有变化。
// OverrideFollow 删除覆盖记录(回到跟随全局)。写盘失败回滚内存,
// 与 SetPluginEnabled 同一先例。落盘走 SaveState:覆盖表在 Bot 上,
// 随 state.json 持久化(不是 Prefs 的配置文件)。
func (a *App) SetBotPluginOverride(botID int, pluginID string, override PluginOverride) (bool, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return false, fmt.Errorf("插件 id 不能为空")
	}
	b := a.BotByID(botID)
	if b == nil {
		return false, fmt.Errorf("机器人不存在")
	}
	if a.BotPluginOverride(botID, pluginID) == override {
		return false, nil
	}
	old := b.PluginOverrides
	next := make(map[string]bool, len(old)+1)
	for k, v := range old {
		next[k] = v
	}
	switch override {
	case OverrideFollow:
		delete(next, pluginID)
	case OverrideOn:
		next[pluginID] = true
	case OverrideOff:
		next[pluginID] = false
	default:
		return false, fmt.Errorf("未知的插件覆盖状态 %d", override)
	}
	if len(next) == 0 {
		next = nil
	}
	b.PluginOverrides = next
	if err := a.SaveState(); err != nil {
		b.PluginOverrides = old
		return true, err
	}
	if !a.EffectivePluginEnabled(b, pluginID) {
		// 该机器人有效停用(显式关,或回到跟随且全局关):回收它
		// 名下此插件的 agent 段登记,不残留注入。
		a.RemoveBotPluginPreamble(botID, pluginID)
	}
	return true, nil
}

// EffectivePluginEnabled 计算某机器人的插件有效启停:显式覆盖优先,
// 缺席跟随全局层默认。不含固定停用硬约束——那一层在 supervisor
// 注入时取并集,界面展示有效状态时要把这点算进去。
func (a *App) EffectivePluginEnabled(b *Bot, pluginID string) bool {
	pluginID = strings.TrimSpace(pluginID)
	if b != nil && pluginID != "" {
		if on, ok := b.PluginOverrides[pluginID]; ok {
			return on
		}
	}
	return a.PluginEnabled(pluginID)
}

// EffectiveDisabledPluginIDs 折算某机器人的有效停用集(排序):
// (全局停用 − 机器人显式开) ∪ 机器人显式关。supervisor 把它注入
// ADA_RPC_DISABLE_PLUGINS,并与固定停用取并集(硬约束不可覆盖)。
func (a *App) EffectiveDisabledPluginIDs(b *Bot) []string {
	set := map[string]bool{}
	for _, id := range a.Prefs.DisabledPlugins {
		set[id] = true
	}
	if b != nil {
		for id, on := range b.PluginOverrides {
			if on {
				delete(set, id)
			} else {
				set[id] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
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
