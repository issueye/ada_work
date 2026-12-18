package ui

import (
	"net/url"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// —— 供应商管理:和常规设置一致的搜索型两栏 + 右侧[供应商信息][模型列表] ——

// providerNavWidth 比常规设置左栏略宽:供应商项多一行类型/模型数量副标题,
// 还要给当前供应商的星标留位置,176 会把「OpenAI 兼容 · 2 个模型」截断。
const providerNavWidth float32 = 220

// providerPageView 是供应商管理占用主区时的整页:与常规设置同样的 pageFrame +
// 固定页头,下面是搜索式供应商导航 + 当前供应商的明细。保存仍走 saveProviders。
func (u *UI) providerPageView(c *mui.Context, tk *theme.Tokens) {
	// 搜索词非空时 Esc 先清空筛选；与常规设置页一致，再按一次才退出整页。
	if strings.TrimSpace(u.providerQuery) != "" && c.Shortcut(0, mui.KeyEscape) {
		u.providerQuery = ""
		c.Invalidate()
	}
	if !u.modelEditor && !u.providerDeleteUp && !u.modelDeleteUp && strings.TrimSpace(u.providerQuery) == "" &&
		c.Shortcut(0, mui.KeyEscape) {
		u.providerPageOpen = false
		c.Invalidate()
		return
	}
	u.pageFrame(c, tk, func() {
		u.pageHeader(c, tk, pageHeaderSpec{
			Title: "供应商",
			Actions: func() {
				if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.providerPageOpen = false
					c.Invalidate()
				}
				if kit.Button(c, "保存", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
					u.saveProviders(c)
				}
			},
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		u.providerManager(c)
	})
	u.confirmProviderDelete(c)
	u.confirmModelDelete(c)
	u.modelEditorModal(c)
}

func (u *UI) providerManager(c *mui.Context) {
	tk := theme.TokensOf(c)
	visible := u.providerVisibleIndices()
	if len(visible) > 0 && !providerIndexContains(visible, u.providerIdx) {
		// 和常规设置的搜索一样：筛选把当前项藏掉时，跳到第一个可见结果。
		u.selectProvider(visible[0])
	}
	mui.Column(c).Grow(1).Basis(0).MinHeight(0).Gap(spaceLG).
		Padding(spaceXL, space2XL, space2XL, space2XL).Children(func() {
		mui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(mui.Stretch).Children(func() {
			u.providerSidebar(c, tk, visible)
			// 和常规设置一样的 1px 整高分格线，两边各留 16px。
			mui.Column(c).Width(1).Shrink(0).Background(tk.Border)
			mui.Scroll(c).Grow(1).Basis(0).Children(func() {
				mui.Column(c).Padding(0, space2XL, spaceXL, space2XL).Gap(space2XL).Children(func() {
					if len(visible) == 0 {
						u.providerEmpty(c, tk, strings.TrimSpace(u.providerQuery) != "")
						return
					}
					u.providerDetail(c, tk)
				})
			})
		})
		if u.providerErr != "" {
			mui.Text(c, u.providerErr).FontSize(fontCaption).TextColor(tk.Error)
		}
	})
}

// providerVisibleIndices 按左栏「搜索供应商」的关键词筛出可见供应商的索引。
// 和「搜索设置」一样匹配名称、类型、模型等页面可见信息，不搜 API Key。
func (u *UI) providerVisibleIndices() []int {
	out := make([]int, 0, len(u.providerList))
	for i := range u.providerList {
		if providerMatches(u.providerList[i], u.providerQuery) {
			out = append(out, i)
		}
	}
	return out
}

func providerIndexContains(indices []int, want int) bool {
	for _, i := range indices {
		if i == want {
			return true
		}
	}
	return false
}

func providerMatches(p app.Provider, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	fields := []string{p.Name, p.Kind, providerKindLabel(p.Kind), providerSubtitle(p)}
	for _, m := range p.Models {
		fields = append(fields, m.ID, m.Thinking)
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

func providerIndexName(p app.Provider) string {
	if strings.TrimSpace(p.Name) == "" {
		return "未命名供应商"
	}
	return p.Name
}

func (u *UI) selectProvider(index int) {
	if index < 0 || index >= len(u.providerList) || index == u.providerIdx {
		return
	}
	u.providerIdx = index
	u.providerTab = 0
	u.modelEditor = false
}

func providerKindLabel(kind string) string {
	switch kind {
	case "openai":
		return "OpenAI 兼容"
	case "replay":
		return "Replay（离线脚本）"
	case "":
		return "跟随 preset"
	default:
		return kind
	}
}

func providerKindIcon(kind string) *mui.SVG {
	switch kind {
	case "openai":
		return lucide.Cloud()
	case "replay":
		return lucide.Play()
	default:
		return lucide.Cpu()
	}
}

func (u *UI) providerSidebar(c *mui.Context, tk *theme.Tokens, visible []int) {
	mui.Column(c).Width(providerNavWidth).Shrink(0).Gap(spaceLG).Padding(0, space2XL, 0, 0).Children(func() {
		mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
			components.TextBox(c, &u.providerQuery, components.TextBoxOptions{LeadingIcon: lucide.Search()}).
				Label("搜索供应商").Placeholder("搜索供应商").
				Grow(1).Basis(0).MinWidth(0)
			if kit.ActionIcon(c, lucide.Plus(), small("添加供应商")).Clicked() {
				u.addProviderDraft()
			}
		})
		if len(visible) == 0 {
			mui.Column(c).Gap(spaceSM).Padding(space2XL, spaceLG, 0, spaceLG).Children(func() {
				mui.Icon(c, lucide.SearchX()).FontSize(22).TextColor(tk.TextTertiary)
				if strings.TrimSpace(u.providerQuery) != "" {
					mui.Text(c, "没有找到供应商").FontSize(fontLabel).FontWeight(500).TextColor(tk.TextSecondary)
					mui.Text(c, "换个关键词试试").FontSize(fontCaption).TextColor(tk.TextTertiary)
				} else {
					mui.Text(c, "还没有供应商").FontSize(fontLabel).FontWeight(500).TextColor(tk.TextSecondary)
					mui.Text(c, "点右上角的 + 添加第一个").FontSize(fontCaption).TextColor(tk.TextTertiary)
				}
			})
		} else {
			mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
				components.Sidebar(c).Children(func() {
					components.SidebarSection(c, "供应商", func() {
						for _, idx := range visible {
							p, index := u.providerList[idx], idx
							name := providerIndexName(p)
							selected := index == u.providerIdx
							item := components.SidebarItemWithContent(c, name, selected,
								func(c *mui.Context, size float32) {
									components.Icon(c, providerKindIcon(p.Kind)).Size(size, size).TextColor(c.Theme().Accent)
								},
								func(c *mui.Context) mui.Element {
									return mui.Column(c).Shrink(1).MinWidth(0).Children(func() {
										components.Text(c, name).SingleLine()
										components.Text(c, providerSubtitle(p)).FontSize(12).TextColor(tk.TextSecondary).SingleLine()
									})
								},
								func(c *mui.Context, size float32) {
									if selected && p.ID != "" && p.ID == u.providerActive {
										components.Icon(c, lucide.Star()).Size(12, 12).TextColor(c.Theme().Accent)
									}
								})
							if item.Clicked() {
								u.selectProvider(index)
							}
						}
					})
				})
			})
		}
		count := strconv.Itoa(len(u.providerList)) + " 个供应商"
		if strings.TrimSpace(u.providerQuery) != "" {
			count = strconv.Itoa(len(visible)) + " / " + count
		}
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(0, spaceLG).Children(func() {
			mui.Box(c).Size(spaceMD, spaceMD).Radius(spaceMD / 2).Background(tk.Success)
			mui.Text(c, count).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
		})
	})
}

func providerSubtitle(p app.Provider) string {
	// 左栏副标题用紧凑类型名,完整说明("OpenAI 兼容"/"Replay(离线脚本)")
	// 仍显示在右侧详情标题与下方类型字段;这样窄侧栏不必把「个模型」截成省略号。
	kind := providerKindLabel(p.Kind)
	switch p.Kind {
	case "openai":
		kind = "OpenAI"
	case "replay":
		kind = "Replay"
	}
	return kind + " · " + strconv.Itoa(len(p.Models)) + " 个模型"
}

// providerEmpty 是供应商页右栏的空态：搜索结果为空，或配置里还没有供应商。
func (u *UI) providerEmpty(c *mui.Context, tk *theme.Tokens, filtered bool) {
	icon, title, desc := lucide.SearchX(), "没有找到匹配的供应商", "换个关键词试试，例如「DeepSeek」「OpenAI」或模型 ID"
	if !filtered {
		icon, title, desc = lucide.Cpu(), "还没有供应商", "在左侧点 + 添加一个供应商，填写信息后保存"
	}
	mui.Column(c).AlignSelf(mui.Stretch).AlignItems(mui.Center).Gap(spaceLG).Padding(space4XL, space2XL).Children(func() {
		mui.Icon(c, icon).FontSize(28).TextColor(tk.TextTertiary)
		mui.Text(c, title).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
		mui.Text(c, desc).FontSize(fontCaption).TextColor(tk.TextSecondary)
	})
}

func (u *UI) providerDetail(c *mui.Context, tk *theme.Tokens) {
	if len(u.providerList) == 0 || u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
		mui.Column(c).Grow(1).Center().Children(func() {
			display.Text(c, "先添加一个供应商", display.TextProps{Type: display.TextSecondary, FontSize: 13})
		})
		return
	}
	p := &u.providerList[u.providerIdx]
	mui.Column(c).Gap(space2XL).Children(func() {
		settingsHeading(c, tk, providerIndexName(*p),
			providerSubtitle(*p)+"；保存后新启动的机器人进程才使用，已运行进程不受影响。")
		nav.Tabs(c, &u.providerTab, nav.TabsProps{
			Variant: nav.TabsSquare,
			Size:    theme.Small,
			Items: []nav.TabItem{
				{Label: "供应商信息", Icon: lucide.Info()},
				{Label: "模型列表", Icon: lucide.Cpu()},
			},
		}, func(tab int) {
			if tab == 1 {
				u.providerModelsPane(c, tk, p)
			} else {
				u.providerInfoPane(c, tk, p)
			}
		})
	})
}

func (u *UI) providerInfoPane(c *mui.Context, tk *theme.Tokens, p *app.Provider) {
	mui.Column(c).Children(func() {
		settingsFieldRow(c, "名称", "在供应商列表里显示的名字", true, func() {
			field.Input(c, &p.Name, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "例如：DeepSeek",
			}).Label("名称")
		})
		settingsFieldRow(c, "类型", "跟随 preset 时由 agent.preset.json 决定；Replay 使用 preset 里的离线脚本，不会访问网络。", false, func() {
			field.Select(c, &p.Kind, field.SelectProps{
				Variant: field.InputOutlined,
				Options: []field.SelectOption{
					{Value: "", Label: "跟随 preset"},
					{Value: "openai", Label: "OpenAI 兼容", Icon: lucide.Cloud()},
					{Value: "replay", Label: "Replay(离线脚本)", Icon: lucide.Play()},
				},
			}).Label("类型")
		})
		if p.Kind == "openai" || p.Kind == "" {
			settingsFieldRow(c, "Endpoint", "OpenAI 兼容接口的 /v1 地址；留空使用官方端点", false, func() {
				field.Input(c, &p.Endpoint, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "https://api.deepseek.com",
				}).Label("Endpoint")
			})
			settingsFieldRow(c, "API Key", "保存在本机 config.json；留空时读 ADA_LLM_API_KEY", false, func() {
				u.apiKeyInput(c, &p.APIKey)
			})
		}
		settingsFieldRow(c, "默认供应商", "新启动的机器人进程会使用这个供应商。", false, func() {
			mui.Row(c).FillWidth().Justify(mui.End).AlignItems(mui.Center).Children(func() {
				if p.ID == u.providerActive {
					kit.Tag(c, "当前供应商", display.TagProps{Variant: display.TagOutlined, Color: display.TagGreen, Size: theme.Small})
				} else if kit.Button(c, "设为当前供应商", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.providerActive = p.ID
				}
			})
		})
		settingsFieldRow(c, "移除供应商",
			"从当前草稿中移除这个供应商和它的 "+strconv.Itoa(len(p.Models))+" 个模型；保存后生效。", false, func() {
				mui.Row(c).FillWidth().Justify(mui.End).AlignItems(mui.Center).Children(func() {
					if kit.Button(c, "删除供应商", action.ButtonProps{Size: theme.Small}).Clicked() {
						u.providerDeleteUp = true
					}
				})
			})
	})
}

func (u *UI) providerModelsPane(c *mui.Context, tk *theme.Tokens, p *app.Provider) {
	remove := -1
	edit := -1
	mui.Column(c).Children(func() {
		settingsFieldRow(c, "模型",
			"配置每个模型的上下文长度、最大输出、摘要阈值与思考级别。", false, func() {
				mui.Row(c).FillWidth().Justify(mui.End).AlignItems(mui.Center).Children(func() {
					if kit.Button(c, "添加模型", action.ButtonProps{Size: theme.Small}).Clicked() {
						u.openModelEditor(-1)
					}
				})
			})
		if len(p.Models) == 0 {
			mui.Column(c).AlignItems(mui.Center).Gap(spaceSM).Padding(space4XL, space2XL).Children(func() {
				mui.Icon(c, lucide.Cpu()).FontSize(24).TextColor(tk.TextTertiary)
				mui.Text(c, "还没有模型").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
				mui.Text(c, "点上面的「添加模型」添加第一个").FontSize(fontCaption).TextColor(tk.TextSecondary)
			})
		}
		for i := range p.Models {
			i := i
			m := p.Models[i]
			title := m.ID
			if title == "" {
				title = "未命名模型"
			}
			mui.Row(c).AlignSelf(mui.Stretch).AlignItems(mui.Center).Gap(spaceLG).
				BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
				row := mui.ButtonBase(c).Label(title).Row().Gap(spaceLG).AlignItems(mui.Center).
					Grow(1).Basis(0).MinWidth(0).PaddingY(space2XL).Radius(tk.BorderRadiusSM).
					Justify(mui.Start).Cursor(mui.CursorPointer)
				if row.Hovered() {
					row.Background(tk.FillTertiary)
				}
				row.Children(func() {
					mui.Column(c).Grow(1).Basis(0).MinWidth(0).AlignItems(mui.Start).Gap(spaceXS).Children(func() {
						mui.Text(c, title).FontSize(fontBody).FontWeight(500).TextColor(tk.Text).
							SingleLine().TextAlign(mui.Start)
						mui.Text(c, modelSummary(m)).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription).
							SingleLine().TextAlign(mui.Start)
					})
				})
				if row.Clicked() {
					p.Model = m.ID
				}
				mui.Row(c).Gap(spaceSM).Shrink(0).AlignItems(mui.Center).Children(func() {
					star := kit.ActionIcon(c, lucide.Star(), small("设为当前模型"))
					if p.Model == m.ID {
						star.TextColor(tk.Primary)
					}
					if star.Clicked() {
						p.Model = m.ID
					}
					if kit.ActionIcon(c, lucide.Pencil(), small("编辑模型")).Clicked() {
						edit = i
					}
					if kit.ActionIcon(c, lucide.Trash2(), small("删除模型")).Clicked() {
						u.modelDeleteIdx = i
						u.modelDeleteUp = true
					}
				})
			})
		}
	})
	if remove >= 0 {
		p.Models = append(p.Models[:remove], p.Models[remove+1:]...)
		if p.Model == "" && len(p.Models) > 0 {
			p.Model = p.Models[0].ID
		}
	}
	if edit >= 0 {
		u.openModelEditor(edit)
	}
}

func modelSummary(m app.ModelSpec) string {
	parts := make([]string, 0, 4)
	if m.ContextWindow > 0 {
		parts = append(parts, "上下文 "+strconv.Itoa(m.ContextWindow))
	}
	if m.MaxOutput > 0 {
		parts = append(parts, "最大输出 "+strconv.Itoa(m.MaxOutput))
	}
	if m.SummaryThreshold > 0 {
		parts = append(parts, "摘要阈值 "+strconv.Itoa(m.SummaryThreshold)+"%")
	}
	if m.Thinking != "" {
		parts = append(parts, "思考 "+m.Thinking)
	}
	if len(parts) == 0 {
		return "未设置参数"
	}
	return strings.Join(parts, " · ")
}

func (u *UI) openModelEditor(index int) {
	u.modelEditor = true
	u.modelEdit = index
	u.modelErr = ""
	p := &u.providerList[u.providerIdx]
	m := app.ModelSpec{}
	if index >= 0 && index < len(p.Models) {
		m = p.Models[index]
	}
	u.modelID = m.ID
	u.modelThinking = m.Thinking
	u.modelCtx = intText(m.ContextWindow)
	u.modelMax = intText(m.MaxOutput)
	u.modelSummary = intText(m.SummaryThreshold)
}

func intText(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// modelEditorModal 是添加/编辑模型的弹窗。字段仍沿用设置页的字段行样式，
// 但不再嵌在模型列表下面：页面很长时不用先滚到编辑器才能填参数；取消或 Esc
// 关闭弹窗不会退出供应商页，保存校验失败时弹窗保持打开并显示错误。
func (u *UI) modelEditorModal(c *mui.Context) {
	if !u.modelEditor {
		return
	}
	if u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
		u.modelEditor = false
		return
	}
	p := &u.providerList[u.providerIdx]
	title := "添加模型"
	if u.modelEdit >= 0 {
		title = "编辑模型"
	}
	ok := kit.Modal(c, &u.modelEditor, feedback.ModalProps{
		Title: title, Width: 560, OkText: "保存模型", CancelText: "取消编辑",
	}, func() {
		u.modelEditorFields(c)
	})
	if ok {
		u.commitModel(p)
	}
}

func (u *UI) modelEditorFields(c *mui.Context) {
	tk := theme.TokensOf(c)
	mui.Column(c).Children(func() {
		mui.Text(c, "保存后写入当前供应商草稿；仍需点页头「保存」才会写入配置。").
			FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextSecondary).Padding(0, 0, spaceSM, 0)
		settingsFieldRowSized(c, "模型 ID", "在 API 请求中使用的模型 ID；同一供应商下不能重复。", true, spaceXL, func() {
			field.Input(c, &u.modelID, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "deepseek-chat",
			}).Label("模型 ID")
		})
		settingsFieldRowSized(c, "上下文长度", "上下文窗口的 token 数；0 或留空表示未知。", false, spaceXL, func() {
			field.Input(c, &u.modelCtx, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "131072",
			}).Label("上下文长度")
		})
		settingsFieldRowSized(c, "最大输出", "单次回复的最大输出 token 数。", false, spaceXL, func() {
			field.Input(c, &u.modelMax, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "8192",
			}).Label("最大输出")
		})
		settingsFieldRowSized(c, "摘要阈值", "上下文占用达到该百分比时触发摘要；0 或留空用默认。", false, spaceXL, func() {
			field.Input(c, &u.modelSummary, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "80",
			}).Label("摘要阈值")
		})
		settingsFieldRowSized(c, "思考级别", "模型默认使用的思考级别；点选标签，× 可移除，也可新增自定义标签。", false, spaceXL, func() {
			before := u.modelThinking
			removeTag := ""
			mui.Column(c).Gap(spaceSM).Children(func() {
				mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Wrap().Children(func() {
					for _, tag := range u.providerTags {
						tag := tag
						props := display.TagProps{
							Variant:  display.TagOutlined,
							Closable: true,
							OnClose:  func() { removeTag = tag },
						}
						if u.modelThinking == tag {
							props.Variant = display.TagSolid
							props.Color = display.TagPurple
						}
						chip := kit.Tag(c, tag, props)
						chip.Cursor(mui.CursorPointer)
						chip.OnClick(func() { u.modelThinking = tag })
					}
				})
				if removeTag != "" {
					// 关闭按钮与标签点击可能落在同一次按下:别把「移除」误当成「选中」。
					if u.modelThinking == removeTag && before != removeTag {
						u.modelThinking = before
					}
					u.removeThinkingTag(removeTag)
				}
				mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
					mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
						field.Input(c, &u.newTag, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "新标签，如 minimal",
						}).Label("新增思考级别")
					})
					if kit.Button(c, "添加标签", action.ButtonProps{Size: theme.Small}).Clicked() {
						u.addThinkingTag()
					}
				})
			})
		})
		if u.modelErr != "" {
			mui.Text(c, u.modelErr).FontSize(fontCaption).TextColor(tk.Error).Padding(spaceSM, 0)
		}
	})
}

func (u *UI) commitModel(p *app.Provider) {
	id := strings.TrimSpace(u.modelID)
	if id == "" {
		u.modelErr = "模型 ID 不能为空"
		return
	}
	for i := range p.Models {
		if p.Models[i].ID == id && i != u.modelEdit {
			u.modelErr = "已有同名模型: " + id
			return
		}
	}
	ctx, err := parseOptional(u.modelCtx)
	if err != "" {
		u.modelErr = "上下文长度" + err
		return
	}
	maxOut, err := parseOptional(u.modelMax)
	if err != "" {
		u.modelErr = "最大输出" + err
		return
	}
	summary, err := parseOptional(u.modelSummary)
	if err != "" {
		u.modelErr = "摘要阈值" + err
		return
	}
	m := app.ModelSpec{
		ID: id, ContextWindow: ctx, MaxOutput: maxOut,
		SummaryThreshold: summary, Thinking: strings.TrimSpace(u.modelThinking),
	}
	if u.modelEdit >= 0 && u.modelEdit < len(p.Models) {
		p.Models[u.modelEdit] = m
	} else {
		p.Models = append(p.Models, m)
	}
	if p.Model == "" {
		p.Model = id
	}
	u.modelEditor = false
	u.modelErr = ""
}

// parseOptional 接受空串(0);负数与非数字给出可读错误。
func parseOptional(s string) (int, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, ""
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, "必须是非负整数"
	}
	return n, ""
}

func (u *UI) removeThinkingTag(tag string) {
	tags := make([]string, 0, len(u.providerTags))
	for _, t := range u.providerTags {
		if t != tag {
			tags = append(tags, t)
		}
	}
	u.providerTags = tags
	if u.modelThinking == tag {
		u.modelThinking = ""
	}
}

func (u *UI) addThinkingTag() {
	tag := strings.TrimSpace(u.newTag)
	if tag == "" {
		return
	}
	for _, t := range u.providerTags {
		if t == tag {
			u.newTag = ""
			return
		}
	}
	u.providerTags = append(u.providerTags, tag)
	u.newTag = ""
}

func (u *UI) addProviderDraft() {
	id := "provider-" + strconv.Itoa(len(u.providerList)+1)
	for u.providerHasID(id) {
		id += "-x"
	}
	u.providerList = append(u.providerList, app.Provider{
		ID: id, Name: "供应商 " + strconv.Itoa(len(u.providerList)+1), Kind: "openai",
	})
	u.providerIdx = len(u.providerList) - 1
	u.providerActive = id
	u.providerTab = 0
	u.providerQuery = ""
	u.modelEditor = false
}

func (u *UI) providerHasID(id string) bool {
	for _, p := range u.providerList {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (u *UI) deleteProviderAt(index int) {
	if index < 0 || index >= len(u.providerList) {
		return
	}
	removed := u.providerList[index]
	u.providerList = append(u.providerList[:index], u.providerList[index+1:]...)
	if u.providerIdx >= len(u.providerList) && u.providerIdx > 0 {
		u.providerIdx = len(u.providerList) - 1
	}
	if u.providerActive == removed.ID {
		u.providerActive = ""
		if len(u.providerList) > 0 {
			u.providerActive = u.providerList[0].ID
		}
	}
	u.modelEditor = false
}

func (u *UI) deleteModelAt(index int) {
	if len(u.providerList) == 0 || u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
		return
	}
	p := &u.providerList[u.providerIdx]
	if index < 0 || index >= len(p.Models) {
		return
	}
	removed := p.Models[index]
	p.Models = append(p.Models[:index], p.Models[index+1:]...)
	if p.Model == removed.ID && len(p.Models) > 0 {
		p.Model = p.Models[0].ID
	}
	if u.modelEdit == index {
		u.modelEditor = false
	}
}

// saveProviders 校验整份供应商列表,写回偏好并同步旧的单供应商字段。
func (u *UI) saveProviders(c *mui.Context) {
	// 模型编辑器还开着就先提交:外层「保存」不应丢掉正在填的参数。
	if u.modelEditor {
		u.commitModel(&u.providerList[u.providerIdx])
		if u.modelEditor {
			u.providerErr = "模型参数未保存: " + u.modelErr
			c.Invalidate()
			return
		}
	}
	if len(u.providerList) == 0 {
		u.providerErr = "至少保留一个供应商"
		c.Invalidate()
		return
	}
	for i := range u.providerList {
		p := &u.providerList[i]
		p.Name = strings.TrimSpace(p.Name)
		p.Endpoint = strings.TrimSpace(p.Endpoint)
		p.APIKey = strings.TrimSpace(p.APIKey)
		if p.Name == "" {
			u.providerErr = "第 " + strconv.Itoa(i+1) + " 个供应商缺少名称"
			c.Invalidate()
			return
		}
		switch p.Kind {
		case "", "openai", "replay":
		default:
			u.providerErr = "供应商 " + p.Name + " 的类型未知"
			c.Invalidate()
			return
		}
		if p.Kind == "openai" && p.Endpoint != "" {
			if parsed, err := url.Parse(p.Endpoint); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				u.providerErr = "供应商 " + p.Name + " 的 Endpoint 必须是 http(s) 地址"
				c.Invalidate()
				return
			}
		}
		for j := range p.Models {
			p.Models[j].ID = strings.TrimSpace(p.Models[j].ID)
			if p.Models[j].ID == "" {
				u.providerErr = "供应商 " + p.Name + " 有空模型 ID"
				c.Invalidate()
				return
			}
		}
		if p.ID == "" {
			p.ID = "provider-" + strconv.Itoa(i+1)
		}
	}
	if !u.providerHasID(u.providerActive) {
		u.providerActive = u.providerList[0].ID
	}
	u.App.Prefs.Providers = u.providerList
	u.App.Prefs.ActiveProvider = u.providerActive
	u.App.Prefs.ThinkingTags = normalizeTags(u.providerTags)
	u.App.Prefs.SyncLegacy()
	u.providerPageOpen = false
	u.providerErr = ""
	if err := u.App.SavePrefs(); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{Title: "供应商已保存", Description: "但写入配置文件失败: " + err.Error(), Type: feedback.ToastError})
		return
	}
	feedback.ShowToast(c, feedback.ToastProps{Title: "供应商已保存", Type: feedback.ToastSuccess})
}

func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// cloneProviders 深拷贝模型列表;取消编辑时不影响已保存的偏好。
func cloneProviders(in []app.Provider) []app.Provider {
	out := make([]app.Provider, 0, len(in))
	for _, p := range in {
		cp := p
		cp.Models = append([]app.ModelSpec(nil), p.Models...)
		out = append(out, cp)
	}
	return out
}

// confirmProviderDelete / confirmModelDelete 是删除的二次确认弹窗。
// 只有点「删除」才真的改列表。
func (u *UI) confirmProviderDelete(c *mui.Context) {
	if len(u.providerList) == 0 || u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
		u.providerDeleteUp = false
		return
	}
	p := u.providerList[u.providerIdx]
	name := p.Name
	if name == "" {
		name = "未命名供应商"
	}
	ok := kit.Modal(c, &u.providerDeleteUp, feedback.ModalProps{
		Title: "删除供应商", Width: 420, OkText: "删除", CancelText: "取消",
	}, func() {
		display.Text(c, "确定删除「"+name+"」?它的 "+strconv.Itoa(len(p.Models))+" 个模型配置会一起删除。",
			display.TextProps{Type: display.TextSecondary, FontSize: 13})
	})
	if ok {
		u.deleteProviderAt(u.providerIdx)
	}
}

func (u *UI) confirmModelDelete(c *mui.Context) {
	if len(u.providerList) == 0 || u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
		u.modelDeleteUp = false
		return
	}
	p := &u.providerList[u.providerIdx]
	if u.modelDeleteIdx < 0 || u.modelDeleteIdx >= len(p.Models) {
		u.modelDeleteUp = false
		return
	}
	name := p.Models[u.modelDeleteIdx].ID
	ok := kit.Modal(c, &u.modelDeleteUp, feedback.ModalProps{
		Title: "删除模型", Width: 400, OkText: "删除", CancelText: "取消",
	}, func() {
		display.Text(c, "确定从「"+p.Name+"」删除模型「"+name+"」?", display.TextProps{Type: display.TextSecondary, FontSize: 13})
	})
	if ok {
		u.deleteModelAt(u.modelDeleteIdx)
		u.modelDeleteIdx = -1
	}
}
