package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

// catBadge is a category's mark: a rounded square of its color, with the
// first character of its name.
func catBadge(c *ui.Context, cat category, size float32) {
	ui.Box(c).Size(size, size).Radius(size * 0.28).Background(cat.Color.Alpha(0.16)).Center().Children(func() {
		ui.Text(c, string([]rune(cat.Name)[0])).FontSize(size * 0.42).Bold().TextColor(cat.Color)
	})
}

// textButton is a small label that acts as a button, as "Cancel" in a sheet.
func textButton(c *ui.Context, label string, color ui.Color) bool {
	e := ui.Row(c).Padding(6, 10).Radius(8).Role(ui.RoleButton).Label(label)
	e.Children(func() { ui.Text(c, label).FontSize(15).TextColor(color) })
	return e.Clicked()
}

// buttonRow is a row of a list that does something, in a color of its own.
func buttonRow(c *ui.Context, title, subtitle string, color ui.Color) bool {
	t := c.Theme()
	row := ui.Row(c).FillWidth().MinHeight(52).AlignItems(ui.Center).Padding(10, 16).Gap(8).Role(ui.RoleButton).Label(title)
	if row.Pressed() {
		row.Background(t.SurfacePressed)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, title).TextColor(color)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(13).TextColor(t.TextMuted)
			}
		})
		ui.Text(c, "›").FontSize(20).TextColor(t.TextMuted)
	})
	return row.Clicked()
}

// summaryCard is what the month spent, over what it may.
func (a *app) summaryCard(c *ui.Context) {
	spent := a.monthSpent()
	frac := float32(spent) / float32(budgetCents)
	card := ui.Column(c).FillWidth().Radius(20).Padding(20).Gap(2).
		Gradient(ui.Hex("#6366f1"), ui.Hex("#0ea5e9"), 20)
	card.Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, "本月支出").FontSize(13).TextColor(ui.RGBA(255, 255, 255, 0.85))
			ui.Spacer(c)
			ui.Text(c, time.Now().Format("1月")).FontSize(13).TextColor(ui.RGBA(255, 255, 255, 0.85))
		})
		ui.Text(c, money(spent)).FontSize(34).Bold().TextColor(ui.RGB(255, 255, 255))
		bar := ui.Box(c).FillWidth().Height(6).Radius(3).Background(ui.RGBA(255, 255, 255, 0.25)).
			Margin(14, 0, 8, 0)
		bar.Children(func() {
			p := bar.Animate("spent", min(frac, 1), 500*time.Millisecond)
			ui.Box(c).WidthPercent(max(2, p*100)).Height(6).Radius(3).Background(ui.RGB(255, 255, 255))
		})
		left := budgetCents - spent
		note := fmt.Sprintf("预算 %s · 还能花 %s", money(budgetCents), money(left))
		if left < 0 {
			note = fmt.Sprintf("预算 %s · 超了 %s", money(budgetCents), money(-left))
		}
		ui.Text(c, note).FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.85))
	})
}

// entryRow is one line of the ledger: swipe it away to delete it, tap it
// to see what it was.
func (a *app) entryRow(c *ui.Context, e entry) {
	cat := a.categoryAt(e.Cat)
	sub := cat.Name + " · " + e.At.Format("15:04")
	if e.Note == cat.Name {
		sub = e.At.Format("15:04")
	}
	row := mobile.SwipeRow(c.Key(e.ID), nil, mobile.SwipeOptions{
		Trailing: []mobile.SwipeAction{{
			Label:       "删除",
			Destructive: true,
			OnTap: func() {
				a.remove(e.ID)
				a.tap(mygo.Haptics.Medium)
			},
		}},
	}, func() {
		listRow := mobile.ListRow(c, mobile.RowOptions{
			Title:    e.Note,
			Subtitle: sub,
			Leading:  func() { catBadge(c, cat, 38) },
			Trailing: func() { ui.Text(c, money(e.Cents)).FontSize(16).FontWeight(600) },
		})
		if listRow.Clicked() {
			a.detailID = e.ID
			a.detailOpen = true
			a.tap(mygo.Haptics.Light)
		}
	})
	_ = row
}

func (a *app) ledgerScreen(c *ui.Context) {
	t := c.Theme()
	sc := ui.Scroll(c).Fill()
	sc.Children(func() {
		ui.Column(c).Padding(0, 0, 100, 0).Gap(18).Children(func() {
			ui.Column(c).PaddingX(16).Margin(4, 0, 0, 0).Children(func() { a.summaryCard(c) })
			if len(a.entries) == 0 {
				a.emptyLedger(c)
			}
			for _, g := range a.dayGroups() {
				g := g
				ui.Column(c).FillWidth().Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, 16).Gap(8).Children(func() {
						ui.Text(c, g.Label).FontSize(13).FontWeight(600).TextColor(t.TextMuted)
						ui.Spacer(c)
						ui.Text(c, money(g.Cents)).FontSize(13).TextColor(t.TextMuted)
					})
					ui.Column(c).FillWidth().Children(func() {
						for i := range g.Entries {
							if i > 0 {
								ui.Divider(c)
							}
							a.entryRow(c, g.Entries[i])
						}
					})
				})
			}
			ui.Text(c, "向左滑动一行可以删除，轻点一行看详情。").
				FontSize(12).TextColor(t.TextMuted).PaddingX(16).Margin(0, 0, 8, 0)
		})
	})
	ui.Box(c).Absolute().Right(20).Bottom(28).Children(func() {
		if mobile.FloatingButton(c, "记一笔", plusIcon).Clicked() {
			a.openAdd()
		}
	})
}

func (a *app) emptyLedger(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Padding(24, 16, 8, 16).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Box(c).Size(64, 64).Radius(32).Background(t.Surface).Center().Children(func() {
			ui.Text(c, "¥").FontSize(26).Bold().TextColor(t.TextMuted)
		})
		ui.Text(c, "还没有记录").FontSize(16).Bold()
		ui.Text(c, "点右下角的 + 记下第一笔").FontSize(13).TextColor(t.TextMuted)
	})
}

// weekCard draws the last seven days as bars, today in the accent.
func (a *app) weekCard(c *ui.Context) {
	t := c.Theme()
	week := a.lastWeek()
	var total int64
	peak := int64(1)
	for _, d := range week {
		total += d.Cents
		if d.Cents > peak {
			peak = d.Cents
		}
	}
	card := ui.Column(c).FillWidth().Background(t.Surface).Radius(16).Padding(16).Gap(6)
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "近 7 天").FontSize(15).Bold()
			ui.Spacer(c)
			ui.Textf(c, "%d 笔记录", a.weekEntryCount()).FontSize(13).TextColor(t.TextMuted)
		})
		ui.Text(c, money(total)).FontSize(26).Bold().Margin(0, 0, 6, 0)
		chart := ui.Box(c).FillWidth().Height(120)
		chart.Draw(func(p *ui.Painter, r ui.Rect) {
			n := len(week)
			if n == 0 || r.W <= 0 {
				return
			}
			slot := r.W / float32(n)
			bw := slot * 0.44
			for i, d := range week {
				x := r.X + slot*float32(i) + (slot-bw)/2
				p.Fill(ui.Rect{X: x, Y: r.Y, W: bw, H: r.H}, t.Border.Alpha(0.3), bw/2)
				if d.Cents <= 0 {
					continue
				}
				h := r.H * float32(d.Cents) / float32(peak)
				h = max(h, 8)
				col := t.Accent.Alpha(0.5)
				if i == n-1 {
					col = t.Accent
				}
				p.Fill(ui.Rect{X: x, Y: r.Y + r.H - h, W: bw, H: h}, col, bw/2)
			}
		})
		ui.Row(c).FillWidth().Children(func() {
			for i, d := range week {
				col := t.TextMuted
				if i == len(week)-1 {
					col = t.Text
				}
				ui.Text(c, d.Label).FontSize(12).TextColor(col).Grow(1).Basis(0).TextAlign(ui.Center)
			}
		})
	})
}

// catCard ranks what the categories took this month.
func (a *app) catCard(c *ui.Context) {
	t := c.Theme()
	totals := a.categoryTotals()
	var total int64
	for _, ct := range totals {
		total += ct.Cents
	}
	card := ui.Column(c).FillWidth().Background(t.Surface).Radius(16).Padding(16).Gap(14)
	card.Children(func() {
		ui.Text(c, "分类").FontSize(15).Bold()
		if total == 0 {
			ui.Text(c, "还没有记录，记一笔试试").FontSize(13).TextColor(t.TextMuted)
			return
		}
		for _, ct := range totals {
			ct := ct
			if ct.Cents == 0 {
				continue
			}
			share := float32(ct.Cents) / float32(total)
			ui.Column(c).FillWidth().Gap(7).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Box(c).Size(8, 8).Radius(4).Background(ct.Cat.Color)
					ui.Text(c, ct.Cat.Name).FontSize(14)
					ui.Spacer(c)
					ui.Text(c, money(ct.Cents)).FontSize(14).FontWeight(600)
					ui.Textf(c, "%.0f%%", share*100).FontSize(12).TextColor(t.TextMuted).Width(38).TextAlign(ui.End)
				})
				track := ui.Box(c).FillWidth().Height(4).Radius(2).Background(t.Border.Alpha(0.5))
				track.Children(func() {
					w := track.Animate(ct.Cat.Name, share, 450*time.Millisecond)
					ui.Box(c).WidthPercent(max(1, w*100)).Height(4).Radius(2).Background(ct.Cat.Color)
				})
			})
		}
	})
}

func (a *app) statsScreen(c *ui.Context) {
	t := c.Theme()
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(16, 16, 40, 16).Gap(16).Children(func() {
			a.weekCard(c)
			a.catCard(c)
			var avg int64
			if n := len(a.monthEntries()); n > 0 {
				avg = a.monthSpent() / int64(n)
			}
			ui.Textf(c, "本月平均每笔 %s。", money(avg)).FontSize(12).TextColor(t.TextMuted).PaddingX(4)
		})
	})
}

// stat is one number of the profile card.
func stat(c *ui.Context, value, label string) {
	ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
		ui.Text(c, value).FontSize(18).Bold()
		ui.Text(c, label).FontSize(12).TextColor(c.Theme().TextMuted)
	})
}

func (a *app) meScreen(c *ui.Context) {
	t := c.Theme()
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(16, 16, 40, 16).Gap(18).Children(func() {
			// Who the ledger belongs to.
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Box(c).Size(58, 58).Radius(29).Center().
					Gradient(ui.Hex("#8b5cf6"), ui.Hex("#ec4899"), 30).Children(func() {
					ui.Text(c, "样").FontSize(24).Bold().TextColor(ui.RGB(255, 255, 255))
				})
				ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
					ui.Text(c, "小样").FontSize(20).Bold()
					ui.Text(c, "本地示例 · 数据只在这台设备上").FontSize(12).TextColor(t.TextMuted)
				})
			})
			n := len(a.monthEntries())
			ui.Row(c).FillWidth().Background(t.Surface).Radius(16).Padding(16).Children(func() {
				stat(c, money(a.monthSpent()), "本月支出")
				stat(c, fmt.Sprintf("%d", n), "本月笔数")
				avg := int64(0)
				if n > 0 {
					avg = a.monthSpent() / int64(n)
				}
				stat(c, money(avg), "平均每笔")
			})

			a.netSection(c)

			look := []string{"跟随系统", "浅色", "深色"}
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, "外观").FontSize(13).TextColor(t.TextMuted).PaddingX(4)
				ui.Column(c).FillWidth().Background(t.Surface).Radius(12).Clip().Children(func() {
					for i, name := range look {
						i, name := i, name
						if i > 0 {
							ui.Divider(c)
						}
						row := mobile.ListRow(c.Key(i), mobile.RowOptions{
							Title: name,
							Trailing: func() {
								if a.appearance == i {
									ui.Text(c, "✓").FontSize(17).Bold().TextColor(t.Accent)
								}
							},
						})
						if row.Clicked() {
							a.appearance = i
							a.tap(mygo.Haptics.Selection)
						}
					}
				})
			})

			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, "数据").FontSize(13).TextColor(t.TextMuted).PaddingX(4)
				ui.Column(c).FillWidth().Background(t.Surface).Radius(12).Clip().Children(func() {
					if buttonRow(c, "恢复示例数据", "十笔过去一周的记录", t.Text) {
						a.confirmReset = true
					}
					ui.Divider(c)
					if buttonRow(c, "清空记录", "删除这台设备上的全部数据", t.Danger) {
						a.confirmClear = true
					}
				})
			})

			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, "关于").FontSize(13).TextColor(t.TextMuted).PaddingX(4)
				ui.Column(c).FillWidth().Background(t.Surface).Radius(12).Children(func() {
					mobile.ListRow(c.Key("v"), mobile.RowOptions{Title: "版本", Subtitle: "0.1.0 · MyGo " + mygo.Version})
					ui.Divider(c)
					mobile.ListRow(c.Key("draw"), mobile.RowOptions{Title: "绘制方式", Subtitle: "Go 写的原生界面，由 GPU 绘制"})
				})
			})
			ui.Text(c, "小样 · 一个用 Go 写的安卓示例").FontSize(12).TextColor(t.TextMuted).PaddingX(4)
		})
	})
}

func (a *app) openAdd() {
	a.amount, a.note, a.cat = "", "", 0
	a.addOpen = true
	a.tap(mygo.Haptics.Light)
}

func (a *app) addSheet(c *ui.Context) {
	t := c.Theme()
	mobile.Sheet(c, &a.addOpen, mobile.SheetOptions{Detents: []float32{0.58}, Label: "记一笔"}, func() {
		ui.Column(c).Grow(1).Basis(0).Padding(20, 20, 24, 20).Gap(14).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "记一笔").FontSize(22).Bold()
				ui.Spacer(c)
				if textButton(c, "取消", t.TextMuted) {
					a.addOpen = false
				}
			})
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "金额").FontSize(12).TextColor(t.TextMuted)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Text(c, "¥").FontSize(26).Bold().TextColor(t.TextMuted)
					ui.TextInput(c, &a.amount).Label("金额").Placeholder("0.00").FontSize(27).FontWeight(600).
						FillWidth().Keyboard(ui.KeyboardDecimal).ReturnKey(ui.ReturnDone)
				})
			})
			ui.TextInput(c, &a.note).Label("备注").Placeholder("备注，比如“午饭 · 牛肉面”").FillWidth()
			ui.Column(c).Gap(8).Children(func() {
				ui.Text(c, "分类").FontSize(12).TextColor(t.TextMuted)
				ui.ScrollHorizontal(c).FillWidth().Children(func() {
					ui.Row(c).Gap(8).Children(func() {
						for i, cat := range categories {
							i, cat := i, cat
							selected := a.cat == i
							bg := t.Surface
							fg := t.Text
							if selected {
								bg = cat.Color
								fg = ui.RGB(255, 255, 255)
							}
							chip := ui.Row(c.Key(i)).Padding(0, 16).Height(38).Radius(19).AlignItems(ui.Center).Background(bg).
								Role(ui.RoleButton).Label(cat.Name)
							chip.Children(func() { ui.Text(c, cat.Name).FontSize(14).TextColor(fg) })
							if chip.Clicked() {
								a.cat = i
								a.tap(mygo.Haptics.Selection)
							}
						}
					})
				})
			})
			ui.Spacer(c)
			cents, ok := parseMoney(a.amount)
			save := ui.PrimaryButton(c, "保存")
			save.FillWidth().Height(48).Radius(12).Disabled(!ok)
			if save.Clicked() {
				a.commitAdd(cents)
			}
			if !ok && a.amount != "" {
				ui.Text(c, "金额要是一个大于 0 的数字").FontSize(12).TextColor(t.TextMuted)
			}
		})
	})
}

func (a *app) commitAdd(cents int64) {
	note := strings.TrimSpace(a.note)
	if note == "" {
		note = a.categoryAt(a.cat).Name
	}
	a.add(entry{Note: note, Cents: cents, Cat: a.cat, At: time.Now()})
	a.addOpen = false
	a.amount, a.note, a.cat = "", "", 0
	a.tap(mygo.Haptics.Success)
}

func (a *app) detailSheet(c *ui.Context) {
	t := c.Theme()
	mobile.Sheet(c, &a.detailOpen, mobile.SheetOptions{Detents: []float32{0.42}, Label: "这条记录"}, func() {
		e, ok := a.findEntry(a.detailID)
		if !ok {
			return
		}
		cat := a.categoryAt(e.Cat)
		ui.Column(c).Grow(1).Basis(0).Padding(20, 20, 28, 20).Gap(14).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				catBadge(c, cat, 46)
				ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
					ui.Text(c, cat.Name+" · "+dayLabel(e.At)).FontSize(13).TextColor(t.TextMuted)
					ui.Text(c, e.Note).FontSize(17).Bold()
				})
			})
			ui.Text(c, money(e.Cents)).FontSize(34).Bold()
			ui.Text(c, e.At.Format("2006年1月2日 15:04")).FontSize(13).TextColor(t.TextMuted)
			ui.Divider(c)
			if buttonRow(c, "删除这条记录", "", t.Danger) {
				a.remove(e.ID)
				a.detailOpen = false
				a.tap(mygo.Haptics.Warning)
			}
			if ui.Button(c, "关闭").FillWidth().Height(44).Clicked() {
				a.detailOpen = false
			}
		})
	})
}

func (a *app) confirmSheet(c *ui.Context, open *bool, title, message, action string, fn func()) {
	mobile.ActionSheet(c, open, mobile.ActionSheetOptions{Title: title, Message: message},
		mobile.Action{Label: action, Destructive: true, OnTap: func() {
			fn()
			a.tap(mygo.Haptics.Warning)
		}},
	)
}

// netSection is the network test of 我的: what the system says, and a way to
// ask three hosts whether the app can reach them.
func (a *app) netSection(c *ui.Context) {
	t := c.Theme()
	status := "未知"
	if a.net.known {
		switch {
		case !a.net.online:
			status = "离线"
		case a.net.metered:
			status = "在线 · 按流量计费"
		default:
			status = "在线 · 不计量"
		}
	}
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, "网络").FontSize(13).TextColor(t.TextMuted).PaddingX(4)
		ui.Column(c).FillWidth().Background(t.Surface).Radius(12).Clip().Children(func() {
			mobile.ListRow(c.Key("state"), mobile.RowOptions{Title: "网络状态", Subtitle: status})
			ui.Divider(c)
			ok := 0
			for _, r := range a.net.results {
				if r.OK {
					ok++
				}
			}
			subtitle := "3 个 HTTPS 请求，看状态码与耗时"
			action := "开始"
			if len(a.net.results) > 0 {
				subtitle = fmt.Sprintf("上次 %d/%d 成功 · %s", ok, len(a.net.results), a.net.at.Format("15:04:05"))
				action = "重测"
			}
			row := mobile.ListRow(c.Key("probe"), mobile.RowOptions{
				Title:    "测试网络访问",
				Subtitle: subtitle,
				Trailing: func() {
					if a.net.running {
						ui.Spinner(c).Size(18, 18)
						return
					}
					ui.Text(c, action).FontSize(14).TextColor(t.Accent)
				},
			})
			if row.Clicked() && !a.net.running {
				a.testNetwork()
			}
		})
	})
	a.netResults(c)
}

// netResults lists what each probe answered, or the one cause of its failure.
func (a *app) netResults(c *ui.Context) {
	t := c.Theme()
	if len(a.net.results) == 0 {
		return
	}
	card := ui.Column(c).FillWidth().Background(t.Surface).Radius(12).Padding(12, 14).Gap(8)
	card.Children(func() {
		for i, r := range a.net.results {
			r := r
			color := t.Success
			if !r.OK {
				color = t.Danger
			}
			ui.Column(c.Key(i)).FillWidth().Gap(2).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Box(c).Size(8, 8).Radius(4).Background(color)
					ui.Text(c, r.Name).FontSize(14).FontWeight(600)
					ui.Spacer(c)
					if r.OK {
						ui.Textf(c, "%d · %d ms", r.Status, r.Latency.Milliseconds()).
							FontSize(13).TextColor(t.TextMuted)
					} else {
						ui.Text(c, "失败").FontSize(13).TextColor(t.Danger)
					}
				})
				line := r.Detail
				if !r.OK {
					line = r.Err
				}
				if line != "" {
					ui.Text(c, line).FontSize(12).TextColor(t.TextMuted).MaxLines(2)
				}
			})
		}
	})
}
