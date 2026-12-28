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
// 仍走 kit.Modal 的弹窗:正文还是 旧描述的(机器人编辑/删除、
// 后台执行、设置离开确认),随各自内容批次迁;旧描述不能嵌进
// retained 面板,不做假壳。

import (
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
	Tall       bool // 高度固定窗体 80%(原 ModalTall 口径)
	NoFooter   bool
	OkText     string
	CancelText string
	// Body/Detail/Hint/Err 是小确认弹窗正文槽位。
	Body, Detail, Hint, Err string
}

type modalBridge struct {
	*rkit.Bridge[rkit.ModalSnapshot]
	open      *ui.Signal[bool]
	syncing   bool // 宿主同步开合中,Watch 不当用户关闭处理
	hostCtx   *hostui.Context
	content   func()
	onConfirm func()
	onClose   func()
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
func (u *UI) modalPush(c *hostui.Context, key string, open *bool,
	spec modalSpec, content func(), onConfirm, onClose func()) {
	br := u.modalBridge(key)
	br.hostCtx = c
	br.content, br.onConfirm, br.onClose = content, onConfirm, onClose
	_, winH := c.Size()
	snap := &rkit.ModalSnapshot{
		Title: spec.Title, Width: spec.Width, NoFooter: spec.NoFooter,
		OkText: spec.OkText, CancelText: spec.CancelText,
		Danger: rkit.DestructiveLabel(spec.OkText),
		Body:   spec.Body, Detail: spec.Detail, Hint: spec.Hint, Err: spec.Err,
	}
	if spec.Tall {
		snap.Height = winH * 0.8
	}
	br.Push(snap, theme.TokensOf(c.Beta()))
	if br.open.Peek() != *open {
		br.syncing = true
		br.open.Set(*open)
		br.syncing = false
	}
}

// modalMount 挂一个弹窗壳(retained 常驻,真面板走原生 layer);
// 正文/回调由帧内 modalPush 刷新,打开时构建一次。
func (u *UI) modalMount(key string) {
	br := u.modalBridge(key)
	br.Builds++
	ui.Watch(func() bool { return br.open.Get() }, func(v, prev bool) {
		if prev && !v && !br.syncing && br.onClose != nil {
			br.onClose()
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
