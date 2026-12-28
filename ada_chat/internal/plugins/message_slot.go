package plugins

// 消息级槽位（message.renderer）的宿主侧:按 key(消息 id)挂一份组件实例,
// 由宿主画在那条消息下面。
//
// 为什么要「一条消息一个实例」:同一个组件的两个实例共享状态时,后画的会把先画的
// 内容盖掉;这里按 key 各挂一份,props 是这条消息自己的数据(消息 id、角色、回顾结果),
// 组件在 setup 里直接读 props,不需要再向宿主查「当前是哪条消息」。
//
// ada_tsx 实例同步挂载:retained 行构建期直接调 ViewFuncProps,
// props 变化靠宿主行 DynamicOn 键重建本段,滚出视口随 retained
// 子树回收,不需要闲置缓存(批4 删旧 ada_t 异步实例缓存)。


type messageInst struct {
	pluginID string
	draw     func()
}

func (h *Host) messageInsts(slot string, props map[string]any) []messageInst {
	if h == nil {
		return nil
	}
	h.tsxMu.Lock()
	var insts []messageInst
	for _, tp := range h.tsxPlugins {
		for _, s := range tp.slots {
			if s.view.Slot == slot {
				insts = append(insts, messageInst{tp.id, tp.app.ViewFuncProps(s.module, props)})
			}
		}
	}
	h.tsxMu.Unlock()
	out := insts[:0]
	for _, in := range insts {
		if h.app != nil && !h.app.PluginSlotEnabled(in.pluginID, slot) {
			continue
		}
		out = append(out, in)
	}
	return out
}

// DrawMessageRetained 把消息级插件实例直接挂进 retained 子树
// (批 E 第五轮):只在行构建期调用,槽位成员/props 变化靠宿主
// 行 DynamicOn 键(SlotViewIDs+消息 id+props 投影)重建本段。
func (h *Host) DrawMessageRetained(slot, key string, props map[string]any) {
	_ = key
	for _, in := range h.messageInsts(slot, props) {
		in.draw()
	}
}

