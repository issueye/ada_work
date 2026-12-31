package ui

// 供应商页真保留式内容(批 E 第二轮):pageFrame 与编辑/删除弹窗
// 壳已迁(弹窗壳随 dialogs 批迁),页内两栏/详情/模型列表与
// 弹窗字段全部走快照+For。草稿归宿主 providerDraft/model* 字段,
// 输入信号写回,外部重置(打开编辑器)靠弹窗卸载重建草稿。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type providerSnapshot struct {
	Items      []providerItem
	EmptyTitle string
	EmptyDesc  string
	Count      string
	Detail     *providerDetailSnap
	Err        string
}

type providerItem struct {
	Index    int
	Name     string
	Subtitle string
	Kind     string
	Selected bool
	Active   bool
}

type providerDetailSnap struct {
	Index       int
	Name        string
	HeadingDesc string
	Tab         int
	Info        []providerInfoRow
	IsActive    bool
	Models      []providerModelItem
	ModelCount  int
}

type providerInfoRow struct {
	Label string
	Desc  string
	Value string
	Muted bool
	Kind  string // 非空时值前画类型图标
	Bold  bool
}

type providerModelItem struct {
	Index   int
	Title   string
	Summary string
	Current bool
}

type providerBridge struct {
	*rkit.Bridge[providerSnapshot]
	hostCtx   *hostui.Context
	rowBuilds int
}

func (u *UI) providerBridge() *providerBridge {
	if u.providerRetained == nil {
		u.providerRetained = &providerBridge{Bridge: rkit.NewBridge[providerSnapshot]()}
	}
	return u.providerRetained
}

// providerContentPush 帧内折算快照推桥(挂载见 providerMount)。
func (u *UI) providerContentPush(c *hostui.Context, tk *theme.Tokens) {
	br := u.providerBridge()
	br.hostCtx = c
	br.Push(u.providerSnapshotOf(), tk)
}

// providerMount 挂供应商页 retained 子树(pageFrame 壳内)。
func (u *UI) providerMount() {
	br := u.providerBridge()
	br.Builds++
	br.view(u)
}

func (u *UI) providerSnapshotOf() *providerSnapshot {
	visible := u.providerVisibleIndices()
	if len(visible) > 0 && !providerIndexContains(visible, u.providerIdx) {
		// 和常规设置的搜索一样:筛选把当前项藏掉时,跳到第一个可见结果。
		u.selectProvider(visible[0])
	}
	snap := &providerSnapshot{Err: u.providerErr}
	for _, idx := range visible {
		p := u.providerList[idx]
		snap.Items = append(snap.Items, providerItem{
			Index: idx, Name: providerIndexName(p), Subtitle: providerSubtitle(p),
			Kind: p.Kind, Selected: idx == u.providerIdx,
			Active: p.ID != "" && p.ID == u.providerActive,
		})
	}
	snap.Count = strconv.Itoa(len(u.providerList)) + " 个供应商"
	if strings.TrimSpace(u.providerQuery) != "" {
		snap.Count = strconv.Itoa(len(visible)) + " / " + snap.Count
	}
	if len(visible) == 0 {
		if strings.TrimSpace(u.providerQuery) != "" {
			snap.EmptyTitle = "没有找到匹配的供应商"
			snap.EmptyDesc = "换个关键词试试，例如「DeepSeek」「OpenAI」或模型 ID"
		} else {
			snap.EmptyTitle = "还没有供应商"
			snap.EmptyDesc = "点左侧 + 添加供应商，确认后立即保存并生效"
		}
		return snap
	}
	if len(u.providerList) == 0 || u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
		return snap
	}
	p := &u.providerList[u.providerIdx]
	d := &providerDetailSnap{
		Index: u.providerIdx, Name: providerIndexName(*p), Tab: u.providerTab,
		HeadingDesc: providerSubtitle(*p) + "；修改会立即写入配置，新启动的机器人进程才会使用，已运行进程不受影响。",
		IsActive:    p.ID == u.providerActive, ModelCount: len(p.Models),
	}
	d.Info = append(d.Info, providerInfoRow{
		Label: "名称", Desc: "在供应商列表里显示的名字", Value: providerIndexName(*p), Bold: true,
	})
	d.Info = append(d.Info, providerInfoRow{
		Label: "类型", Kind: p.Kind, Value: providerKindLabel(p.Kind),
		Desc: "跟随 preset 时由 agent.preset.json 决定；Replay 使用 preset 里的离线脚本，不会访问网络。",
	})
	if p.Kind == "openai" || p.Kind == "" {
		endpoint, muted := strings.TrimSpace(p.Endpoint), false
		if endpoint == "" {
			endpoint, muted = "使用官方端点", true
		}
		d.Info = append(d.Info, providerInfoRow{
			Label: "Endpoint", Value: endpoint, Muted: muted,
			Desc: "OpenAI 兼容接口的 /v1 地址；留空使用官方端点",
		})
		keyState, keyMuted := "未设置（读取 ADA_LLM_API_KEY）", true
		if strings.TrimSpace(p.APIKey) != "" {
			keyState, keyMuted = "已设置（隐藏显示）", false
		}
		d.Info = append(d.Info, providerInfoRow{
			Label: "API Key", Value: keyState, Muted: keyMuted,
			Desc: "保存在本机 config.json；留空时读 ADA_LLM_API_KEY",
		})
	}
	for i, m := range p.Models {
		title := m.ID
		if title == "" {
			title = "未命名模型"
		}
		d.Models = append(d.Models, providerModelItem{
			Index: i, Title: title, Summary: modelSummary(m), Current: p.Model == m.ID,
		})
	}
	snap.Detail = d
	return snap
}

func (br *providerBridge) view(u *UI) {
	tk := br.Tk
	query := ui.NewSignal(u.providerQuery)
	queryWritten := u.providerQuery
	ui.Watch(func() string { return u.providerQuery }, func(v, _ string) {
		// Esc 清词/新增后清词是外部改值:同步进草稿;自己打字
		// 写回的值不回灌,免得光标跳动。Watch 源读宿主字段不
		// 跟踪信号,靠快照变化触发重查——改读快照计数不可靠,
		// 这里用桥快照的 Count 作节拍。
		_ = br.Snap.Get()
		if v != queryWritten {
			queryWritten = v
			query.Set(v)
		}
	})
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill), s.Gap(spaceLG),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Align(s.Stretch)).Children(func() {
			br.sidebar(u, query, &queryWritten)
			ui.Column().Style(s.Width(1), s.NoShrink(true),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Border }))
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill),
					s.Padding(style.Pad(spaceXL+1, space2XL, spaceXL, space2XL))).Children(func() {
					ui.Show(func() bool {
						snap := br.Snap.Get()
						return snap != nil && snap.Detail == nil
					}, func() {
						ui.DynamicOn(func() string {
							if snap := br.Snap.Get(); snap != nil {
								return snap.EmptyTitle
							}
							return ""
						}, func(string) {
							snap := br.Snap.Peek()
							if snap == nil {
								return
							}
							icon := lucide.CPU()
							if strings.Contains(snap.EmptyTitle, "没有找到") {
								icon = lucide.SearchX()
							}
							ui.Column().Style(s.Align(s.Center), s.Gap(spaceLG),
								s.Width(s.Fill),
								s.Padding(style.Pad(space4XL, space2XL))).Children(func() {
								ui.Icon(icon).Style(s.Width(28), s.Height(28), s.NoShrink(true),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
								ui.Text(snap.EmptyTitle).Style(s.FontSize(fontBody),
									s.FontWeight(s.Weight(500)),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
								ui.Text(snap.EmptyDesc).Style(s.FontSize(fontCaption),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
							})
						})
					}, func() {
						br.detail(u)
					})
				})
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Err != ""
		}, func() {
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Err
				}
				return ""
			}).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
		})
	})
}

func (br *providerBridge) sidebar(u *UI, query *ui.Signal[string], queryWritten *string) {
	tk := br.Tk
	ui.Column().Style(
		s.Width(providerNavWidth), s.NoShrink(true), s.Gap(spaceLG),
		s.Padding(style.Pad(spaceXL, 0, spaceXL, 0)),
	).Children(func() {
		// 左内边距 +1:搜索框边框落在输入框本身后,左缘与下方
		// 供应商项(列表内边距多 1)对齐。
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center), s.Width(s.Fill),
			s.Padding(style.Pad(1, spaceXL, 0, spaceXL+1))).Children(func() {
			rkit.SearchInput(tk, query, "搜索供应商", "搜索供应商", func() {
				*queryWritten = query.Peek()
				u.providerQuery = *queryWritten
				br.hostCtx.Invalidate()
			})
			rkit.IconButton(tk, lucide.Plus(), "添加供应商", false, func() {
				u.openProviderEditor(-1)
				br.hostCtx.Invalidate()
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && len(snap.Items) == 0
		}, func() {
			ui.Column().Style(s.Gap(spaceSM),
				s.Padding(style.Pad(space2XL, spaceXL, 0, spaceXL))).Children(func() {
				ui.Icon(lucide.SearchX()).Style(s.Width(22), s.Height(22), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				ui.Text(func() string {
					if strings.TrimSpace(u.providerQuery) != "" {
						return "没有找到供应商"
					}
					return "还没有供应商"
				}).Style(s.FontSize(fontLabel), s.FontWeight(s.Weight(500)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				ui.Text(func() string {
					if strings.TrimSpace(u.providerQuery) != "" {
						return "换个关键词试试"
					}
					return "点 + 添加第一个供应商"
				}).Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		}, func() {
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(2), s.Width(s.Fill),
					s.Padding(style.Pad(8, 12, 8, 13)),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BgLayout }),
				).Children(func() {
					ui.Text("供应商").Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
						s.Padding(style.Pad(0, 8)),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					ui.For(func() []providerItem {
						if snap := br.Snap.Get(); snap != nil {
							return snap.Items
						}
						return nil
					}, func(it providerItem) int { return it.Index }, func(it providerItem) {
						br.sidebarItem(u, it)
					})
				})
			})
		})
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Padding(style.Pad(0, spaceXL))).Children(func() {
			ui.Box().Style(s.Width(spaceMD), s.Height(spaceMD), s.Radius(spaceMD/2),
				s.NoShrink(true),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Success }))
			ui.Text(func() string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Count
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	})
}

func (br *providerBridge) sidebarItem(u *UI, it providerItem) {
	br.rowBuilds++
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label(it.Name).AccessSelected(it.Selected).
		OnClick(func() {
			u.selectProvider(it.Index)
			br.hostCtx.Invalidate()
		}).Style(
		s.Gap(design.SpaceLG), s.Padding(style.Pad(6, 8)), s.Radius(6),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if it.Selected {
				return s.Of(s.Background(t.FillSecondary), s.TextColor(t.Text))
			}
			return s.Of(s.TextColor(t.Text),
				s.Hover(s.Background(t.FillTertiary)))
		}),
	).Children(func() {
		ui.Icon(providerKindIcon(it.Kind)).Style(s.Width(16), s.Height(16), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.TextColor(br.hostCtx.Theme().Accent)
			}))
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(it.Name).Style(s.FontSize(13), s.SingleLine(true))
			ui.Text(it.Subtitle).Style(s.FontSize(12), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		})
		if it.Selected && it.Active {
			ui.Icon(lucide.Star()).Style(s.Width(12), s.Height(12), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(br.hostCtx.Theme().Accent)
				}))
		}
	})
}

func (br *providerBridge) detail(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		snap := br.Snap.Get()
		if snap == nil || snap.Detail == nil {
			return ""
		}
		return strconv.Itoa(snap.Detail.Index) + "\x00" + snap.Detail.Name
	}, func(string) {
		snap := br.Snap.Peek()
		if snap == nil || snap.Detail == nil {
			return
		}
		d := snap.Detail
		ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceSM)).Children(func() {
					ui.Text(func() string {
						if snap := br.Snap.Get(); snap != nil && snap.Detail != nil {
							return snap.Detail.Name
						}
						return ""
					}).Style(s.FontSize(fontPage), s.FontWeight(s.Weight(700)),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text(func() string {
						if snap := br.Snap.Get(); snap != nil && snap.Detail != nil {
							return snap.Detail.HeadingDesc
						}
						return ""
					}).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
				})
				rkit.Button(tk, "修改供应商", rkit.BtnOutline, func() {
					u.openProviderEditor(u.providerIdx)
					br.hostCtx.Invalidate()
				})
			})
			rkit.PageTabs(tk, "供应商详情", func() []rkit.TabItem {
				tab := 0
				if snap := br.Snap.Get(); snap != nil && snap.Detail != nil {
					tab = snap.Detail.Tab
				}
				return []rkit.TabItem{
					{Value: "0", Label: "供应商信息", Icon: lucide.Info(), Selected: tab == 0},
					{Value: "1", Label: "模型列表", Icon: lucide.CPU(), Selected: tab == 1},
				}
			}, func(v string) {
				u.providerTab, _ = strconv.Atoi(v)
				br.hostCtx.Invalidate()
			})
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.Detail != nil && snap.Detail.Tab == 1
			}, func() {
				br.modelsPane(u)
			}, func() {
				br.infoPane(u, d)
			})
		})
	})
}

func (br *providerBridge) infoPane(u *UI, d *providerDetailSnap) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.For(func() []providerInfoRow {
			if snap := br.Snap.Get(); snap != nil && snap.Detail != nil {
				return snap.Detail.Info
			}
			return nil
		}, func(r providerInfoRow) string { return r.Label }, func(r providerInfoRow) {
			rkit.FieldRow(tk, r.Label, r.Desc, false, func() {
				ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
					if r.Label == "类型" {
						ui.Icon(providerKindIcon(r.Kind)).Style(
							s.Width(15), s.Height(15), s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
					}
					weight := s.Weight(500)
					if r.Bold {
						weight = s.Weight(600)
					}
					size := float32(fontLabel)
					if r.Bold {
						size = fontBody
					}
					ui.Text(r.Value).Style(s.FontSize(size), s.FontWeight(weight),
						s.LineHeight(1.5),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							if r.Muted {
								return s.TextColor(t.TextTertiary)
							}
							return s.TextColor(t.Text)
						}))
				})
			})
		})
		rkit.FieldRow(tk, "默认供应商", "新启动的机器人进程会使用这个供应商。", false, func() {
			ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.Detail != nil && snap.Detail.IsActive
				}, func(active bool) {
					if active {
						rkit.Tag(tk, "当前供应商", rkit.TagSuccess)
					} else {
						rkit.Button(tk, "设为当前供应商", rkit.BtnOutline, func() {
							if u.providerIdx >= 0 && u.providerIdx < len(u.providerList) {
								id := u.providerList[u.providerIdx].ID
								u.updateProviders(br.hostCtx, "当前供应商已切换", func() {
									u.providerActive = id
								})
							}
							br.hostCtx.Invalidate()
						})
					}
				})
			})
		})
		rkit.FieldRow(tk, "移除供应商",
			"删除后立即生效：这个供应商和它的 "+strconv.Itoa(d.ModelCount)+" 个模型会一起移除。", false, func() {
				ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					dangerButton(tk, "删除供应商", func() {
						u.providerDeleteUp = true
						br.hostCtx.Invalidate()
					})
				})
			})
	})
}

func (br *providerBridge) modelsPane(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		rkit.FieldRow(tk, "模型", "配置每个模型的上下文长度、最大输出、摘要阈值与思考级别。", false, func() {
			ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				rkit.Button(tk, "添加模型", rkit.BtnOutline, func() {
					u.openModelEditor(-1)
					br.hostCtx.Invalidate()
				})
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.Detail != nil && len(snap.Detail.Models) == 0
		}, func() {
			ui.Column().Style(s.Align(s.Center), s.Gap(spaceSM), s.Width(s.Fill),
				s.Padding(style.Pad(space4XL, space2XL))).Children(func() {
				ui.Icon(lucide.CPU()).Style(s.Width(24), s.Height(24), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				ui.Text("还没有模型").Style(s.FontSize(fontBody), s.FontWeight(s.Weight(500)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text("点上面的「添加模型」添加第一个").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
		})
		pagedFor(tk, 100, func() []providerModelItem {
			if snap := br.Snap.Get(); snap != nil && snap.Detail != nil {
				return snap.Detail.Models
			}
			return nil
		}, func(m providerModelItem) string { return strconv.Itoa(m.Index) + "\x00" + m.Title },
			func(m providerModelItem) {
				br.modelRow(u, m)
			})
	})
}

func (br *providerBridge) modelRow(u *UI, m providerModelItem) {
	tk := br.Tk
	selectModel := func() {
		if u.providerIdx < 0 || u.providerIdx >= len(u.providerList) {
			return
		}
		p := &u.providerList[u.providerIdx]
		if m.Index < 0 || m.Index >= len(p.Models) {
			return
		}
		id := p.Models[m.Index].ID
		if p.Model != id {
			u.updateProviders(br.hostCtx, "当前模型已切换", func() {
				p.Model = id
			})
		}
		br.hostCtx.Invalidate()
	}
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center), s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		rkit.FocusRing(ui.ButtonBase()).Label(m.Title).OnClick(selectModel).Style(
			s.Gap(spaceLG), s.Padding(style.Pad(space2XL, 0)),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
			s.Grow(1), s.MinWidth(0), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Radius(t.BorderRadiusSM),
					s.Hover(s.Background(t.FillTertiary)))
			}),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
				s.Align(s.Start)).Children(func() {
				ui.Text(m.Title).Style(s.FontSize(fontBody), s.FontWeight(s.Weight(500)),
					s.SingleLine(true), s.TextAlign(s.Start),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(m.Summary).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
					s.SingleLine(true), s.TextAlign(s.Start),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
			})
		})
		ui.Row().Style(s.Gap(spaceSM), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			starLabel := "设为当前模型"
			if m.Current {
				starLabel = "当前模型（已选中）"
			}
			rkit.IconButton(tk, lucide.Star(), starLabel, false, selectModel)
			rkit.IconButton(tk, lucide.Pencil(), "编辑模型", false, func() {
				u.openModelEditor(m.Index)
				br.hostCtx.Invalidate()
			})
			rkit.IconButton(tk, lucide.Trash2(), "删除模型", true, func() {
				u.modelDeleteIdx = m.Index
				u.modelDeleteUp = true
				br.hostCtx.Invalidate()
			})
		})
	})
}

// dangerButton 是 kit.DangerButton 的 retained 形态:危险描边钮。
func dangerButton(tk *ui.Signal[*theme.Tokens], label string, onClick func()) {
	rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(onClick).Style(
		s.Height(28), s.PaddingX(10), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Background(t.BgLayout), s.TextColor(t.Error),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.ErrorBorder),
				s.BorderStyle(s.Solid),
				s.Hover(s.Background(t.ErrorBg)),
			)
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
	})
}

// draftField 是弹窗字段的草稿信号+外部同步:打开编辑器时宿主字段
// 已重置,弹窗卸载重建草稿;同一挂载期内外部改值经 Watch 同步,
// 自己打字写回不回灌。
type draftField struct {
	draft   *ui.Signal[string]
	written string
}

func newDraftField(initial string, value func() string) *draftField {
	d := &draftField{draft: ui.NewSignal(initial), written: initial}
	ui.Watch(value, func(v, _ string) {
		if v != d.written {
			d.written = v
			d.draft.Set(v)
		}
	})
	return d
}

func (d *draftField) input(tk *ui.Signal[*theme.Tokens], label, placeholder string, set func(string), invalidate func()) {
	rkit.Input(tk, d.draft, label, placeholder, func() {
		d.written = d.draft.Peek()
		set(d.written)
		invalidate()
	})
}

// inputSubmit 同 input,Enter 触发 onSubmit(发送类单行框)。
// 提交前先把编辑器现文本写回宿主字段,免得 Enter 抢在
// OnChange 前读到旧草稿。
func (d *draftField) inputSubmit(tk *ui.Signal[*theme.Tokens], label, placeholder string, set func(string), invalidate, onSubmit func()) {
	rkit.InputSubmit(tk, d.draft, label, placeholder, func() {
		d.written = d.draft.Peek()
		set(d.written)
		invalidate()
	}, func() {
		d.written = d.draft.Peek()
		set(d.written)
		onSubmit()
	})
}
