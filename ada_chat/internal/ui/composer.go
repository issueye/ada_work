package ui

import (
	"ada_chat/internal/app"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var sendGlyph = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 19V5"/><path d="m5 12 7-7 7 7"/></svg>`))

// composerContextPct 是输入框内上下文百分比:上限优先用供应商
// 设置里的值(agent 没拿到模型元数据时窗口报未知(旧运行时曾伪造 8192),否则 1M
// 上下文会被算成 100%+),结果夹在 0–100。无用量时不显示。
func (u *UI) composerContextPct() (int, bool) {
	sess := u.App.Current()
	if sess == nil || sess.Usage == nil {
		return 0, false
	}
	window := sess.Usage.ContextWindow
	if w := u.App.ContextWindowFor(sess.Usage.Model); w > 0 {
		window = w
	}
	if window <= 0 {
		return 0, false
	}
	pct := sess.Usage.ContextUsed * 100 / window
	if pct > 100 {
		pct = 100
	}
	if pct < 0 {
		pct = 0
	}
	return pct, true
}

// contextDialog 在运行中的回合里插入一段用户上下文。真保留式
// 弹窗(批 E 第三轮):草稿信号打开时从宿主字段播种,编辑写回。
func (u *UI) contextDialog(c *hostui.Context) {
	br := u.modalBridge("context")
	u.modalPush(c, "context", &u.contextUp, modalSpec{
		Title: "插入上下文", Width: 560, OkText: "插入", CancelText: "取消",
		Err: u.contextErr,
	}, func() {
		draft := ui.NewSignal(u.contextDraft)
		ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
				rkit.HintTip(br.Tk, "这段内容会通过 session/inject 插入当前回合，agent 在下一步读取；不会结束当前生成。")
			})
			rkit.TextArea(br.Tk, draft, "上下文",
				"例如：补充约束、接口约定、刚查到的文件内容…", 4, 8, func() {
					u.contextDraft = draft.Peek()
				})
			u.modalSnapText("context", func(v *rkit.ModalSnapshot) string { return v.Err },
				fontCaption, func(t *theme.Tokens) s.Color { return t.Error })
		})
	}, func() {
		u.contextErr = ""
		if err := u.App.InjectContextText(u.contextDraft); err != nil {
			u.contextErr = err.Error()
			u.contextUp = true
			c.Invalidate()
			return
		}
		u.contextUp = false
		hostui.ShowToast(c, hostui.ToastProps{Title: "上下文已插入", Type: hostui.ToastSuccess})
		c.Invalidate()
	}, func() {
		u.contextUp = false
		c.Invalidate()
	})
}

func (u *UI) hintForSend() string {
	if u.App.Busy() {
		// 生成中发送默认插话(steer 注入当前轮/子代理),提示
		// 跟 chip 去向走:改道排队/等完成时明示排队,不误导。
		action := "插话"
		if route, show := u.App.RouteFor(); show {
			switch route.Kind {
			case app.RouteQueue, app.RouteQueueWait:
				action = "排队"
			case app.RouteContinue:
				action = "续聊"
			}
		}
		if u.App.Prefs.EnterToSend {
			return "Enter " + action
		}
		return "Cmd/Ctrl+Enter " + action
	}
	if u.App.Prefs.EnterToSend {
		return "Enter 发送 · Shift+Enter 换行"
	}
	return "Cmd/Ctrl+Enter 发送 · Enter 换行"
}

// submitDraft 是输入框键盘与按钮共用的提交入口。text 取编辑器此刻的文本；
// 生成中纯文字由 App.Send 按路由插话(默认 steer 注入当前轮/子代理,
// 改道才排队);带图仍不可插话（保留草稿并提示）。
func (u *UI) submitDraft(c *hostui.Context, text string) {
	u.App.Draft = text
	if u.App.Busy() && len(u.App.DraftImages) > 0 {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "这一轮还在生成", Description: "等它结束后再发图片；文字可以先插话。", Type: hostui.ToastInfo,
		})
		return
	}
	u.App.Send()
}

// hasQueue 报告当前会话有没有排队消息;浮层据此决定是否留出位置。
func (u *UI) hasQueue() bool {
	s := u.App.Current()
	return s != nil && u.App.HasQueued(s.ID)
}
