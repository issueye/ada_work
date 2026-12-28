package ui

// 供应商/模型编辑弹窗字段真保留式(批 E 第二轮):弹窗壳仍
// kit.Modal(dialogs 批迁壳),字段区走快照+草稿信号。校验与
// 落盘仍在 providers.go 的 commit* 宿主方法,本文件只画字段。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type providerEditorSnapshot struct {
	Kind    string
	ShowKey bool
	Err     string
}

type providerEditorBridge struct {
	*rkit.Bridge[providerEditorSnapshot]
	muiCtx *mui.Context
}

func (u *UI) providerEditorBridge() *providerEditorBridge {
	if u.providerEditorRetained == nil {
		u.providerEditorRetained = &providerEditorBridge{
			Bridge: rkit.NewBridge[providerEditorSnapshot]()}
	}
	return u.providerEditorRetained
}

func (u *UI) providerEditorFieldsView(c *mui.Context, tk *theme.Tokens) {
	br := u.providerEditorBridge()
	br.muiCtx = c
	br.Push(&providerEditorSnapshot{
		Kind: u.providerDraft.Kind, ShowKey: u.showKey, Err: u.providerDraftErr,
	}, tk)
	mui.Custom(c, "provider-editor-retained", func() {
		br.Builds++
		br.view(u)
	}).FillWidth()
}

func (br *providerEditorBridge) view(u *UI) {
	tk := br.Tk
	name := newDraftField(u.providerDraft.Name, func() string {
		_ = br.Snap.Get()
		return u.providerDraft.Name
	})
	endpoint := newDraftField(u.providerDraft.Endpoint, func() string {
		_ = br.Snap.Get()
		return u.providerDraft.Endpoint
	})
	apiKey := newDraftField(u.providerDraft.APIKey, func() string {
		_ = br.Snap.Get()
		return u.providerDraft.APIKey
	})
	inv := func() { br.muiCtx.Invalidate() }
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.Text("确认后立即写入配置并生效；新启动的机器人进程才会使用新配置，已运行进程不受影响。").
			Style(s.FontSize(fontCaption), s.LineHeight(1.44),
				s.Padding(style.Pad(0, 0, spaceSM, 0)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		rkit.FieldRow(tk, "名称", "在供应商列表里显示的名字", true, func() {
			name.input(tk, "名称", "例如：DeepSeek", func(v string) {
				u.providerDraft.Name = v
			}, inv)
		})
		rkit.FieldRow(tk, "类型", "跟随 preset 时由 agent.preset.json 决定；Replay 使用 preset 里的离线脚本，不会访问网络。", false, func() {
			rkit.Select(tk, "类型", "", []rkit.SelectOption{
				{Value: "", Label: "跟随 preset"},
				{Value: "openai", Label: "OpenAI 兼容", Icon: lucide.Cloud()},
				{Value: "replay", Label: "Replay(离线脚本)", Icon: lucide.Play()},
			}, func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Kind
				}
				return ""
			}, func(v string) {
				u.providerDraft.Kind = v
				inv()
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && (snap.Kind == "openai" || snap.Kind == "")
		}, func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				rkit.FieldRow(tk, "Endpoint", "OpenAI 兼容接口的 /v1 地址；留空使用官方端点", false, func() {
					endpoint.input(tk, "Endpoint", "https://api.deepseek.com", func(v string) {
						u.providerDraft.Endpoint = v
					}, inv)
				})
				rkit.FieldRow(tk, "API Key", "保存在本机 config.json；留空时读 ADA_LLM_API_KEY", false, func() {
					ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ui.DynamicOn(func() bool {
							snap := br.Snap.Get()
							return snap != nil && snap.ShowKey
						}, func(show bool) {
							if show {
								rkit.Input(tk, apiKey.draft, "API Key", "sk-…", func() {
									apiKey.written = apiKey.draft.Peek()
									u.providerDraft.APIKey = apiKey.written
									inv()
								})
							} else {
								rkit.PasswordInput(tk, apiKey.draft, "API Key", "sk-…", func() {
									apiKey.written = apiKey.draft.Peek()
									u.providerDraft.APIKey = apiKey.written
									inv()
								})
							}
						})
						ui.DynamicOn(func() bool {
							snap := br.Snap.Get()
							return snap != nil && snap.ShowKey
						}, func(show bool) {
							icon, title := lucide.Eye(), "显示 API Key"
							if show {
								icon, title = lucide.EyeOff(), "隐藏 API Key"
							}
							rkit.IconButton(tk, icon, title, false, func() {
								u.showKey = !u.showKey
								inv()
							})
						})
					})
				})
			})
		})
		editorErr(tk, func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Err
			}
			return ""
		})
	})
}

func editorErr(tk *ui.Signal[*theme.Tokens], err func() string) {
	ui.Show(func() bool { return err() != "" }, func() {
		ui.Text(err).Style(s.FontSize(fontCaption),
			s.Padding(style.Pad(spaceSM, 0)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
	})
}

type modelEditorSnapshot struct {
	Thinking string
	Tags     []string
	Err      string
}

type modelEditorBridge struct {
	*rkit.Bridge[modelEditorSnapshot]
	muiCtx *mui.Context
}

func (u *UI) modelEditorBridge() *modelEditorBridge {
	if u.modelEditorRetained == nil {
		u.modelEditorRetained = &modelEditorBridge{
			Bridge: rkit.NewBridge[modelEditorSnapshot]()}
	}
	return u.modelEditorRetained
}

func (u *UI) modelEditorFieldsView(c *mui.Context, tk *theme.Tokens) {
	br := u.modelEditorBridge()
	br.muiCtx = c
	br.Push(&modelEditorSnapshot{
		Thinking: u.modelThinking,
		Tags:     append([]string(nil), u.providerTags...),
		Err:      u.modelErr,
	}, tk)
	mui.Custom(c, "model-editor-retained", func() {
		br.Builds++
		br.view(u)
	}).FillWidth()
}

func (br *modelEditorBridge) view(u *UI) {
	tk := br.Tk
	inv := func() { br.muiCtx.Invalidate() }
	field := func(initial string, get func() string) *draftField {
		return newDraftField(initial, func() string {
			_ = br.Snap.Get()
			return get()
		})
	}
	id := field(u.modelID, func() string { return u.modelID })
	ctxLen := field(u.modelCtx, func() string { return u.modelCtx })
	maxOut := field(u.modelMax, func() string { return u.modelMax })
	summary := field(u.modelSummary, func() string { return u.modelSummary })
	priceIn := field(u.modelPriceIn, func() string { return u.modelPriceIn })
	priceOut := field(u.modelPriceOut, func() string { return u.modelPriceOut })
	priceCache := field(u.modelPriceCache, func() string { return u.modelPriceCache })
	newTag := field(u.newTag, func() string { return u.newTag })
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.Text("保存后立即写入供应商配置；新启动的机器人进程才使用新参数，已运行进程不受影响。").
			Style(s.FontSize(fontCaption), s.LineHeight(1.44),
				s.Padding(style.Pad(0, 0, spaceSM, 0)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		rkit.FieldRow(tk, "模型 ID", "在 API 请求中使用的模型 ID；同一供应商下不能重复。", true, func() {
			id.input(tk, "模型 ID", "deepseek-chat", func(v string) { u.modelID = v }, inv)
		})
		rkit.FieldRow(tk, "上下文长度", "上下文窗口的 token 数；0 或留空表示未知。", false, func() {
			ctxLen.input(tk, "上下文长度", "131072", func(v string) { u.modelCtx = v }, inv)
		})
		rkit.FieldRow(tk, "最大输出", "单次回复的最大输出 token 数。", false, func() {
			maxOut.input(tk, "最大输出", "8192", func(v string) { u.modelMax = v }, inv)
		})
		rkit.FieldRow(tk, "摘要阈值", "上下文占用达到该百分比时触发摘要；0 或留空用默认。", false, func() {
			summary.input(tk, "摘要阈值", "80", func(v string) { u.modelSummary = v }, inv)
		})
		rkit.FieldRow(tk, "输入单价", "USD/百万 token；填了汇报才估算费用，留空不估。", false, func() {
			priceIn.input(tk, "输入单价", "如 0.5", func(v string) { u.modelPriceIn = v }, inv)
		})
		rkit.FieldRow(tk, "输出单价", "USD/百万 token；与输入单价一起决定费用估算。", false, func() {
			priceOut.input(tk, "输出单价", "如 1.5", func(v string) { u.modelPriceOut = v }, inv)
		})
		rkit.FieldRow(tk, "缓存读单价", "USD/百万 token；留空按输入单价计缓存命中部分。", false, func() {
			priceCache.input(tk, "缓存读单价", "如 0.05", func(v string) { u.modelPriceCache = v }, inv)
		})
		rkit.FieldRow(tk, "思考级别", "模型默认使用的思考级别；点选标签，× 可移除，也可新增自定义标签。", false, func() {
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.For(func() []string {
						if snap := br.Snap.Get(); snap != nil {
							return snap.Tags
						}
						return nil
					}, func(tag string) string { return tag }, func(tag string) {
						br.thinkingChip(u, tag)
					})
				})
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					newTag.input(tk, "新增思考级别", "新标签，如 minimal", func(v string) {
						u.newTag = v
					}, inv)
					rkit.Button(tk, "添加标签", rkit.BtnOutline, func() {
						u.addThinkingTag()
						inv()
					})
				})
			})
		})
		editorErr(tk, func() string {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Err
			}
			return ""
		})
	})
}

// thinkingChip 是思考级别标签:点选选中(主色实心),× 移除。
// 选中态读快照,标签行 For 按标签名复用。
func (br *modelEditorBridge) thinkingChip(u *UI, tag string) {
	tk := br.Tk
	ui.Row().Style(
		s.Align(s.Center), s.Gap(2), s.Padding(style.Pad(0, 2, 0, 8)),
		s.Height(24), s.Radius(6), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			snap := br.Snap.Get()
			if snap != nil && snap.Thinking == tag {
				return s.Of(s.Background(t.BgSolid), s.TextColor(t.BgContainer))
			}
			return s.Of(s.Background(t.PrimaryFillQuaternary), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.ButtonBase().Label(tag).OnClick(func() {
			u.modelThinking = tag
			br.muiCtx.Invalidate()
		}).Style(s.Cursor(s.CursorPointer), s.Padding(style.Pad(0, 2)),
			s.Direction(s.Horizontal), s.Align(s.Center)).Children(func() {
			ui.Text(tag).Style(s.FontSize(12), s.SingleLine(true))
		})
		ui.ButtonBase().Label("移除标签 "+tag).OnClick(func() {
			u.removeThinkingTag(tag)
			br.muiCtx.Invalidate()
		}).Style(s.Width(18), s.Height(18), s.Radius(4), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Background(t.ErrorBg), s.TextColor(t.Error))
			}),
		).Children(func() {
			ui.Icon(lucide.X()).Style(s.Width(11), s.Height(11), s.NoShrink(true))
		})
	})
}
