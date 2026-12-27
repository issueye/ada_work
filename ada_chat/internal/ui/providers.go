package ui

import (
	"net/url"
	"strconv"
	"strings"

	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"github.com/Cyenoch/mygoicons/lucide"
	"ada_chat/internal/lobe/theme"
	components "ada_chat/internal/onevra"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// —— 供应商管理:和常规设置一致的搜索型两栏 + 右侧[供应商信息][模型列表] ——

// providerNavWidth 比常规设置左栏略宽:供应商项多一行类型/模型数量副标题,
// 还要给当前供应商的星标留位置,176 会把「OpenAI 兼容 · 2 个模型」截断。
const providerNavWidth float32 = 220

// providerPageView 是供应商管理占用主区时的整页:与常规设置同样的 pageFrame +
// 固定页头,下面是搜索式供应商导航 + 当前供应商的只读明细。添加与修改供应商
// 都在独立弹窗里填写，确认后立即写入配置并生效；页头不再需要取消/保存按钮。
func (u *UI) providerPageView(c *mui.Context, tk *theme.Tokens) {
	// 搜索词非空时 Esc 先清空筛选；与常规设置页一致，再按一次才退出整页。
	// 编辑/删除弹窗开着时 Esc 归弹窗,不清词也不退出。
	if !u.providerEditor && !u.modelEditor && !u.providerDeleteUp && !u.modelDeleteUp &&
		strings.TrimSpace(u.providerQuery) != "" && c.Shortcut(0, mui.KeyEscape) {
		u.providerQuery = ""
		c.Invalidate()
	}
	if !u.providerEditor && !u.modelEditor && !u.providerDeleteUp && !u.modelDeleteUp && strings.TrimSpace(u.providerQuery) == "" &&
		c.Shortcut(0, mui.KeyEscape) {
		u.providerPageOpen = false
		c.Invalidate()
		return
	}
	u.pageFrame(c, tk, func() {
		u.pageHeader(c, tk, pageHeaderSpec{Title: "供应商", Actions: func() {
			// 与记忆、协作页、插件列表保持同一出口：明显的主色返回胶囊，
			// 不只依赖 Esc 或点侧栏其他项才能离开。
			if kit.BackButton(c, "返回对话").Clicked() {
				u.providerPageOpen = false
			}
		}})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		u.providerManager(c)
	})
	u.confirmProviderDelete(c)
	u.confirmModelDelete(c)
	u.providerEditorModal(c)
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
		Children(func() {
			mui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(mui.Stretch).Children(func() {
				u.providerSidebar(c, tk, visible)
				// 和常规设置一样的 1px 整高分格线，两边各留 16px。
				mui.Column(c).Width(1).Shrink(0).Background(tk.Border)
				mui.Scroll(c).Grow(1).Basis(0).Children(func() {
					// 右侧详情与左栏搜索同高起始：顶部留 12 DIP，右栏左右各 16 DIP、
					// 底部 12 DIP；分格线保持整高，不再让标题贴着页头分隔线。
					mui.Column(c).Padding(spaceXL, space2XL, spaceXL, space2XL).Gap(space2XL).Children(func() {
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
		return lucide.CPU()
	}
}

func (u *UI) providerSidebar(c *mui.Context, tk *theme.Tokens, visible []int) {
	// 宽度 220 的整高导航栏只负责上下留白。横向 12 DIP 统一交给三段自己处理：
	// 搜索行与底部计数用 PaddingX，列表则沿用 components.Sidebar 内置的 12 DIP。
	// 这样搜索区总宽（含 +）、选中项底色与计数圆点共用同一条左右对齐线，
	// 不会出现组件内置内边距叠加导致的「选中项比搜索框窄一圈、整体向右缩」。
	mui.Column(c).Width(providerNavWidth).Shrink(0).Gap(spaceLG).Padding(spaceXL, 0, spaceXL, 0).Children(func() {
		mui.Row(c).FillWidth().Gap(spaceSM).AlignItems(mui.Center).PaddingX(spaceXL).Children(func() {
			kit.Input(c, &u.providerQuery, field.InputProps{Placeholder: "搜索供应商", Prefix: lucide.Search()}).
				Label("搜索供应商").
				Grow(1).Basis(0).MinWidth(0)
			if kit.ActionIcon(c, lucide.Plus(), small("添加供应商")).Clicked() {
				u.openProviderEditor(-1)
			}
		})
		if len(visible) == 0 {
			mui.Column(c).Gap(spaceSM).Padding(space2XL, spaceXL, 0, spaceXL).Children(func() {
				mui.Icon(c, lucide.SearchX()).FontSize(22).TextColor(tk.TextTertiary)
				if strings.TrimSpace(u.providerQuery) != "" {
					mui.Text(c, "没有找到供应商").FontSize(fontLabel).FontWeight(500).TextColor(tk.TextSecondary)
					mui.Text(c, "换个关键词试试").FontSize(fontCaption).TextColor(tk.TextTertiary)
				} else {
					mui.Text(c, "还没有供应商").FontSize(fontLabel).FontWeight(500).TextColor(tk.TextSecondary)
					mui.Text(c, "点 + 添加第一个供应商").FontSize(fontCaption).TextColor(tk.TextTertiary)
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
							if selected {
								item.Background(tk.PrimaryBg)
							}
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
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Padding(0, spaceXL).Children(func() {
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
		icon, title, desc = lucide.CPU(), "还没有供应商", "点左侧 + 添加供应商，确认后立即保存并生效"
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
			kit.Text(c, "先添加一个供应商", display.TextProps{Type: display.TextSecondary, FontSize: 13})
		})
		return
	}
	p := &u.providerList[u.providerIdx]
	mui.Column(c).Gap(space2XL).Children(func() {
		mui.Row(c).FillWidth().AlignItems(mui.Start).Gap(spaceLG).Children(func() {
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsHeading(c, tk, providerIndexName(*p),
					providerSubtitle(*p)+"；修改会立即写入配置，新启动的机器人进程才会使用，已运行进程不受影响。")
			})
			if kit.Button(c, "修改供应商", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.openProviderEditor(u.providerIdx)
			}
		})
		onevraPageTabs(c, &u.providerTab, "供应商详情",
			[]*mui.SVG{lucide.Info(), lucide.CPU()},
			[]string{"供应商信息", "模型列表"})
		if u.providerTab == 1 {
			u.providerModelsPane(c, tk, p)
		} else {
			u.providerInfoPane(c, tk, p)
		}
	})
}

func (u *UI) providerInfoPane(c *mui.Context, tk *theme.Tokens, p *app.Provider) {
	mui.Column(c).Children(func() {
		// 这里只展示已经保存在当前草稿里的配置摘要，不再内嵌可编辑输入框。
		// 名称/类型/Endpoint/API Key 统一在「修改供应商」弹窗中编辑。
		settingsFieldRow(c, "名称", "在供应商列表里显示的名字", false, func() {
			mui.Text(c, providerIndexName(*p)).FontSize(fontBody).FontWeight(600).TextColor(tk.Text).Wrap()
		})
		settingsFieldRow(c, "类型", "跟随 preset 时由 agent.preset.json 决定；Replay 使用 preset 里的离线脚本，不会访问网络。", false, func() {
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
				mui.Icon(c, providerKindIcon(p.Kind)).FontSize(15).TextColor(tk.PrimaryText).Shrink(0)
				mui.Text(c, providerKindLabel(p.Kind)).FontSize(fontLabel).FontWeight(500).TextColor(tk.Text).Wrap()
			})
		})
		if p.Kind == "openai" || p.Kind == "" {
			settingsFieldRow(c, "Endpoint", "OpenAI 兼容接口的 /v1 地址；留空使用官方端点", false, func() {
				endpoint, muted := strings.TrimSpace(p.Endpoint), false
				if endpoint == "" {
					endpoint, muted = "使用官方端点", true
				}
				providerSummaryValue(c, tk, endpoint, muted)
			})
			settingsFieldRow(c, "API Key", "保存在本机 config.json；留空时读 ADA_LLM_API_KEY", false, func() {
				keyState, muted := "未设置（读取 ADA_LLM_API_KEY）", true
				if strings.TrimSpace(p.APIKey) != "" {
					keyState, muted = "已设置（隐藏显示）", false
				}
				providerSummaryValue(c, tk, keyState, muted)
			})
		}
		settingsFieldRow(c, "默认供应商", "新启动的机器人进程会使用这个供应商。", false, func() {
			mui.Row(c).FillWidth().Justify(mui.End).AlignItems(mui.Center).Children(func() {
				if p.ID == u.providerActive {
					kit.Tag(c, "当前供应商", display.TagProps{Variant: display.TagOutlined, Color: display.TagGreen, Size: theme.Small})
				} else if kit.Button(c, "设为当前供应商", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.updateProviders(c, "当前供应商已切换", func() {
						u.providerActive = p.ID
					})
				}
			})
		})
		settingsFieldRow(c, "移除供应商",
			"删除后立即生效：这个供应商和它的 "+strconv.Itoa(len(p.Models))+" 个模型会一起移除。", false, func() {
				mui.Row(c).FillWidth().Justify(mui.End).AlignItems(mui.Center).Children(func() {
					if kit.DangerButton(c, "删除供应商", theme.Small).Clicked() {
						u.providerDeleteUp = true
					}
				})
			})
	})
}

// providerSummaryValue 画供应商信息页的只读值。未配置的说明用三级文字色，
// 已有值用正文色；可换行，长 Endpoint 不会被输入框裁掉。
func providerSummaryValue(c *mui.Context, tk *theme.Tokens, value string, muted bool) {
	color := tk.Text
	if muted {
		color = tk.TextTertiary
	}
	mui.Text(c, value).FontSize(fontLabel).FontWeight(500).LineHeight(1.5).TextColor(color).Wrap()
}

func (u *UI) providerModelsPane(c *mui.Context, tk *theme.Tokens, p *app.Provider) {
	selectID := ""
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
				mui.Icon(c, lucide.CPU()).FontSize(24).TextColor(tk.TextTertiary)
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
					row.Background(tk.PrimaryFillQuaternary)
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
					selectID = m.ID
				}
				mui.Row(c).Gap(spaceSM).Shrink(0).AlignItems(mui.Center).Children(func() {
					currentModel := p.Model == m.ID
					starLabel := "设为当前模型"
					if currentModel {
						starLabel = "当前模型（已选中）"
					}
					star := kit.ActionIcon(c, lucide.Star(), action.ActionIconProps{Size: theme.Small, Title: starLabel, Active: currentModel})
					if currentModel {
						star.TextColor(tk.PrimaryText)
					}
					if star.Clicked() {
						selectID = m.ID
					}
					if kit.ActionIcon(c, lucide.Pencil(), small("编辑模型")).Clicked() {
						edit = i
					}
					if kit.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{Size: theme.Small, Title: "删除模型", Danger: true}).Clicked() {
						u.modelDeleteIdx = i
						u.modelDeleteUp = true
					}
				})
			})
		}
	})
	if edit >= 0 {
		u.openModelEditor(edit)
	}
	if selectID != "" && p.Model != selectID {
		id := selectID
		u.updateProviders(c, "当前模型已切换", func() {
			p.Model = id
		})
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
	if m.PriceInputPerM > 0 || m.PriceOutputPerM > 0 {
		parts = append(parts, "单价 $"+priceText(m.PriceInputPerM)+"/$"+priceText(m.PriceOutputPerM)+" 每百万")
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
	u.modelPriceIn = priceText(m.PriceInputPerM)
	u.modelPriceOut = priceText(m.PriceOutputPerM)
	u.modelPriceCache = priceText(m.PriceCacheReadPerM)
}

// priceText 把单价格式化成输入框文本:0 显示空(未配),其余去尾零。
func priceText(v float64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// parsePrice 接受空串(0=未配);负数与非数字给出可读错误。
func parsePrice(s string) (float64, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, ""
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, "必须是非负数字"
	}
	return v, ""
}

func intText(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// modelEditorModal 是添加/编辑模型的弹窗。字段仍沿用设置页的字段行样式，
// 但不再嵌在模型列表下面：页面很长时不用先滚到编辑器才能填参数；取消或 Esc
// 关闭弹窗不会退出供应商页，保存校验失败时弹窗保持打开并显示错误；保存成功
// 立即写入供应商配置并落盘，不再等待页头按钮。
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
		// 先保留修改前的候选列表；提交成功后再校验并持久化。若其它供应商
		// 配置导致落盘前校验失败，恢复列表并让弹窗保持打开以显示原因。
		prevList := cloneProviders(u.providerList)
		if !u.commitModel(p) {
			return
		}
		if msg := u.persistProviders(c, "模型已保存"); msg != "" {
			u.providerList = prevList
			u.modelEditor = true
			u.modelErr = msg
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "模型修改未生效", Description: msg, Type: feedback.ToastWarning,
			})
			c.Invalidate()
		}
	}
}

func (u *UI) modelEditorFields(c *mui.Context) {
	tk := theme.TokensOf(c)
	mui.Column(c).Children(func() {
		mui.Text(c, "保存后立即写入供应商配置；新启动的机器人进程才使用新参数，已运行进程不受影响。").
			FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextSecondary).Padding(0, 0, spaceSM, 0)
		settingsFieldRowSized(c, "模型 ID", "在 API 请求中使用的模型 ID；同一供应商下不能重复。", true, spaceXL, func() {
			kit.Input(c, &u.modelID, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "deepseek-chat",
			}).Label("模型 ID")
		})
		settingsFieldRowSized(c, "上下文长度", "上下文窗口的 token 数；0 或留空表示未知。", false, spaceXL, func() {
			kit.Input(c, &u.modelCtx, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "131072",
			}).Label("上下文长度")
		})
		settingsFieldRowSized(c, "最大输出", "单次回复的最大输出 token 数。", false, spaceXL, func() {
			kit.Input(c, &u.modelMax, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "8192",
			}).Label("最大输出")
		})
		settingsFieldRowSized(c, "摘要阈值", "上下文占用达到该百分比时触发摘要；0 或留空用默认。", false, spaceXL, func() {
			kit.Input(c, &u.modelSummary, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "80",
			}).Label("摘要阈值")
		})
		settingsFieldRowSized(c, "输入单价", "USD/百万 token；填了汇报才估算费用，留空不估。", false, spaceXL, func() {
			kit.Input(c, &u.modelPriceIn, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "如 0.5",
			}).Label("输入单价")
		})
		settingsFieldRowSized(c, "输出单价", "USD/百万 token；与输入单价一起决定费用估算。", false, spaceXL, func() {
			kit.Input(c, &u.modelPriceOut, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "如 1.5",
			}).Label("输出单价")
		})
		settingsFieldRowSized(c, "缓存读单价", "USD/百万 token；留空按输入单价计缓存命中部分。", false, spaceXL, func() {
			kit.Input(c, &u.modelPriceCache, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "如 0.05",
			}).Label("缓存读单价")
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
						kit.Input(c, &u.newTag, field.InputProps{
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

func (u *UI) commitModel(p *app.Provider) bool {
	id := strings.TrimSpace(u.modelID)
	if id == "" {
		u.modelErr = "模型 ID 不能为空"
		return false
	}
	for i := range p.Models {
		if p.Models[i].ID == id && i != u.modelEdit {
			u.modelErr = "已有同名模型: " + id
			return false
		}
	}
	ctx, err := parseOptional(u.modelCtx)
	if err != "" {
		u.modelErr = "上下文长度" + err
		return false
	}
	maxOut, err := parseOptional(u.modelMax)
	if err != "" {
		u.modelErr = "最大输出" + err
		return false
	}
	summary, err := parseOptional(u.modelSummary)
	if err != "" {
		u.modelErr = "摘要阈值" + err
		return false
	}
	priceIn, perr := parsePrice(u.modelPriceIn)
	if perr != "" {
		u.modelErr = "输入单价" + perr
		return false
	}
	priceOut, perr := parsePrice(u.modelPriceOut)
	if perr != "" {
		u.modelErr = "输出单价" + perr
		return false
	}
	priceCache, perr := parsePrice(u.modelPriceCache)
	if perr != "" {
		u.modelErr = "缓存读单价" + perr
		return false
	}
	m := app.ModelSpec{
		ID: id, ContextWindow: ctx, MaxOutput: maxOut,
		SummaryThreshold: summary, Thinking: strings.TrimSpace(u.modelThinking),
		PriceInputPerM: priceIn, PriceOutputPerM: priceOut, PriceCacheReadPerM: priceCache,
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
	return true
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

// openProviderEditor 打开添加/修改供应商的弹窗。新增从空白草稿开始（默认
// OpenAI 兼容）；修改复制所选供应商，包括它的模型列表与当前模型选择。
// 弹窗编辑的只是 providerDraft，取消、Esc 或校验失败都不会改动左侧列表。
func (u *UI) openProviderEditor(index int) {
	u.providerEditor = true
	u.providerEdit = -1
	u.providerDraftErr = ""
	u.showKey = false
	if index >= 0 && index < len(u.providerList) {
		u.providerEdit = index
		p := u.providerList[index]
		p.Models = append([]app.ModelSpec(nil), p.Models...)
		u.providerDraft = p
		return
	}
	u.providerDraft = app.Provider{Kind: "openai"}
}

func (u *UI) nextProviderID() string {
	id := "provider-" + strconv.Itoa(len(u.providerList)+1)
	for u.providerHasID(id) {
		id += "-x"
	}
	return id
}

// providerEditorModal 是添加/修改供应商基本信息的弹窗。确认立即校验、写入
// 配置并落盘，成功后关闭；失败保持打开并显示原因。
func (u *UI) providerEditorModal(c *mui.Context) {
	if !u.providerEditor {
		return
	}
	title := "添加供应商"
	if u.providerEdit >= 0 {
		title = "修改供应商"
	}
	okText := "确认添加"
	if u.providerEdit >= 0 {
		okText = "确认修改"
	}
	ok := kit.Modal(c, &u.providerEditor, feedback.ModalProps{
		Title: title, Width: 600, OkText: okText, CancelText: "取消编辑",
	}, func() {
		u.providerEditorFields(c)
	})
	if ok {
		u.commitProviderDraft(c)
	}
}

func (u *UI) providerEditorFields(c *mui.Context) {
	tk := theme.TokensOf(c)
	draft := &u.providerDraft
	mui.Column(c).Children(func() {
		mui.Text(c, "确认后立即写入配置并生效；新启动的机器人进程才会使用新配置，已运行进程不受影响。").
			FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextSecondary).Padding(0, 0, spaceSM, 0)
		settingsFieldRowSized(c, "名称", "在供应商列表里显示的名字", true, spaceXL, func() {
			kit.Input(c, &draft.Name, field.InputProps{
				Variant: field.InputOutlined, Placeholder: "例如：DeepSeek",
			}).Label("名称")
		})
		settingsFieldRowSized(c, "类型", "跟随 preset 时由 agent.preset.json 决定；Replay 使用 preset 里的离线脚本，不会访问网络。", false, spaceXL, func() {
			kit.Select(c, &draft.Kind, field.SelectProps{
				Variant: field.InputOutlined,
				Options: []field.SelectOption{
					{Value: "", Label: "跟随 preset"},
					{Value: "openai", Label: "OpenAI 兼容", Icon: lucide.Cloud()},
					{Value: "replay", Label: "Replay(离线脚本)", Icon: lucide.Play()},
				},
			}).Label("类型")
		})
		if draft.Kind == "openai" || draft.Kind == "" {
			settingsFieldRowSized(c, "Endpoint", "OpenAI 兼容接口的 /v1 地址；留空使用官方端点", false, spaceXL, func() {
				kit.Input(c, &draft.Endpoint, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "https://api.deepseek.com",
				}).Label("Endpoint")
			})
			settingsFieldRowSized(c, "API Key", "保存在本机 config.json；留空时读 ADA_LLM_API_KEY", false, spaceXL, func() {
				u.apiKeyInput(c, &draft.APIKey)
			})
		}
		if u.providerDraftErr != "" {
			mui.Text(c, u.providerDraftErr).FontSize(fontCaption).TextColor(tk.Error).Padding(spaceSM, 0)
		}
	})
}

// normalizeProviderDraft 清理输入并校验弹窗里的供应商基本信息；与整页保存
// 的规则一致：名称必填、类型合法、OpenAI 兼容的非空 Endpoint 必须是 http(s)。
func normalizeProviderDraft(p *app.Provider) string {
	p.Name = strings.TrimSpace(p.Name)
	p.Endpoint = strings.TrimSpace(p.Endpoint)
	p.APIKey = strings.TrimSpace(p.APIKey)
	if p.Name == "" {
		return "供应商名称不能为空"
	}
	switch p.Kind {
	case "", "openai", "replay":
	default:
		return "供应商类型未知"
	}
	if p.Kind == "openai" && p.Endpoint != "" {
		if parsed, err := url.Parse(p.Endpoint); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "Endpoint 必须是 http(s) 地址"
		}
	}
	return ""
}

// commitProviderDraft 在弹窗确认时校验并立即应用：新增分配到列表末尾并设为
// 当前供应商；修改保留模型、当前模型选择与 ID。写入成功后关闭弹窗；任何
// 一步失败都留在弹窗内显示错误，候选列表恢复原样。
func (u *UI) commitProviderDraft(c *mui.Context) {
	draft := u.providerDraft
	if msg := normalizeProviderDraft(&draft); msg != "" {
		u.providerDraftErr = msg
		return
	}
	if u.providerEdit >= 0 && u.providerEdit < len(u.providerList) {
		draft.ID = u.providerList[u.providerEdit].ID
		if draft.ID == "" {
			draft.ID = u.nextProviderID()
		}
		draft.Models = append([]app.ModelSpec(nil), u.providerList[u.providerEdit].Models...)
		draft.Model = u.providerList[u.providerEdit].Model
		edit := u.providerEdit
		if !u.updateProviders(c, "供应商已更新", func() {
			u.providerList[edit] = draft
			u.providerIdx = edit
			u.providerTab = 0
		}) {
			u.providerDraftErr, u.providerErr = u.providerErr, ""
			return
		}
	} else {
		draft.ID = u.nextProviderID()
		draft.Models = nil
		draft.Model = ""
		if !u.updateProviders(c, "供应商已添加", func() {
			u.providerList = append(u.providerList, draft)
			u.providerIdx = len(u.providerList) - 1
			u.providerActive = draft.ID
			u.providerTab = 0
			u.providerQuery = ""
		}) {
			u.providerDraftErr, u.providerErr = u.providerErr, ""
			return
		}
	}
	u.providerEditor = false
	u.providerEdit = -1
	u.providerDraftErr = ""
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
	if p.Model == removed.ID {
		p.Model = ""
		if len(p.Models) > 0 {
			p.Model = p.Models[0].ID
		}
	}
	if u.modelEdit == index {
		u.modelEditor = false
	}
}

// updateProviders 以「修改即生效」的方式执行一次供应商配置变更：先深拷贝
// 当前候选列表、当前供应商、标签与界面定位状态，再执行 mutate 并持久化。
// 若整份配置校验失败，恢复所有这些状态并给出可见提示，调用方的弹窗可保持
// 打开；成功时页面不退出，当前筛选/选中位置保持不变（新增会选中新供应商）。
func (u *UI) updateProviders(c *mui.Context, okTitle string, mutate func()) bool {
	prevList := cloneProviders(u.providerList)
	prevActive := u.providerActive
	prevTags := append([]string(nil), u.providerTags...)
	prevIdx, prevTab, prevQuery := u.providerIdx, u.providerTab, u.providerQuery
	prevModelEditor := u.modelEditor
	mutate()
	msg := u.persistProviders(c, okTitle)
	if msg == "" {
		u.providerErr = ""
		return true
	}
	u.providerList = prevList
	u.providerActive = prevActive
	u.providerTags = prevTags
	u.providerIdx, u.providerTab, u.providerQuery = prevIdx, prevTab, prevQuery
	u.modelEditor = prevModelEditor
	u.providerErr = msg
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "修改未生效", Description: msg, Type: feedback.ToastWarning,
	})
	c.Invalidate()
	return false
}

// persistProviders 校验整份供应商列表并立即写回偏好、落盘与同步旧单供应商
// 字段。返回非空字符串表示配置未通过校验（此时不改 App.Prefs）；磁盘写入
// 失败时内存中的新配置已生效，仅用错误 Toast 提示落盘失败。
func (u *UI) persistProviders(c *mui.Context, okTitle string) string {
	if len(u.providerList) == 0 {
		return "至少保留一个供应商"
	}
	for i := range u.providerList {
		p := &u.providerList[i]
		p.Name = strings.TrimSpace(p.Name)
		p.Endpoint = strings.TrimSpace(p.Endpoint)
		p.APIKey = strings.TrimSpace(p.APIKey)
		if p.Name == "" {
			return "第 " + strconv.Itoa(i+1) + " 个供应商缺少名称"
		}
		switch p.Kind {
		case "", "openai", "replay":
		default:
			return "供应商 " + p.Name + " 的类型未知"
		}
		if p.Kind == "openai" && p.Endpoint != "" {
			if parsed, err := url.Parse(p.Endpoint); err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				return "供应商 " + p.Name + " 的 Endpoint 必须是 http(s) 地址"
			}
		}
		for j := range p.Models {
			p.Models[j].ID = strings.TrimSpace(p.Models[j].ID)
			if p.Models[j].ID == "" {
				return "供应商 " + p.Name + " 有空模型 ID"
			}
		}
		if p.ID == "" {
			p.ID = "provider-" + strconv.Itoa(i+1)
		}
	}
	if !u.providerHasID(u.providerActive) {
		u.providerActive = u.providerList[0].ID
	}
	u.providerTags = normalizeTags(u.providerTags)
	u.App.Prefs.Providers = cloneProviders(u.providerList)
	u.App.Prefs.ActiveProvider = u.providerActive
	u.App.Prefs.ThinkingTags = append([]string(nil), u.providerTags...)
	u.App.Prefs.SyncLegacy()
	title := okTitle
	if title == "" {
		title = "供应商配置已更新"
	}
	if err := u.App.SavePrefs(); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: title, Description: "已生效，但写入配置文件失败: " + err.Error(), Type: feedback.ToastError,
		})
		return ""
	}
	feedback.ShowToast(c, feedback.ToastProps{Title: title, Type: feedback.ToastSuccess})
	return ""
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

// cloneProviders 深拷贝模型列表；弹窗取消与即时修改的失败回滚都以它保存快照。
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
// 只有点「删除」才移出配置，并在确认后立即落盘。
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
		kit.Text(c, "确定删除「"+name+"」?它的 "+strconv.Itoa(len(p.Models))+" 个模型配置会一起删除。",
			display.TextProps{Type: display.TextSecondary, FontSize: 13})
	})
	if ok {
		u.providerDeleteUp = false
		if len(u.providerList) <= 1 {
			msg := "至少保留一个供应商"
			u.providerErr = msg
			feedback.ShowToast(c, feedback.ToastProps{Title: "无法删除供应商", Description: msg, Type: feedback.ToastWarning})
			c.Invalidate()
			return
		}
		u.updateProviders(c, "供应商已删除", func() {
			u.deleteProviderAt(u.providerIdx)
		})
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
		kit.Text(c, "确定从「"+p.Name+"」删除模型「"+name+"」?", display.TextProps{Type: display.TextSecondary, FontSize: 13})
	})
	if ok {
		u.modelDeleteUp = false
		index := u.modelDeleteIdx
		u.modelDeleteIdx = -1
		u.updateProviders(c, "模型已删除", func() {
			u.deleteModelAt(index)
		})
	}
}
