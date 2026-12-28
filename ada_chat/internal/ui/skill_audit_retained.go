package ui

// 技能自检对话框真保留式内容(批 E)。弹窗壳仍是 mui ModalTall;
// 报告/发现/处理/归档走快照+For。设置页摘要 mui 版随设置批次迁。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type skillAuditSnapshot struct {
	BotID      int
	HasBot     bool
	Busy       bool
	Notice     string
	ConfigNote string
	HasReport  bool
	ReportHead string
	Origins    string
	ReportMeta string
	Findings   []skillFindingItem
	Actions    []skillActionItem
	Skipped    []string
	Archives   []skillArchiveItem
}

type skillFindingItem struct {
	Key    string
	Kind   string
	Label  string
	Auto   bool
	IDs    string
	Reason string
}

type skillActionItem struct {
	Key    string
	Text   string
	Reason string
}

type skillArchiveItem struct {
	ID          string
	Archive     string
	Name        string
	Meta        string
	Description string
	Confirm     bool
}

type skillAuditBridge struct {
	*rkit.Bridge[skillAuditSnapshot]
	muiCtx    *mui.Context
	rowBuilds int
}

func (u *UI) skillAuditBridge() *skillAuditBridge {
	if u.skillAuditRetained == nil {
		u.skillAuditRetained = &skillAuditBridge{Bridge: rkit.NewBridge[skillAuditSnapshot]()}
	}
	return u.skillAuditRetained
}

func (u *UI) skillAuditContentView(c *mui.Context, tk *theme.Tokens) {
	br := u.skillAuditBridge()
	br.muiCtx = c
	br.Push(u.skillAuditSnapshotOf(), tk)
	mui.Custom(c, "skill-audit-retained", func() {
		br.Builds++
		br.view(u)
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
}

func (u *UI) skillAuditSnapshotOf() *skillAuditSnapshot {
	snap := &skillAuditSnapshot{Busy: u.skillAuditBusy}
	if u.skillAuditBusy {
		snap.Notice = "正在后台自检,完成后这里会显示结果。"
	} else {
		snap.Notice = u.skillAuditNotice
	}
	cfg := u.App.SkillAuditConfig()
	note := "定期自检已关闭;「立即自检」仍可手动跑一次。"
	if cfg.Enabled {
		days := cfg.Interval.Hours() / 24
		period := "每 " + strconv.Itoa(int(days)) + " 天"
		if days < 1 {
			period = "每 " + strconv.Itoa(int(cfg.Interval.Hours())) + " 小时"
		}
		note = "已开启 · " + period + " · "
		if cfg.Apply {
			note += "自动处理可安全维护的技能"
		} else {
			note += "只报告,不改文件"
		}
		if cfg.Polish {
			note += " · 合并后润色"
		}
	}
	snap.ConfigNote = note
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		return snap
	}
	snap.HasBot = true
	snap.BotID = bot.ID
	if report, ok := u.App.SkillAuditLastReport(bot.ID); ok {
		snap.HasReport = true
		snap.ReportHead = "最近一次 " + report.GeneratedAt.Format("2006-01-02 15:04") +
			" · 共 " + strconv.Itoa(report.Total) + " 个技能"
		snap.Origins = skillAuditOriginsText(report.Origins)
		snap.ReportMeta = "发现 " + strconv.Itoa(len(report.Findings)) + " 项,处理 " +
			strconv.Itoa(len(report.Actions)) + " 项"
		for i, f := range report.Findings {
			snap.Findings = append(snap.Findings, skillFindingItem{
				Key: strconv.Itoa(i) + "\x00" + f.Kind + "\x00" + strings.Join(f.IDs, ","),
				Kind: f.Kind, Label: skillAuditKindLabel(f.Kind), Auto: f.Auto,
				IDs: strings.Join(f.IDs, "、"), Reason: f.Reason,
			})
		}
		for i, a := range report.Actions {
			text := a.ID
			switch a.Kind {
			case "merge":
				text = "合并 " + a.ID + " → " + a.Kept
				if a.Polished {
					text += " · 已润色"
				}
			case "archive":
				text = "归档 " + a.ID
				if a.Kept != "" {
					text += "(保留 " + a.Kept + ")"
				}
			}
			snap.Actions = append(snap.Actions, skillActionItem{
				Key: strconv.Itoa(i) + "\x00" + text, Text: text, Reason: a.Reason,
			})
		}
		snap.Skipped = report.Skipped
	}
	for _, a := range u.App.SkillAuditArchives(bot.ID) {
		meta := []string{a.ID, "归档于 " + a.ArchivedAt.Format("2006-01-02 15:04")}
		if label := skillOriginLabel(a.Origin); label != "" {
			meta = append(meta, label)
		}
		snap.Archives = append(snap.Archives, skillArchiveItem{
			ID: a.ID, Archive: a.Archive, Name: a.Name,
			Meta: strings.Join(meta, " · "), Description: a.Description,
			Confirm: u.skillAuditConfirm == a.Archive,
		})
	}
	return snap
}

func (br *skillAuditBridge) sectionHead(title string) {
	tk := br.Tk
	ui.Text(title).Style(s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
		s.SingleLine(true),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
}

func (br *skillAuditBridge) view(u *UI) {
	tk := br.Tk
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Icon(lucide.ShieldCheck()).Style(s.Width(15), s.Height(15),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
				ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text("盘点回顾生成的技能,按安全边界处理重复与过期。").
						Style(s.FontSize(12),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text(func() string {
						if snap := br.Snap.Get(); snap != nil {
							return snap.ConfigNote
						}
						return ""
					}).Style(s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				})
				ui.DynamicOn(func() string {
					snap := br.Snap.Get()
					if snap == nil || !snap.HasBot {
						return ""
					}
					if snap.Busy {
						return "busy"
					}
					return "run" + strconv.Itoa(snap.BotID)
				}, func(state string) {
					switch {
					case state == "busy":
						ui.Text("正在自检…").Style(s.FontSize(fontCaption),
							s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					case state != "":
						rkit.Button(tk, "立即自检", rkit.BtnOutline, func() {
							if snap := br.Snap.Peek(); snap != nil {
								u.runSkillAuditFromAudit(br.muiCtx, snap.BotID)
							}
						})
					}
				})
			})
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.Notice != ""
			}, func() {
				ui.Text(func() string { return br.Snap.Get().Notice }).
					Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && !snap.HasBot
			}, func() {
				ui.Text("当前会话没有绑定机器人;先在侧栏选一个机器人,再回来自检。").
					Style(s.FontSize(12),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
			ui.Show(func() bool {
				snap := br.Snap.Get()
				return snap != nil && snap.HasBot
			}, func() {
				ui.Column().Style(s.Gap(space2XL), s.Width(s.Fill)).Children(func() {
					br.report(u)
					br.archives(u)
				})
			})
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Spacer()
				rkit.Button(tk, "关闭", rkit.BtnOutline, func() {
					u.skillAuditUp = false
					br.muiCtx.Invalidate()
				})
			})
		})
	})
}

func (br *skillAuditBridge) report(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, space10)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Radius(t.BorderRadiusSM), s.Background(t.PrimaryFillQuaternary))
		}),
	).Children(func() {
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && !snap.HasReport
		}, func() {
			ui.Column().Style(s.Gap(spaceSM)).Children(func() {
				ui.Text("还没有自检报告").Style(s.FontSize(12),
					s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text("第一次定期自检要等一个周期;想现在看结果就点「立即自检」。").
					Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		})
		ui.Show(func() bool {
			snap := br.Snap.Get()
			return snap != nil && snap.HasReport
		}, func() {
			ui.Column().Style(s.Gap(spaceSM)).Children(func() {
				ui.Text(func() string { return br.Snap.Get().ReportHead }).
					Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.Origins != ""
				}, func() {
					ui.Text(func() string { return br.Snap.Get().Origins }).
						Style(s.FontSize(fontCaption), s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				})
				ui.Text(func() string { return br.Snap.Get().ReportMeta }).
					Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
		})
	})
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && snap.HasReport && len(snap.Findings) == 0
	}, func() {
		ui.Text("没有发现重复、过期或被用户改过的技能。").
			Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && len(snap.Findings) > 0
	}, func() { br.sectionHead("发现") })
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill)).Children(func() {
		ui.For(func() []skillFindingItem {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Findings
			}
			return nil
		}, func(f skillFindingItem) string { return f.Key }, func(f skillFindingItem) {
			br.rowBuilds++
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start)).Children(func() {
				ui.Icon(skillAuditKindIcon(f.Kind)).Style(s.Width(13), s.Height(13),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						switch f.Kind {
						case app.SkillAuditExactDuplicate, app.SkillAuditNearDuplicate:
							return s.TextColor(t.PrimaryText)
						case app.SkillAuditStale:
							return s.TextColor(t.Warning)
						case app.SkillAuditEdited, app.SkillAuditInvalid:
							return s.TextColor(t.Error)
						default:
							return s.TextColor(t.TextTertiary)
						}
					}))
				ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
						ui.Text(f.Label).Style(s.FontSize(12), s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
						if f.Auto {
							ui.Text("可自动处理").Style(s.FontSize(fontCaption),
								s.SingleLine(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
						}
					})
					ui.Text(f.IDs).Style(s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
					if f.Reason != "" {
						ui.Text(f.Reason).Style(s.FontSize(fontCaption), s.LineHeight(1.4),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					}
				})
			})
		})
	})
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && len(snap.Actions) > 0
	}, func() { br.sectionHead("本次处理") })
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
		ui.For(func() []skillActionItem {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Actions
			}
			return nil
		}, func(a skillActionItem) string { return a.Key }, func(a skillActionItem) {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start)).Children(func() {
				ui.Icon(lucide.ArchiveRestore()).Style(s.Width(12), s.Height(12),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
				ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(a.Text).Style(s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					if a.Reason != "" {
						ui.Text(a.Reason).Style(s.FontSize(fontCaption), s.LineHeight(1.35),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					}
				})
			})
		})
	})
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && len(snap.Skipped) > 0
	}, func() {
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
			br.sectionHead("跳过")
			ui.For(func() []string {
				if snap := br.Snap.Get(); snap != nil {
					return snap.Skipped
				}
				return nil
			}, func(text string) string { return text }, func(text string) {
				ui.Text("· "+text).Style(s.FontSize(fontCaption), s.LineHeight(1.4),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			})
		})
	})
}

func (br *skillAuditBridge) archives(u *UI) {
	tk := br.Tk
	ui.Text(func() string {
		n := 0
		if snap := br.Snap.Get(); snap != nil {
			n = len(snap.Archives)
		}
		return "归档区 " + strconv.Itoa(n)
	}).Style(s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
		s.SingleLine(true),
		rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	ui.Show(func() bool {
		snap := br.Snap.Get()
		return snap != nil && len(snap.Archives) == 0
	}, func() {
		ui.Text("没有归档;自检移走的技能会出现在这里,可以恢复或彻底删除。").
			Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill)).Children(func() {
		ui.For(func() []skillArchiveItem {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Archives
			}
			return nil
		}, func(a skillArchiveItem) string { return a.Archive }, func(a skillArchiveItem) {
			br.rowBuilds++
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(a.Name).Style(s.FontSize(12), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text(a.Meta).Style(s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
					if a.Description != "" {
						ui.Text(a.Description).Style(s.FontSize(fontCaption),
							s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
					}
				})
				rkit.Button(tk, "恢复", rkit.BtnOutline, func() {
					snap := br.Snap.Peek()
					if snap == nil {
						return
					}
					if err := u.App.RestoreSkillArchive(snap.BotID, a.ID, a.Archive); err != nil {
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "恢复失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						u.skillAuditConfirm = ""
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "技能已恢复", Description: a.Name, Type: feedback.ToastSuccess})
					}
					br.muiCtx.Invalidate()
				})
				label := "删除"
				if a.Confirm {
					label = "确认删除"
				}
				rkit.Button(tk, label, rkit.BtnOutline, func() {
					snap := br.Snap.Peek()
					if snap == nil {
						return
					}
					if u.skillAuditConfirm != a.Archive {
						u.skillAuditConfirm = a.Archive
						br.muiCtx.Invalidate()
						return
					}
					if err := u.App.DeleteSkillArchive(snap.BotID, a.Archive); err != nil {
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						u.skillAuditConfirm = ""
						feedback.ShowToast(br.muiCtx, feedback.ToastProps{
							Title: "归档已删除", Description: a.Name, Type: feedback.ToastInfo})
					}
					br.muiCtx.Invalidate()
				})
			})
		})
	})
}
