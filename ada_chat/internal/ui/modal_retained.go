package ui

// 弹窗壳真保留式宿主桥(批 E 第三轮):全局 Modal/ModalTall
// 从 旧对账描述迁到原生 ui.Dialog(rkit.Modal)。每个弹窗一座
// 桥常驻挂载(真面板走原生 layer),
// 宿主帧只做三件事:折算壳快照推送、把宿主 *bool 开合同步进
// open 信号、刷新回调与正文构建函数。用户 Esc/遮罩/取消/关闭
// 键把信号置 false,Watch 收 onClose 写回宿主字段;确认键回调
// onConfirm,关不关由宿主决定(校验失败保持打开)。正文在每次
// 打开时构建一次,开着时的数据变化经快照绑定更新。
//
// 全局互斥(UI v2 批3 S1-3):宿主 *bool 是「想开」,真正
// 打开要过 hostui.ModalCoordinator——全窗单开,后来者排队
// 不丢(审批异步置位、插件 AskForm 都进同一队列),当前
// 关闭后依次放行,深度≤1 由机制保证。破坏性确认(删除/
// 移除/放弃更改)与审批是高优先级:排队插到普通弹窗之前,
// 但不抢占已打开的弹窗。

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// modalSpec 是弹窗壳的静态描述(每帧折算,变化经快照下发)。
type modalSpec struct {
	Title      string
	Width      float32
	Tall       bool    // 高度上限窗体 80%(UED 批4 自适应,内容少收缩)
	Height     float32 // 高度上限(任务弹窗 760;窄窗全屏定高);Tall 时忽略
	Bare       bool    // 无壳标题行/内边距,正文自带头(任务弹窗)
	Fullscreen bool    // 窄窗全屏化:圆角 0 贴边(任务弹窗)
	NoFooter   bool
	OkText     string
	CancelText string
	// Body/Detail/Hint/Err 是小确认弹窗正文槽位。
	Body, Detail, Hint, Err string
	// CloseLabel 覆盖标题行关闭键名(审批:拒绝并关闭)。
	CloseLabel string
}

type modalBridge struct {
	*rkit.Bridge[rkit.ModalSnapshot]
	open      *ui.Signal[bool]
	syncing   bool // 宿主同步开合中,Watch 不当用户关闭处理
	hostCtx   *hostui.Context
	content   func()
	onConfirm func()
	onClose   func()
	// granted/queued 是协调器状态:granted=已放行正在显示,
	// queued=已申请排队中(宿主 *bool 仍为 true,不丢)。
	granted bool
	queued  bool
}

// modalCoord 返回本窗弹窗协调器(懒建;插件弹窗经
// SetPlugins 的门适配器共用同一实例)。
func (u *UI) modalCoord() *hostui.ModalCoordinator {
	if u.modalCoordinator == nil {
		u.modalCoordinator = &hostui.ModalCoordinator{}
	}
	return u.modalCoordinator
}

// syncOpen 把协调器放行结果同步进 open 信号(syncing 守卫
// 防 Watch 把程序开合当用户关闭)。
func (br *modalBridge) syncOpen(v bool) {
	if br.open.Peek() != v {
		br.syncing = true
		br.open.Set(v)
		br.syncing = false
	}
}

func (u *UI) modalBridge(key string) *modalBridge {
	if u.modalBridges == nil {
		u.modalBridges = map[string]*modalBridge{}
	}
	br, ok := u.modalBridges[key]
	if !ok {
		br = &modalBridge{
			Bridge: rkit.NewBridge[rkit.ModalSnapshot](),
			open:   ui.NewSignal(false),
		}
		u.modalBridges[key] = br
	}
	return br
}

// modalPush 在宿主帧里推送一个保留式弹窗壳。调用点每帧都
// 要调用(开合由 open 指针决定);
// 数据缺失要关弹窗时先把 *open 置 false 再调用,不要 early
// return 跳过。content 是 retained 正文构建函数(打开时跑
// 一次);onClose 在用户关闭(Esc/遮罩/取消/关闭键)时调用,
// 负责写回 *open=false 与清理;onConfirm 为确认键回调。
// *open=true 只是申请:协调器放行才真正打开,排队期间壳
// 快照照常刷新,轮到时正文按最新快照构建。
func (u *UI) modalPush(c *hostui.Context, key string, open *bool,
	spec modalSpec, content func(), onConfirm, onClose func()) {
	br := u.modalBridge(key)
	br.hostCtx = c
	br.content, br.onConfirm, br.onClose = content, onConfirm, onClose
	_, winH := c.Size()
	snap := &rkit.ModalSnapshot{
		Title: spec.Title, Width: spec.Width, NoFooter: spec.NoFooter,
		Height: spec.Height, Bare: spec.Bare, Fullscreen: spec.Fullscreen,
		OkText: spec.OkText, CancelText: spec.CancelText,
		Danger: rkit.DestructiveLabel(spec.OkText),
		Body:   spec.Body, Detail: spec.Detail, Hint: spec.Hint, Err: spec.Err,
		CloseLabel: spec.CloseLabel,
		BackLabel:  u.modalReturnLabelFor(key),
	}
	// 审批排队提示:审批在协调器里排队(当前弹窗占着)时,
	// 在当前弹窗顶部明示有审批待处理+剩余倒计时,不让用户
	// 没看见就被超时拒绝。审批弹窗自己不挂横幅。
	if key != "approval" {
		snap.Banner = u.approvalQueueBanner()
	}
	if spec.Tall {
		snap.Height = winH * 0.8
	}
	br.Push(snap, theme.TokensOf(c.Beta()))
	coord := u.modalCoord()
	if *open {
		if !br.granted && !br.queued {
			// 破坏性确认与审批高优先级排队;普通弹窗 FIFO
			// 且有防饿死老化(见 hostui.ModalCoordinator)。
			prio := hostui.ModalNormal
			if snap.Danger || key == "approval" {
				prio = hostui.ModalHigh
			}
			br.queued = true
			coord.Request(key, prio, func() {
				br.queued = false
				br.granted = true
				br.syncOpen(true)
				u.invalidateHost()
			})
		}
		return
	}
	// 宿主关闭:已放行则释放槽位放行队首,排队中则撤申请。
	br.syncOpen(false)
	if br.granted {
		br.granted = false
		coord.Release(key)
	} else if br.queued {
		br.queued = false
		coord.Cancel(key)
	}
}

// pluginModalGate 是插件弹窗进协调器的门适配器(ada_tsx
// ModalGateFunc 形状):每次申请一个唯一 id,优先级由插件
// 宿主按插件定(提问表单高一档)。cancel 撤排队申请,
// release 关后放行队首;两者重复调用无副作用。
func (u *UI) pluginModalGate(priority int, grant func()) (cancel, release func()) {
	u.pluginModalSeq++
	id := "plugin-modal-" + strconv.Itoa(u.pluginModalSeq)
	coord := u.modalCoord()
	if !coord.Request(id, hostui.ModalPriority(priority), grant) && u.hostCtx != nil {
		// 排队中的插件弹窗给明示,不让用户以为点了没反应;
		// 当前弹窗关闭后自动打开。
		hostui.ShowToast(u.hostCtx, hostui.ToastProps{
			Title: "插件弹窗排队中", Description: "当前弹窗关闭后自动打开。",
			Type: hostui.ToastInfo,
		})
	}
	return func() { coord.Cancel(id) },
		func() { coord.Release(id) }
}

// modalMount 挂一个弹窗壳(retained 常驻,真面板走原生 layer);
// 正文/回调由帧内 modalPush 刷新,打开时构建一次。
func (u *UI) modalMount(key string) {
	br := u.modalBridge(key)
	br.Builds++
	ui.Watch(func() bool { return br.open.Get() }, func(v, prev bool) {
		if prev && !v && !br.syncing {
			if br.onClose != nil {
				br.onClose()
			}
			// 互切返回:用户关掉目标层(Esc/遮罩/关闭/返回
			// 键同一路)后重开源弹窗;无返回层普通关闭。
			// 程序化关闭走 syncing 不进这里,不误返回。
			if u.popModalReturn(key) {
				u.invalidateHost()
			}
			// 用户关闭立即释放协调器槽位,队首弹窗随即打开
			// (不等下一帧 modalPush;宿主 *bool 已由 onClose
			// 写回 false,下一帧推送不会重复释放)。
			if br.granted {
				br.granted = false
				u.modalCoord().Release(key)
			}
		}
	})
	rkit.Modal(br.Tk, br.open, func() *rkit.ModalSnapshot {
		return br.Snap.Get()
	}, func() {
		if br.content != nil {
			br.content()
		}
	}, func() {
		if br.onConfirm != nil {
			br.onConfirm()
		}
	}, func() {
		// 返回键与 Esc/关闭同路:关本层,Watch 按返回栈
		// 重开源弹窗,不另写一套关闭逻辑。
		br.open.Set(false)
	})
}

// modalSnapText 是小弹窗正文的绑定文本:读壳快照槽位,弹窗开着
// 时宿主改值直接更新。pick 取槽位,空串时整行不画(Show)。
func (u *UI) modalSnapText(key string, pick func(*rkit.ModalSnapshot) string,
	size float32, color func(*theme.Tokens) s.Color) {
	br := u.modalBridge(key)
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && pick(v) != ""
	}, func() {
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return pick(v)
			}
			return ""
		}).Style(
			s.FontSize(size), s.LineHeight(1.44),
			rkit.Fg(br.Tk, color),
		)
	})
}
