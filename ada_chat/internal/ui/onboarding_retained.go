package ui

// 首次引导页真保留式实现(批 E)。草稿仍归宿主 onboardDraft(完成
// 才写 Prefs),输入草稿信号写回宿主字段;步骤区 DynamicOn 按
// 步号+供应商+路径选择状态重建(打字不进键,不丢焦点;选择器
// 回写后 pathPicking 变化触发重建,输入框读到新路径)。

import (
	"fmt"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type onboardSnapshot struct {
	Step        int
	Err         string
	Provider    string
	PathPicking string
	Summary     [][2]string
}

type onboardBridge struct {
	*rkit.Bridge[onboardSnapshot]
	muiCtx *mui.Context
}

func (u *UI) onboardBridge() *onboardBridge {
	if u.onboardRetained == nil {
		u.onboardRetained = &onboardBridge{Bridge: rkit.NewBridge[onboardSnapshot]()}
	}
	return u.onboardRetained
}

// onboardingPage 画整页引导(mui 每帧调用推快照)。
func (u *UI) onboardingPage(c *mui.Context, tk *theme.Tokens) {
	br := u.onboardBridge()
	br.muiCtx = c
	d := &u.onboard
	rows := [][2]string{
		{"显示名称", orDash(d.Name)},
		{"数据目录", orDash(d.HomeRoot)},
		{"机器人根目录", orDash(d.BotRoot)},
		{"Agent 路径", orDash(d.RuntimePath)},
		{"Agent preset", orDash(d.AgentPreset)},
		{"模型供应商", providerLabel(d.Provider)},
	}
	if d.Provider == "openai" {
		rows = append(rows, [2]string{"Endpoint", orDash(d.Endpoint)}, [2]string{"模型", orDash(d.Model)})
	}
	br.Push(&onboardSnapshot{
		Step: u.onboardStep, Err: u.onboardErr, Provider: d.Provider,
		PathPicking: u.pathPicking, Summary: rows,
	}, tk)
	mui.Custom(c, "onboarding-retained", func() {
		br.Builds++
		br.view(u)
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
}

func (br *onboardBridge) view(u *UI) {
	tk := br.Tk
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center),
			s.Padding(style.Pad(space3XL, space2XL))).Children(func() {
			ui.Column().Style(
				s.MaxWidth(780), s.Width(s.Fill), s.Gap(space2XL),
				s.Padding(style.Pad(space4XL)), s.Radius(6),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.Background(t.BgContainer),
						s.BorderWidth(style.Pad(1)), s.BorderColor(t.Border),
						s.BorderStyle(s.Solid))
				}),
			).Children(func() {
				ui.Row().Style(s.Gap(spaceXL), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Width(48), s.Height(48), s.NoShrink(true),
						s.Radius(design.RadiusCard), s.Align(s.Center),
						s.Justify(s.Center),
						rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BgSolid }),
					).Children(func() {
						ui.Icon(lucide.Sparkles()).Style(s.Width(24), s.Height(24),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.BgContainer }))
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS)).Children(func() {
						ui.Text("欢迎使用 A哒").Style(s.FontSize(24),
							s.FontWeight(s.Weight(700)), s.LineHeight(1.25),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
						ui.Text("分四步把环境配好，之后都能在设置里改。目录留空会跟随默认。").
							Style(s.FontSize(13), s.LineHeight(1.5),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
					})
				})
				br.stepper()
				br.stepBody(u)
				ui.Show(func() bool {
					snap := br.Snap.Get()
					return snap != nil && snap.Err != ""
				}, func() {
					ui.Text(func() string { return br.Snap.Get().Err }).
						Style(s.FontSize(fontCaption),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				})
				br.footer(u)
			})
		})
	})
}

// stepper 是四步进度:胶囊行(已完成/当前/未到)+ 可读进度文案。
func (br *onboardBridge) stepper() {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Padding(style.Pad(space2XL)),
		s.Radius(design.RadiusCard),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(s.Background(t.PrimaryFillQuaternary),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Row().Style(s.Gap(spaceSM), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.For(func() []int {
				step := 0
				if snap := br.Snap.Get(); snap != nil {
					step = snap.Step
				}
				_ = step
				return []int{0, 1, 2, 3}
			}, func(i int) int { return i }, func(i int) {
				ui.DynamicOn(func() int {
					if snap := br.Snap.Get(); snap != nil {
						return snap.Step
					}
					return 0
				}, func(step int) {
					label := strconv.Itoa(i+1) + ". " + onboardTitles[i]
					rkit.Tag(tk, label, map[bool]rkit.TagTone{
						true: rkit.TagAccent, false: rkit.TagNeutral,
					}[i == step])
				})
			})
		})
		ui.Text(func() string {
			step := 0
			if snap := br.Snap.Get(); snap != nil {
				step = snap.Step
			}
			return fmt.Sprintf("第 %d 步,共 %d 步 · %s", step+1, onboardSteps, onboardTitles[step])
		}).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
	})
}

func (br *onboardBridge) stepHeader(title, desc string) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM)).Children(func() {
		ui.Text(title).Style(s.FontSize(fontHeading), s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		if desc != "" {
			ui.Text(desc).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
		}
	})
}

// textField 是宿主草稿字段的输入行:草稿信号初值取宿主,写回宿主。
func (br *onboardBridge) textField(label, placeholder string, get func() string, set func(string)) {
	draft := ui.NewSignal(get())
	rkit.Input(br.Tk, draft, label, placeholder, func() { set(draft.Peek()) })
}

// pathField 是输入框 + 系统选择器行(kind 标识选择中状态)。
func (br *onboardBridge) pathField(u *UI, kind, label, placeholder, pickLabel string, dir bool, get func() string, set func(string), dst *string) {
	tk := br.Tk
	draft := ui.NewSignal(get())
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
		rkit.Input(tk, draft, label, placeholder, func() { set(draft.Peek()) })
		text := pickLabel
		if snap := br.Snap.Peek(); snap != nil && snap.PathPicking == kind {
			text = "选择中…"
		}
		rkit.Button(tk, text, rkit.BtnOutline, func() {
			if u.pathPicking != "" {
				return
			}
			if dir {
				u.pickSettingsDir(kind, dst)
			} else {
				u.pickSettingsFile(kind, dst)
			}
			br.muiCtx.Invalidate()
		})
	})
}

func (br *onboardBridge) stepBody(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		snap := br.Snap.Get()
		if snap == nil {
			return ""
		}
		return strconv.Itoa(snap.Step) + "\x00" + snap.Provider + "\x00" + snap.PathPicking
	}, func(string) {
		snap := br.Snap.Peek()
		if snap == nil {
			return
		}
		d := &u.onboard
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			switch snap.Step {
			case 0:
				br.stepHeader("1. 数据与目录",
					"机器人与编排的技能、记忆放在数据目录；新建机器人时，在机器人根目录下建项目目录。")
				rkit.FieldRow(tk, "显示名称", "显示在你发送的消息旁；可留空", false, func() {
					br.textField("显示名称", "你的名字(可留空)",
						func() string { return d.Name }, func(v string) { d.Name = v })
				})
				rkit.FieldRow(tk, "数据目录", "技能、长期记忆、MCP 与任务清单的根目录；留空跟随默认。", false, func() {
					br.pathField(u, "onboard-home", "数据目录", "留空跟随默认", "选择数据目录", true,
						func() string { return d.HomeRoot }, func(v string) { d.HomeRoot = v }, &d.HomeRoot)
				})
				rkit.FieldRow(tk, "机器人根目录", "新建机器人时按名字建项目目录；留空跟随默认。", false, func() {
					br.pathField(u, "onboard-bots", "机器人根目录", "留空跟随默认", "选择机器人根目录", true,
						func() string { return d.BotRoot }, func(v string) { d.BotRoot = v }, &d.BotRoot)
				})
			case 1:
				br.stepHeader("2. Agent",
					"RPC agent 与 preset；留空时回落到环境变量 ADA_BOT_RUNTIME / ADA_GO_AGENT_PRESET。")
				rkit.FieldRow(tk, "Agent 路径", "ada 可执行文件（或其他 RPC agent）；留空回落到环境变量 ADA_BOT_RUNTIME", false, func() {
					br.pathField(u, "onboard-runtime", "Agent 路径", "选择 ada.exe(可留空)", "选择文件", false,
						func() string { return d.RuntimePath }, func(v string) { d.RuntimePath = v }, &d.RuntimePath)
				})
				rkit.FieldRow(tk, "Agent preset", "RPC 会话装配用的 preset；传给 ada rpc --preset，留空回落到 ADA_GO_AGENT_PRESET", true, func() {
					br.pathField(u, "onboard-preset", "Agent preset", "选择 rpc preset(必填)", "选择文件", false,
						func() string { return d.AgentPreset }, func(v string) { d.AgentPreset = v }, &d.AgentPreset)
				})
			case 2:
				br.stepHeader("3. 模型供应商", "留空跟随 preset；填了就用这里的配置覆盖。")
				rkit.FieldRow(tk, "供应商", "跟随 preset，或在这里覆盖为 OpenAI 兼容 / Replay(回放)。", false, func() {
					rkit.Capsules(tk, func() []rkit.Capsule {
						provider := ""
						if s2 := br.Snap.Get(); s2 != nil {
							provider = s2.Provider
						}
						opts := []struct{ v, l string }{
							{"", "跟随 preset"}, {"openai", "OpenAI 兼容"}, {"replay", "Replay(回放)"},
						}
						out := make([]rkit.Capsule, 0, len(opts))
						for _, o := range opts {
							out = append(out, rkit.Capsule{Value: o.v, Label: o.l, Selected: provider == o.v})
						}
						return out
					}, func(v string) {
						d.Provider = v
						br.muiCtx.Invalidate()
					})
				})
				if snap.Provider == "openai" {
					rkit.FieldRow(tk, "Endpoint", "OpenAI 兼容接口的 /v1 地址；必须是 http(s) 地址。", false, func() {
						br.textField("Endpoint", "https://api.openai.com/v1",
							func() string { return d.Endpoint }, func(v string) { d.Endpoint = v })
					})
					rkit.FieldRow(tk, "模型", "填写模型 ID，例如 gpt-4o-mini；可留空。", false, func() {
						br.textField("模型", "例如 gpt-4o-mini(可留空)",
							func() string { return d.Model }, func(v string) { d.Model = v })
					})
					rkit.FieldRow(tk, "API Key", "保存在本机 config.json；留空时读 ADA_LLM_API_KEY。", false, func() {
						draft := ui.NewSignal(d.APIKey)
						rkit.PasswordInput(tk, draft, "API Key", "sk-…", func() {
							d.APIKey = draft.Peek()
						})
					})
				}
			default:
				br.stepHeader("4. 确认", "确认后写入设置并进入工作台；之后都能在设置里改，引导不会创建任何机器人。")
				for _, row := range snap.Summary {
					row := row
					rkit.FieldRow(tk, row[0], "", false, func() {
						ui.Text(row[1]).Style(s.FontSize(fontCaption), s.LineHeight(1.44),
							s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					})
				}
			}
		})
	})
}

func (br *onboardBridge) footer(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
		s.Padding(style.Pad(spaceSM, 0, 0, 0))).Children(func() {
		rkit.Button(tk, "稍后再说", rkit.BtnGhost, func() {
			u.skipOnboarding(br.muiCtx)
			br.muiCtx.Invalidate()
		})
		ui.Spacer()
		ui.DynamicOn(func() int {
			if snap := br.Snap.Get(); snap != nil {
				return snap.Step
			}
			return 0
		}, func(step int) {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				if step > 0 {
					rkit.Button(tk, "上一步", rkit.BtnOutline, func() {
						u.onboardStep--
						u.onboardErr = ""
						br.muiCtx.Invalidate()
					})
				}
				if step < onboardSteps-1 {
					rkit.Button(tk, "下一步", rkit.BtnPrimary, func() {
						u.onboardAdvance(br.muiCtx)
						br.muiCtx.Invalidate()
					})
				} else {
					rkit.Button(tk, "完成，开始使用", rkit.BtnPrimary, func() {
						u.finishOnboarding(br.muiCtx)
						br.muiCtx.Invalidate()
					})
				}
			})
		})
	})
}
