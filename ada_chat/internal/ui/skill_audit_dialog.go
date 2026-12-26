package ui

// 技能自检对话框:把宿主写到 data/skill-audit.json 的报告、实际执行的动作
// 和 .archive 里的归档放到同一处。用户可以马上跑一次、恢复误归档的技能,
// 或彻底删除不再需要的归档。
//
// 界面只读报告和文件清单,真正的合并/归档规则仍在 app 层(SkillAuditLoop);
// 这里不复制任何判断,避免界面和后台各有一套「什么算过期」。

import (
	"os"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

func (u *UI) openSkillAuditDialog() {
	u.skillAuditConfirm = ""
	u.skillAuditUp = true
}

func (u *UI) skillAuditDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	// 大弹窗口径:高度固定窗体 80%,正文区滚动。
	kit.ModalTall(c, &u.skillAuditUp, feedback.ModalProps{
		Title: "技能自检", Width: 720, NoFooter: true,
	}, func() {
		u.skillAuditBody(c, tk)
	})
	if !u.skillAuditUp {
		u.skillAuditConfirm = ""
	}
}

func (u *UI) skillAuditBody(c *mui.Context, tk *theme.Tokens) {
	bot := u.botForSession(u.App.Current())
	mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		mui.Column(c).Gap(space2XL).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Icon(c, lucide.ShieldCheck()).FontSize(15).TextColor(tk.PrimaryText)
				mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
					mui.Text(c, "盘点回顾生成的技能,按安全边界处理重复与过期。").
						FontSize(12).TextColor(tk.Text)
					u.skillAuditConfigNote(c, tk)
				})
				if bot != nil {
					if u.skillAuditBusy {
						mui.Text(c, "正在自检…").FontSize(fontCaption).TextColor(tk.TextTertiary)
					} else if kit.Button(c, "立即自检", action.ButtonProps{Size: theme.Small}).Clicked() {
						u.runSkillAuditFromAudit(c, bot.ID)
					}
				}
			})
			u.skillAuditNoticeLine(c, tk)
			if bot == nil {
				mui.Text(c, "当前会话没有绑定机器人;先在侧栏选一个机器人,再回来自检。").
					FontSize(12).TextColor(tk.TextTertiary)
				u.skillAuditCloseRow(c)
				return
			}
			u.skillAuditReport(c, tk, bot.ID)
			u.skillAuditArchives(c, tk, bot.ID)
			u.skillAuditCloseRow(c)
		})
	})
}

// skillAuditNoticeLine 显示上一次手动自检的结果/失败原因;后台执行期间不弹 toast,
// 避免把跨线程的 mui.Context 带回去。
func (u *UI) skillAuditNoticeLine(c *mui.Context, tk *theme.Tokens) {
	if !u.skillAuditBusy && u.skillAuditNotice == "" {
		return
	}
	text := u.skillAuditNotice
	if u.skillAuditBusy {
		text = "正在后台自检,完成后这里会显示结果。"
	}
	mui.Text(c, text).FontSize(fontCaption).TextColor(tk.TextTertiary)
}

// skillAuditConfigNote 显示「现在按什么策略跑」;改设置后循环会重启,
// 但这里打开时只读 App.Prefs,避免每帧重新解析环境变量。
func (u *UI) skillAuditConfigNote(c *mui.Context, tk *theme.Tokens) {
	cfg := u.App.SkillAuditConfig()
	text := "定期自检已关闭;「立即自检」仍可手动跑一次。"
	if cfg.Enabled {
		days := cfg.Interval.Hours() / 24
		period := "每 " + strconv.Itoa(int(days)) + " 天"
		if days < 1 {
			period = "每 " + strconv.Itoa(int(cfg.Interval.Hours())) + " 小时"
		}
		text = "已开启 · " + period + " · "
		if cfg.Apply {
			text += "自动处理可安全维护的技能"
		} else {
			text += "只报告,不改文件"
		}
		if cfg.Polish {
			text += " · 合并后润色"
		}
	}
	mui.Text(c, text).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
}

func (u *UI) skillAuditReport(c *mui.Context, tk *theme.Tokens, botID int) {
	report, ok := u.App.SkillAuditLastReport(botID)
	if !ok {
		mui.Column(c).Gap(spaceSM).Padding(spaceLG, space10).Radius(tk.BorderRadiusSM).
			Background(tk.PrimaryFillQuaternary).Children(func() {
			kit.Text(c, "还没有自检报告", display.TextProps{FontSize: 12, Strong: true})
			mui.Text(c, "第一次定期自检要等一个周期;想现在看结果就点「立即自检」。").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
		})
		return
	}

	mui.Column(c).Gap(spaceSM).Padding(spaceLG, space10).Radius(tk.BorderRadiusSM).
		Background(tk.PrimaryFillQuaternary).Children(func() {
		line := "最近一次 " + report.GeneratedAt.Format("2006-01-02 15:04") +
			" · 共 " + strconv.Itoa(report.Total) + " 个技能"
		kit.Text(c, line, display.TextProps{FontSize: 12, Strong: true})
		if origins := skillAuditOriginsText(report.Origins); origins != "" {
			mui.Text(c, origins).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
		}
		mui.Text(c, "发现 "+strconv.Itoa(len(report.Findings))+" 项,处理 "+
			strconv.Itoa(len(report.Actions))+" 项").
			FontSize(fontCaption).TextColor(tk.TextSecondary)
	})

	u.skillAuditFindings(c, tk, report)
	u.skillAuditActions(c, tk, report)
	if len(report.Skipped) > 0 {
		mui.Column(c).Gap(spaceSM).Children(func() {
			kit.Text(c, "跳过", display.TextProps{FontSize: fontCaption, Strong: true, Type: display.TextSecondary})
			for _, s := range report.Skipped {
				mui.Text(c, "· "+s).FontSize(fontCaption).TextColor(tk.TextTertiary).LineHeight(1.4)
			}
		})
	}
}

func (u *UI) skillAuditFindings(c *mui.Context, tk *theme.Tokens, report app.SkillAuditReport) {
	if len(report.Findings) == 0 {
		mui.Text(c, "没有发现重复、过期或被用户改过的技能。").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	kit.Text(c, "发现", display.TextProps{FontSize: fontCaption, Strong: true, Type: display.TextSecondary})
	mui.Column(c).Gap(spaceMD).Children(func() {
		for _, f := range report.Findings {
			f := f
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Start).Children(func() {
				mui.Icon(c, skillAuditKindIcon(f.Kind)).FontSize(13).TextColor(skillAuditKindColor(tk, f.Kind)).Shrink(0)
				mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
					mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
						mui.Text(c, skillAuditKindLabel(f.Kind)).FontSize(12).TextColor(tk.Text)
						if f.Auto {
							mui.Text(c, "可自动处理").FontSize(fontCaption).TextColor(tk.PrimaryText)
						}
					})
					mui.Text(c, strings.Join(f.IDs, "、")).FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
					if f.Reason != "" {
						mui.Text(c, f.Reason).FontSize(fontCaption).TextColor(tk.TextTertiary).LineHeight(1.4)
					}
				})
			})
		}
	})
}

func (u *UI) skillAuditActions(c *mui.Context, tk *theme.Tokens, report app.SkillAuditReport) {
	if len(report.Actions) == 0 {
		return
	}
	kit.Text(c, "本次处理", display.TextProps{FontSize: fontCaption, Strong: true, Type: display.TextSecondary})
	mui.Column(c).Gap(spaceSM).Children(func() {
		for _, a := range report.Actions {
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
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Start).Children(func() {
				mui.Icon(c, lucide.ArchiveRestore()).FontSize(12).TextColor(tk.TextTertiary).Shrink(0)
				mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
					mui.Text(c, text).FontSize(fontCaption).TextColor(tk.Text).SingleLine()
					if a.Reason != "" {
						mui.Text(c, a.Reason).FontSize(fontCaption).TextColor(tk.TextTertiary).LineHeight(1.35)
					}
				})
			})
		}
	})
}

func (u *UI) skillAuditArchives(c *mui.Context, tk *theme.Tokens, botID int) {
	archives := u.App.SkillAuditArchives(botID)
	kit.Text(c, "归档区 "+strconv.Itoa(len(archives)),
		display.TextProps{FontSize: fontCaption, Strong: true, Type: display.TextSecondary})
	if len(archives) == 0 {
		mui.Text(c, "没有归档;自检移走的技能会出现在这里,可以恢复或彻底删除。").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	mui.Column(c).Gap(spaceMD).Children(func() {
		for _, a := range archives {
			a := a
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Column(c).Gap(spaceXS).Grow(1).MinWidth(0).Children(func() {
					mui.Text(c, a.Name).FontSize(12).TextColor(tk.Text).SingleLine()
					meta := []string{
						a.ID,
						"归档于 " + a.ArchivedAt.Format("2006-01-02 15:04"),
					}
					if label := skillOriginLabel(a.Origin); label != "" {
						meta = append(meta, label)
					}
					mui.Text(c, strings.Join(meta, " · ")).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
					if a.Description != "" {
						kit.Text(c, a.Description, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Rows: 1})
					}
				})
				if kit.Button(c, "恢复", action.ButtonProps{Size: theme.Small}).Clicked() {
					if err := u.App.RestoreSkillArchive(botID, a.ID, a.Archive); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{Title: "恢复失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						u.skillAuditConfirm = ""
						feedback.ShowToast(c, feedback.ToastProps{Title: "技能已恢复", Description: a.Name, Type: feedback.ToastSuccess})
						c.Invalidate()
					}
				}
				label := "删除"
				if u.skillAuditConfirm == a.Archive {
					label = "确认删除"
				}
				if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() {
					if u.skillAuditConfirm != a.Archive {
						u.skillAuditConfirm = a.Archive
						c.Invalidate()
						return
					}
					if err := u.App.DeleteSkillArchive(botID, a.Archive); err != nil {
						feedback.ShowToast(c, feedback.ToastProps{Title: "删除失败", Description: err.Error(), Type: feedback.ToastError})
					} else {
						u.skillAuditConfirm = ""
						feedback.ShowToast(c, feedback.ToastProps{Title: "归档已删除", Description: a.Name, Type: feedback.ToastInfo})
						c.Invalidate()
					}
				}
			})
		}
	})
}

func (u *UI) skillAuditCloseRow(c *mui.Context) {
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
		mui.Spacer(c)
		if kit.Button(c, "关闭", action.ButtonProps{Size: theme.Small}).Clicked() {
			u.skillAuditUp = false
		}
	})
}

// runSkillAuditFromAudit 是对话框里的「立即自检」:只跑当前机器人,手动绕开关闭状态;
// 是否自动处理仍由「只报告」决定。
func (u *UI) runSkillAuditFromAudit(c *mui.Context, botID int) {
	cfg := u.App.SkillAuditConfig()
	cfg.Enabled = true
	if !u.runSkillAuditAsync(botID, cfg) {
		u.skillAuditNotice = "自检没有完成:技能目录不可读或机器人不存在"
		c.Invalidate()
	}
}

// runSkillAuditFromSettings 用设置表单里的当前值跑一次,不要求先点保存:
// 用户填完周期/只报告后点「立即自检」,应该按眼前这份设置执行。
func (u *UI) runSkillAuditFromSettings(c *mui.Context) {
	cfg := u.skillAuditDraftConfig()
	cfg.Enabled = true
	bot := u.botForSession(u.App.Current())
	if bot != nil {
		if !u.runSkillAuditAsync(bot.ID, cfg) {
			u.skillAuditNotice = "自检没有完成:技能目录不可读或机器人不存在"
			c.Invalidate()
		}
		return
	}
	// 没有当前机器人时盘点全部;同样后台跑,避免冻结设置页。
	if u.skillAuditBusy {
		return
	}
	u.skillAuditBusy, u.skillAuditNotice = true, ""
	n := u.App.RunSkillAuditAllAsync(time.Now(), cfg, func(count int) {
		if u.ownWindowClosed() {
			return
		}
		defer u.invalidateOwnWindow()
		u.skillAuditBusy = false
		if count == 0 {
			u.skillAuditNotice = "自检没有完成:没有可读的技能目录"
			return
		}
		u.skillAuditNotice = "已后台检查 " + strconv.Itoa(count) + " 个机器人"
	})
	if n == 0 {
		u.skillAuditBusy = false
		u.skillAuditNotice = "自检没有完成:没有可读的技能目录"
	}
	c.Invalidate()
}

// runSkillAuditAsync 启动后台自检,结果经 dispatch 回到 UI 线程;返回是否已启动。
func (u *UI) runSkillAuditAsync(botID int, cfg app.SkillAuditConfig) bool {
	if u.skillAuditBusy {
		return true
	}
	u.skillAuditBusy, u.skillAuditNotice = true, ""
	if !u.App.RunSkillAuditForBotAsync(botID, time.Now(), cfg, func(report app.SkillAuditReport, ok bool) {
		if u.ownWindowClosed() {
			return
		}
		defer u.invalidateOwnWindow()
		u.skillAuditBusy = false
		if !ok {
			u.skillAuditNotice = "自检没有完成:技能目录不可读或报告写入失败"
			return
		}
		u.skillAuditNotice = "自检完成:检查 " + strconv.Itoa(report.Total) + " 个技能,发现 " +
			strconv.Itoa(len(report.Findings)) + " 项,处理 " + strconv.Itoa(len(report.Actions)) + " 项"
	}) {
		u.skillAuditBusy = false
		return false
	}
	return true
}

func (u *UI) skillAuditDraftConfig() app.SkillAuditConfig {
	p := u.settings.Values
	p.SkillAuditOff = !u.skillAuditOnDraft
	p.SkillAuditPolishOff = !u.skillAuditPolishOnDraft
	p.SkillAuditIntervalHours = 0
	if n, err := strconv.Atoi(strings.TrimSpace(u.skillAuditHoursDraft)); err == nil && n > 0 {
		p.SkillAuditIntervalHours = n
	}
	return app.SkillAuditConfigFromPrefs(p, os.Getenv)
}

func (u *UI) skillAuditSettingsSummary(c *mui.Context, tk *theme.Tokens) {
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		mui.Text(c, "选中一个机器人后,这里显示它最近一次自检结果。").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	report, ok := u.App.SkillAuditLastReport(bot.ID)
	if !ok {
		mui.Text(c, "还没有自检报告;点「立即自检」马上跑一次。").
			FontSize(fontCaption).TextColor(tk.TextTertiary)
		return
	}
	mui.Text(c, "最近一次 "+report.GeneratedAt.Format("2006-01-02 15:04")+
		" · 共 "+strconv.Itoa(report.Total)+" 个技能 · 发现 "+strconv.Itoa(len(report.Findings))+
		" 项 · 处理 "+strconv.Itoa(len(report.Actions))+" 项").
		FontSize(fontCaption).TextColor(tk.TextSecondary)
}

func skillAuditOriginsText(origins map[string]int) string {
	if len(origins) == 0 {
		return ""
	}
	var parts []string
	for _, origin := range []string{
		app.SkillOriginRetrospect, app.SkillOriginRole, app.SkillOriginUser,
		app.SkillOriginImport, app.SkillOriginUnknown,
	} {
		if n := origins[origin]; n > 0 {
			label := skillOriginLabel(origin)
			if label == "" {
				label = "旧技能"
			}
			parts = append(parts, label+" "+strconv.Itoa(n))
		}
	}
	return strings.Join(parts, " · ")
}

func skillAuditKindLabel(kind string) string {
	switch kind {
	case app.SkillAuditExactDuplicate:
		return "完全重复"
	case app.SkillAuditNearDuplicate:
		return "近重复"
	case app.SkillAuditStale:
		return "长期未使用"
	case app.SkillAuditEdited:
		return "用户改过"
	case app.SkillAuditInvalid:
		return "文件损坏"
	}
	return kind
}

func skillAuditKindIcon(kind string) *mui.SVG {
	switch kind {
	case app.SkillAuditExactDuplicate, app.SkillAuditNearDuplicate:
		return lucide.Copy()
	case app.SkillAuditStale:
		return lucide.History()
	case app.SkillAuditEdited:
		return lucide.Pencil()
	case app.SkillAuditInvalid:
		return lucide.TriangleAlert()
	}
	return lucide.Info()
}

func skillAuditKindColor(tk *theme.Tokens, kind string) mui.Color {
	switch kind {
	case app.SkillAuditExactDuplicate, app.SkillAuditNearDuplicate:
		return tk.PrimaryText
	case app.SkillAuditStale:
		return tk.Warning
	case app.SkillAuditEdited, app.SkillAuditInvalid:
		return tk.Error
	}
	return tk.TextTertiary
}
