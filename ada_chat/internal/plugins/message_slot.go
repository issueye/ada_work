package plugins

// 消息级槽位（message.renderer）的宿主侧:按 key(消息 id)挂一份组件实例,
// 由宿主画在那条消息下面。
//
// 为什么要「一条消息一个实例」:同一个组件的两个实例共享状态时,后画的会把先画的
// 内容盖掉;这里按 key 各挂一份,props 是这条消息自己的数据(消息 id、角色、回顾结果),
// 组件在 setup 里直接读 props,不需要再向宿主查「当前是哪条消息」。
//
// ada_t 实例挂载在 JS 运行时上完成,是异步的:UI 线程只画已经就绪的树,首帧还没到时
// 留空(不画占位符),OnTree 到达后会请求重绘。滚出视口的实例闲置一段时间后自动卸载。
// ada_tsx 实例(批3)同步挂载:按 slot#key#插件#propsHash 用 mui.Custom 包裹
// ViewFuncProps,Custom key 变化即重建实例,props 变化自动重挂,滚出视口随
// retained 子树回收,不需要闲置缓存。

import (
	"encoding/json"
	"log"
	"time"

	"ada_chat/internal/lobe/feedback"
	mui "ada_chat/internal/mui"

	"github.com/issueye/ada_t"
)

// msgSlotIdle 是消息实例的闲置回收时长:消息滚出视口一段时间后卸载,
// 不为整段历史一直保留 JS 实例。
const msgSlotIdle = 10 * time.Second

// msgSlotEntry 是一条消息在某个槽位上的实例缓存。
type msgSlotEntry struct {
	ids      []adat.SlotView
	hash     string
	lastUsed time.Time
	pending  bool
}

// DrawMessage 在消息级槽位上为一条消息绘制插件实例。
//
// props 作为根组件属性传入;同一 key 的 props 变化(例如回顾结果刚刚回来)时,
// 旧实例先卸载再按新 props 重建。
func (h *Host) DrawMessage(c *mui.Context, slot, key string, props map[string]any) {
	if h == nil || h.adat == nil {
		return
	}
	hash := messagePropsHash(props)
	h.drawTSXMessageInstances(c, slot, key, hash, props)
	now := time.Now()
	cacheKey := slot + "#" + key

	h.msgMu.Lock()
	if h.msgSlots == nil {
		h.msgSlots = map[string]*msgSlotEntry{}
	}
	entry := h.msgSlots[cacheKey]
	switch {
	case entry == nil:
		entry = &msgSlotEntry{hash: hash, pending: true, lastUsed: now}
		h.msgSlots[cacheKey] = entry
		go h.mountMessageSlot(slot, key, cacheKey, props, nil, entry)
	case entry.hash != hash && !entry.pending:
		// props 变了:旧实例作废,按新 props 重建。
		old := entry.ids
		entry.ids, entry.hash, entry.pending, entry.lastUsed = nil, hash, true, now
		go h.mountMessageSlot(slot, key, cacheKey, props, old, entry)
	default:
		entry.lastUsed = now
	}
	ids := append([]adat.SlotView(nil), entry.ids...)
	h.msgMu.Unlock()

	h.drawMessageInstances(c, ids)
}

// drawTSXMessageInstances 画 ada_tsx 插件在消息级槽位的实例:
// 每条消息一份,props 作为根组件属性传入。
func (h *Host) drawTSXMessageInstances(c *mui.Context, slot, key, hash string, props map[string]any) {
	type inst struct {
		pluginID string
		draw     func()
	}
	h.tsxMu.Lock()
	var insts []inst
	for _, tp := range h.tsxPlugins {
		for _, s := range tp.slots {
			if s.view.Slot == slot {
				insts = append(insts, inst{tp.id, tp.app.ViewFuncProps(s.module, props)})
			}
		}
	}
	h.tsxMu.Unlock()
	for _, in := range insts {
		if h.app != nil && !h.app.PluginSlotEnabled(in.pluginID, slot) {
			continue
		}
		draw := in.draw
		mui.Custom(c, "tsxmsg:"+slot+"#"+key+"#"+in.pluginID+"#"+hash, func() { draw() })
	}
}

// mountMessageSlot 在 JS 运行时上挂载实例;old 非空时先卸载旧实例。
func (h *Host) mountMessageSlot(slot, key, cacheKey string, props map[string]any, old []adat.SlotView, entry *msgSlotEntry) {
	if len(old) > 0 {
		h.adat.UnmountSlotInstance(old)
	}
	ids, err := h.adat.MountSlotInstance(slot, key, props)

	h.msgMu.Lock()
	current := h.msgSlots[cacheKey] == entry
	if current {
		entry.ids, entry.pending = ids, false
	}
	h.msgMu.Unlock()

	if err != nil {
		log.Printf("[plugin] 消息级槽位 %s 挂载失败(%s): %v", slot, key, err)
		return
	}
	if !current {
		// 缓存已经被清掉(例如插件卸载):别留下没人画的实例。
		h.adat.UnmountSlotInstance(ids)
		return
	}
	if h.dispatch != nil {
		h.dispatch(func() {})
	}
}

// drawMessageInstances 画已经就绪的实例;树还没到的跳过,不画占位。
func (h *Host) drawMessageInstances(c *mui.Context, ids []adat.SlotView) {
	for _, v := range ids {
		if h.app != nil && !h.app.PluginSlotEnabled(v.Plugin, v.Slot) {
			continue
		}
		if h.embed.Tree(v.ID) == nil {
			continue
		}
		mui.Custom(c, "embed:"+v.ID, func() { h.embed.View(v.ID) })
		for _, msg := range h.embed.DrainToasts(v.ID) {
			feedback.ShowToast(c, feedback.ToastProps{Title: msg, Type: feedback.ToastInfo})
		}
	}
}

// SweepMessageSlots 回收闲置的消息实例;宿主每帧调用一次(缓存规模 = 可见消息数)。
func (h *Host) SweepMessageSlots() {
	if h == nil || h.adat == nil {
		return
	}
	now := time.Now()
	var stale [][]adat.SlotView
	h.msgMu.Lock()
	for key, e := range h.msgSlots {
		if e.pending || now.Sub(e.lastUsed) < msgSlotIdle {
			continue
		}
		if len(e.ids) > 0 {
			stale = append(stale, e.ids)
		}
		delete(h.msgSlots, key)
	}
	h.msgMu.Unlock()
	for _, ids := range stale {
		// 卸载要等 JS 运行时,放到后台做:UI 线程不能在这里被 JS loop 挂住。
		go h.adat.UnmountSlotInstance(ids)
	}
}

// forgetPluginMessageSlots 丢掉属于该插件的消息实例缓存。
//
// 实例本身由运行时按 owner 回收;这里清缓存是为了让重新启用后的第一帧重新挂载:
// props 没变时,残留的缓存会被当成「已经挂着」而永远不再画。
func (h *Host) forgetPluginMessageSlots(id string) {
	if h == nil || id == "" {
		return
	}
	h.msgMu.Lock()
	for key, e := range h.msgSlots {
		for _, v := range e.ids {
			if v.Plugin == id {
				delete(h.msgSlots, key)
				break
			}
		}
	}
	h.msgMu.Unlock()
}

// messagePropsHash 用 JSON 表示 props:字段顺序稳定,可直接当「内容是否变化」的键。
func messagePropsHash(props map[string]any) string {
	body, err := json.Marshal(props)
	if err != nil {
		return ""
	}
	return string(body)
}
