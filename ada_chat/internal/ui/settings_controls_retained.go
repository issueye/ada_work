package ui

// 设置条目控件真保留式(批 E 第三轮):按条目 ID 分发,值读写
// 宿主草稿,动作回调宿主原有方法(单项编辑/检测/自检/向导)。
// 独立窗显式编辑项走 editableRetained 摘要/展开外壳。

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

func (br *settingsBridge) inv() { br.hostCtx.Invalidate() }

// draftInput 是绑定宿主字符串字段的单行输入:草稿信号播种自
// 快照,外部改值经 Watch 同步(聚焦中不覆盖正在打的字——
// draftField 只在值偏离自己写回的值时同步)。
func (br *settingsBridge) draftInput(label, placeholder string,
	get func(*settingsSnapshot) string, set func(string)) {
	d := newDraftField(get(br.snap()), func() string {
		if v := br.snap(); v != nil {
			return get(v)
		}
		return ""
	})
	rkit.Input(br.Tk, d.draft, label, placeholder, func() {
		d.written = d.draft.Peek()
		set(d.written)
		br.inv()
	})
}

// pathRow 是路径输入 + 系统选择器一行(原 settingsPath/
// settingsDirPath 口径)。
func (br *settingsBridge) pathRow(u *UI, kind, label, placeholder string,
	get func(*settingsSnapshot) string, dst func() *string, dir bool) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			br.draftInput(label, placeholder, get, func(v string) {
				*dst() = v
			})
		})
		// 选择键文案随 pathPicking 变化,只重建这一颗键。
		ui.DynamicOn(func() string {
			if v := br.snap(); v != nil && v.PathPicking == kind {
				return "选择中…"
			}
			if dir {
				return "选择" + label
			}
			return "选择文件"
		}, func(text string) {
			rkit.Button(tk, text, rkit.BtnOutline, func() {
				if u.pathPicking != "" {
					return
				}
				if dir {
					u.pickSettingsDir(kind, dst())
				} else {
					u.pickSettingsFile(kind, dst())
				}
				br.inv()
			})
		})
	})
}

// editableRetained 是独立窗单项编辑外壳:只读摘要 + 修改键,
// 展开后控件 + 错误 + 保存/取消;一次只允许一项编辑,其它项
// 修改键禁用(原 editableSetting 口径)。
func (br *settingsBridge) editableRetained(u *UI, id, title string, controls func()) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.snap()
		if v == nil {
			return ""
		}
		return v.Editing + "\x00" + v.Summaries[id]
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		if v.Editing != id {
			ui.Row().Style(s.Width(s.Fill), s.MaxWidth(620),
				s.Align(s.Center), s.Gap(spaceLG)).Children(func() {
				ui.Text(v.Summaries[id]).Style(s.FontSize(fontLabel),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				rkit.ButtonEx(tk, "修改", "修改"+title, rkit.BtnOutline,
					v.Editing != "", func() {
						u.beginSettingsEdit(br.hostCtx, id)
					})
			})
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
			controls()
			ui.Show(func() bool {
				v := br.snap()
				return v != nil && v.EditErr != ""
			}, func() {
				ui.Text(func() string {
					if v := br.snap(); v != nil {
						return v.EditErr
					}
					return ""
				}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
			})
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				rkit.Button(tk, "保存", rkit.BtnPrimary, func() {
					u.saveSettingsEdit(br.hostCtx, id)
				})
				rkit.Button(tk, "取消", rkit.BtnGhost, func() {
					u.cancelSettingsEdit(br.hostCtx, id)
				})
			})
		})
	})
}

// itemControl 按条目 ID 构建控件。独立窗显式编辑项先套外壳。
func (br *settingsBridge) itemControl(u *UI, it settingsItemMeta) {
	tk := br.Tk
	standalone := br.snap() != nil && br.snap().Standalone
	f := u.settings
	switch it.ID {
	case "name":
		control := func() {
			ui.Row().Style(s.Width(360), s.MaxWidth(s.Percent(100))).Children(func() {
				br.draftInput("显示名称", "你的名字",
					func(v *settingsSnapshot) string { return v.Name },
					func(v string) { f.Values.Name = v })
			})
		}
		if standalone {
			br.editableRetained(u, editName, "显示名称", control)
		} else {
			control()
		}
	case "runtime-path":
		control := func() {
			br.pathRow(u, "runtime", "Agent 路径", "选择 ada.exe",
				func(v *settingsSnapshot) string { return v.RuntimePath },
				func() *string { return &f.Values.RuntimePath }, false)
		}
		if standalone {
			br.editableRetained(u, editRuntimePath, "Agent 路径", control)
		} else {
			control()
		}
	case "agent-preset":
		control := func() {
			br.pathRow(u, "preset", "Agent preset", "选择 rpc preset",
				func(v *settingsSnapshot) string { return v.AgentPreset },
				func() *string { return &f.Values.AgentPreset }, false)
		}
		if standalone {
			br.editableRetained(u, editAgentPreset, "Agent preset", control)
		} else {
			control()
		}
	case "home-root":
		control := func() {
			br.pathRow(u, "homeroot", "数据目录", "留空使用 "+u.App.HomeRoot(),
				func(v *settingsSnapshot) string { return v.HomeRoot },
				func() *string { return &f.Values.HomeRoot }, true)
		}
		if standalone {
			br.editableRetained(u, editHomeRoot, "数据目录", control)
		} else {
			control()
		}
	case "bot-root":
		control := func() {
			br.pathRow(u, "botroot", "机器人根目录", "留空使用默认目录",
				func(v *settingsSnapshot) string { return v.BotRoot },
				func() *string { return &f.Values.BotRoot }, true)
		}
		if standalone {
			br.editableRetained(u, editBotRoot, "机器人根目录", control)
		} else {
			control()
		}
	case "idle-timeout":
		control := func() {
			ui.Row().Style(s.Width(180)).Children(func() {
				br.draftInput("无进展中断(分钟)", "10",
					func(v *settingsSnapshot) string { return v.IdleDraft },
					func(v string) { u.idleDraft = v })
			})
		}
		if standalone {
			br.editableRetained(u, editIdleTimeout, "无进展中断", control)
		} else {
			control()
		}
	case "env-detect":
		ui.DynamicOn(func() bool {
			v := br.snap()
			return v != nil && v.Standalone && v.Editing != "" &&
				v.Editing != editEnvPaths
		}, func(disabled bool) {
			rkit.ButtonEx(tk, "检测环境", "检测环境", rkit.BtnOutline,
				disabled, func() {
					if standalone && u.settingsEditing == "" {
						u.beginSettingsEdit(br.hostCtx, editEnvPaths)
					}
					u.detectAndFillEnvPaths()
					br.inv()
				})
		})
	case "env-paths":
		control := func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(spaceSM)).Children(func() {
				br.envPathEditor(u)
				ui.Show(func() bool {
					v := br.snap()
					return v != nil && v.EnvNotice != ""
				}, func() {
					ui.Text(func() string {
						if v := br.snap(); v != nil {
							return v.EnvNotice
						}
						return ""
					}).Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				})
				if !standalone {
					ui.Show(func() bool {
						v := br.snap()
						return v != nil && v.EnvErr != ""
					}, func() {
						ui.Text(func() string {
							if v := br.snap(); v != nil {
								return v.EnvErr
							}
							return ""
						}).Style(s.FontSize(fontCaption),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.Error
							}))
					})
				}
			})
		}
		if standalone {
			br.editableRetained(u, editEnvPaths, "命令路径", control)
		} else {
			control()
		}
	case "skill-audit-enabled":
		rkit.Switch(tk, "定期自检", true, func() bool {
			v := br.snap()
			return v != nil && v.SkillAuditOn
		}, func(on bool) {
			u.skillAuditOnDraft = on
			br.inv()
		})
	case "skill-audit-hours":
		control := func() {
			ui.Row().Style(s.Width(180)).Children(func() {
				br.draftInput("检查周期(小时)", "168",
					func(v *settingsSnapshot) string { return v.SkillAuditHoursDraft },
					func(v string) { u.skillAuditHoursDraft = v })
			})
		}
		if standalone {
			br.editableRetained(u, editSkillAuditHours, "检查周期", control)
		} else {
			control()
		}
	case "skill-audit-dry":
		rkit.Switch(tk, "只报告，不动文件", true, func() bool {
			v := br.snap()
			return v != nil && v.SkillAuditDry
		}, func(on bool) {
			f.Values.SkillAuditDryRun = on
			br.inv()
		})
	case "skill-audit-polish":
		rkit.Switch(tk, "合并后润色", true, func() bool {
			v := br.snap()
			return v != nil && v.SkillAuditPolishOn
		}, func(on bool) {
			u.skillAuditPolishOnDraft = on
			br.inv()
		})
	case "skill-audit-run":
		ui.DynamicOn(func() bool {
			v := br.snap()
			return v != nil && v.SkillAuditBusy
		}, func(busy bool) {
			if busy {
				ui.Text("正在自检…").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			} else {
				rkit.Button(tk, "立即自检", rkit.BtnOutline, func() {
					u.runSkillAuditFromSettings(br.hostCtx)
				})
			}
		})
	case "skill-audit-status":
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceSM)).Children(func() {
			for _, pick := range []func(*settingsSnapshot) string{
				func(v *settingsSnapshot) string { return v.SkillAuditNotice },
				func(v *settingsSnapshot) string { return v.SkillAuditSummary },
			} {
				pick := pick
				ui.Show(func() bool {
					v := br.snap()
					return v != nil && pick(v) != ""
				}, func() {
					ui.Text(func() string {
						if v := br.snap(); v != nil {
							return pick(v)
						}
						return ""
					}).Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				})
			}
		})
	case "theme":
		br.themeControl(u)
	case "accent":
		br.accentControl(u)
	case "skin":
		br.skinControl(u)
	case "enter-to-send":
		rkit.Switch(tk, "Enter 发送", true, func() bool {
			v := br.snap()
			return v != nil && v.EnterToSend
		}, func(on bool) {
			f.Values.EnterToSend = on
			br.inv()
		})
	case "plugin-tabs":
		if u.Plugins != nil {
			ui.Column().Style(s.Gap(space10), s.Width(s.Fill)).Children(func() {
				u.Plugins.DrawRetained(plugin.SlotSettingsTab)
			})
		}
	case "app-version":
		br.aboutValue(func(v *settingsSnapshot) string { return v.AppVersion })
	case "plugins-count":
		br.aboutValue(func(v *settingsSnapshot) string { return v.PluginsCount })
	case "components-probing":
		br.aboutValue(func(*settingsSnapshot) string { return "检测中…" })
	case "components-recheck":
		ui.DynamicOn(func() bool {
			v := br.snap()
			return v != nil && v.CompProbing
		}, func(probing bool) {
			label := "重新检测"
			if probing {
				label = "检测中…"
			}
			rkit.Button(tk, label, rkit.BtnOutline, func() {
				if !u.compProbing {
					u.ensureComponentProbe(true)
					br.inv()
				}
			})
		})
	case "builtin-plugin-health":
		ui.Text(func() string {
			if v := br.snap(); v != nil {
				return v.HealthText
			}
			return ""
		}).Style(s.FontSize(fontCaption), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	case "rerun-onboarding":
		rkit.Button(tk, "重新运行设置向导", rkit.BtnOutline, func() {
			if u.standaloneSettings {
				if u.rerunOnboarding == nil {
					return
				}
				u.discardSettingsDraft(nil)
				u.rerunOnboarding()
				u.finishSettingsExit()
				return
			}
			u.settingsPageOpen = false
			u.startOnboarding()
			br.inv()
		})
	default:
		if strings.HasPrefix(it.ID, "component-") {
			br.compRowControl(strings.TrimPrefix(it.ID, "component-"))
		}
	}
}

func (br *settingsBridge) aboutValue(pick func(*settingsSnapshot) string) {
	ui.Text(func() string {
		if v := br.snap(); v != nil {
			return pick(v)
		}
		return ""
	}).Style(s.FontSize(fontCaption), s.SingleLine(true),
		rkit.Fg(br.Tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
}

// compRowControl 是关于页五件逐件一行:值可换行、状态不收缩。
func (br *settingsBridge) compRowControl(name string) {
	tk := br.Tk
	rowOf := func() *settingsCompRow {
		v := br.snap()
		if v == nil {
			return nil
		}
		for i := range v.CompRows {
			if v.CompRows[i].Name == name {
				return &v.CompRows[i]
			}
		}
		return nil
	}
	ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.MinWidth(0)).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start),
			s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				if r := rowOf(); r != nil {
					return r.Value
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text(func() string {
				if r := rowOf(); r != nil {
					return r.Status
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					r := rowOf()
					switch {
					case r != nil && r.StatusKind == 0:
						return s.TextColor(t.Success)
					case r != nil && r.StatusKind == 1:
						return s.TextColor(t.Error)
					default:
						return s.TextColor(t.TextTertiary)
					}
				}))
		})
		ui.Show(func() bool {
			r := rowOf()
			return r != nil && r.Detail != ""
		}, func() {
			ui.Text(func() string {
				if r := rowOf(); r != nil {
					return r.Detail
				}
				return ""
			}).Style(s.FontSize(12),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	})
}

// envPathEditor 画环境项列表:命令名 + 绝对路径(带文件选择)。
func (br *settingsBridge) envPathEditor(u *UI) {
	tk := br.Tk
	type envRow struct {
		Idx           int
		Command, Path string
	}
	ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool {
			v := br.snap()
			return v == nil || len(v.EnvRows) == 0
		}, func() {
			ui.Text("还没有环境项。点「检测环境」自动填入，或点下面的「添加环境项」手动设置。").
				Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
		})
		ui.Show(func() bool {
			v := br.snap()
			return v != nil && len(v.EnvRows) > 0
		}, func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Text("命令名").Style(s.Width(132), s.NoShrink(true),
					s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.Text("绝对路径（输入或选择文件）").Style(s.Grow(1),
					s.MinWidth(0), s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			})
		})
		ui.For(func() []envRow {
			v := br.snap()
			if v == nil {
				return nil
			}
			rows := make([]envRow, len(v.EnvRows))
			for i, r := range v.EnvRows {
				rows[i] = envRow{Idx: i, Command: r.Command, Path: r.Path}
			}
			return rows
		}, func(r envRow) string { return strconv.Itoa(r.Idx) }, func(r envRow) {
			i := r.Idx
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(132), s.NoShrink(true)).Children(func() {
					br.draftInput("命令名", "node",
						func(v *settingsSnapshot) string {
							if i < len(v.EnvRows) {
								return v.EnvRows[i].Command
							}
							return ""
						}, func(val string) {
							if i < len(u.envPathRows) {
								u.envPathRows[i].Command = val
							}
						})
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					kind := fmt.Sprintf("envpath-%d", i)
					br.pathRow(u, kind, "绝对路径", "例如 C:\\Tools\\node.exe",
						func(v *settingsSnapshot) string {
							if i < len(v.EnvRows) {
								return v.EnvRows[i].Path
							}
							return ""
						}, func() *string {
							if i < len(u.envPathRows) {
								return &u.envPathRows[i].Path
							}
							return &u.envPathSink
						}, false)
				})
				rkit.IconButton(tk, lucide.Trash2(), "删除环境项", true, func() {
					if i < len(u.envPathRows) {
						u.envPathRows = append(u.envPathRows[:i], u.envPathRows[i+1:]...)
						br.inv()
					}
				})
			})
		})
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			rkit.Button(tk, "添加环境项", rkit.BtnOutline, func() {
				u.envPathRows = append(u.envPathRows, app.EnvPath{})
				br.inv()
			})
			rkit.HintTip(tk, "空行保存时忽略；重名、相对路径、目录或不存在的文件会被拒绝。")
		})
	})
}

// themeControl 是深浅色三选;固定明暗皮肤时只展示说明。
func (br *settingsBridge) themeControl(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.snap()
		if v == nil {
			return ""
		}
		return design.SkinFixedMode(v.Skin)
	}, func(fixed string) {
		if fixed != "" {
			label := "当前皮肤固定为浅色外观"
			if fixed == "dark" {
				label = "当前皮肤固定为暗色外观"
			}
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill)).Children(func() {
				ui.Text(label).Style(s.FontSize(fontLabel),
					s.FontWeight(s.Weight(500)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text("单色皮肤包自带完整调色板；切回默认或双色皮肤后，可在这里选择跟随系统、浅色或深色。").
					Style(s.FontSize(fontCaption), s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
			})
			return
		}
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			rkit.Segmented(tk, "深浅色", func() []rkit.TabItem {
				cur := ""
				if v := br.snap(); v != nil {
					cur = v.Theme
				}
				return []rkit.TabItem{
					{Value: "", Label: "跟随系统", Selected: cur == ""},
					{Value: "light", Label: "浅色", Selected: cur == "light"},
					{Value: "dark", Label: "深色", Selected: cur == "dark"},
				}
			}, func(v string) {
				u.settings.Values.Theme = v
				br.inv()
			})
		})
	})
}

// accentControl 是主色调色板;非默认皮肤时只展示说明。
func (br *settingsBridge) accentControl(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() bool {
		v := br.snap()
		return v != nil && design.NormalizeSkin(v.Skin) == "onevra"
	}, func(isDefault bool) {
		if !isDefault {
			ui.Text(func() string {
				name := ""
				if v := br.snap(); v != nil {
					if info, ok := design.SkinInfoOf(v.Skin); ok {
						name = info.Name
					}
				}
				return "当前使用「" + name + "」自带的强调色；皮肤决定配色时主色调仅在切回默认皮肤后生效。"
			}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(spaceLG),
			s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
				for _, p := range design.Presets() {
					p := p
					dot := rkit.FocusRing(ui.ButtonBase()).Label(p.Label).Tooltip(p.Label).
						Role(ui.RoleRadio)
					ui.Effect(func() {
						v := br.snap()
						dot.Checked(v != nil &&
							design.NormalizeAccent(v.Accent) == p.Key)
					})
					dot.
						OnClick(func() {
							u.settings.Values.Accent = p.Key
							br.inv()
						}).Style(
						s.Width(28), s.Height(28), s.Radius(14),
						s.NoShrink(true), s.Cursor(s.CursorPointer),
						s.Direction(s.Horizontal), s.Align(s.Center),
						s.Justify(s.Center),
						s.Dynamic(func() s.Attr {
							t := tk.Get()
							bg, _ := design.Swatch(p.Key, t.Dark)
							attrs := []s.Attr{s.Background(bg)}
							if v := br.snap(); v == nil ||
								design.NormalizeAccent(v.Accent) != p.Key {
								attrs = append(attrs,
									s.Hover(s.Opacity(0.86)))
							}
							return s.Of(attrs...)
						}),
					).Children(func() {
						ui.Show(func() bool {
							v := br.snap()
							return v != nil &&
								design.NormalizeAccent(v.Accent) == p.Key
						}, func() {
							ui.Icon(lucide.Check()).Style(
								s.Width(12), s.Height(12), s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									_, fg := design.Swatch(p.Key, tk.Get().Dark)
									return s.TextColor(fg)
								}))
						})
					})
				}
			})
			ui.Row().Style(s.Height(26), s.PaddingX(spaceMD),
				s.Align(s.Center), s.Radius(6),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.Background(t.BgContainer),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(design.ControlBorder(t)),
						s.BorderStyle(s.Solid), s.Radius(t.BorderRadiusSM))
				})).Children(func() {
				ui.Text(func() string {
					v := br.snap()
					if v == nil {
						return ""
					}
					return design.AccentHex(
						design.NormalizeAccent(v.Accent), tk.Get().Dark)
				}).Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			})
		})
	})
}
