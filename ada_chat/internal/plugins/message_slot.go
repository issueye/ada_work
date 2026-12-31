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

import (
	"sort"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// messageRendererMaxHeight 是单插件 message.renderer 的高度预算:
// 每条消息下方只该是一行级批注(回顾行约 28px),大卡会把对话流
// 撑爆;超高部分裁剪,作者应在 check 期按此预算设计(见作者文档)。
const messageRendererMaxHeight = 160

type messageInst struct {
	pluginID  string
	component string
	order     int
	draw      func()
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
				insts = append(insts, messageInst{pluginID: tp.id, component: s.view.Component, order: s.view.Order, draw: tp.app.ViewFuncProps(s.module, props)})
			}
		}
	}
	h.tsxMu.Unlock()
	// 稳定顺序:map 迭代随机会让多 renderer 插件逐帧互换位置
	// (行复用串状态);按 order+插件 id+组件名定序,与常驻槽位同口径。
	sortMessageInsts(insts)
	out := insts[:0]
	for _, in := range insts {
		if h.app != nil && !h.app.PluginSlotEnabled(in.pluginID, slot) {
			continue
		}
		out = append(out, in)
	}
	return out
}

// sortMessageInsts 按 order+插件 id+组件名稳定排序。
func sortMessageInsts(insts []messageInst) {
	sort.Slice(insts, func(i, j int) bool {
		if insts[i].order != insts[j].order {
			return insts[i].order < insts[j].order
		}
		if insts[i].pluginID != insts[j].pluginID {
			return insts[i].pluginID < insts[j].pluginID
		}
		return insts[i].component < insts[j].component
	})
}

// DrawMessageRetained 把消息级插件实例直接挂进 retained 子树
// (批 E 第五轮):只在行构建期调用,槽位成员/props 变化靠宿主
// 行 DynamicOn 键(SlotViewIDs+消息 id+props 投影)重建本段。
func (h *Host) DrawMessageRetained(slot, key string, props map[string]any) {
	_ = key
	for _, in := range h.messageInsts(slot, props) {
		draw := in.draw
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0),
			s.MaxHeight(messageRendererMaxHeight), s.Overflow(s.Clip)).Children(func() {
			draw()
		})
	}
}

// MessageRendererOnlyReviewRow 报告 message.renderer 槽位是否
// 只有内置 review-row(批5 空 review 不挂载):review-row 在
// 无回顾结果或机器人轮次整块不渲染,宿主可跳过逐行挂载;
// 有第三方 renderer 时恒挂载(其渲染条件宿主不知道)。
func (h *Host) MessageRendererOnlyReviewRow() bool {
	if h == nil {
		return false
	}
	h.tsxMu.Lock()
	defer h.tsxMu.Unlock()
	found := false
	for _, tp := range h.tsxPlugins {
		for _, s := range tp.slots {
			if s.view.Slot != "message.renderer" {
				continue
			}
			if tp.id != "review-row" {
				return false
			}
			found = true
		}
	}
	return found
}
