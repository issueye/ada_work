package ui

// 首次引导页:第一次启动、一个机器人都还没有时,分四步把「数据放哪、agent 用哪个
// preset、模型走哪个供应商」配好。每一步只问一件事,上一步/下一步可来回修改。
//
// 与设置页的关系:两者写的是同一份 Prefs,但引导页是**整页**不是弹窗——它要在
// 还没有任何内容可看时占住主区;设置页里的「重新运行设置向导」也回到这一页。
//
// 引导**不创建任何机器人/项目组**:初始化只落配置,空工作台由用户自己决定先加什么。

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"
)

// onboardSteps 是引导的总步数(数据与目录 / Agent / 供应商 / 确认)。
const onboardSteps = 4

// onboardDraft 是引导页的草稿;完成时才写回 Prefs,中途取消不产生副作用。
type onboardDraft struct {
	Name        string
	HomeRoot    string
	BotRoot     string
	RuntimePath string
	AgentPreset string
	Provider    string
	Endpoint    string
	Model       string
	APIKey      string
}

// startOnboarding 从当前偏好开始填草稿:目录留空时预填**实际生效的默认路径**,
// 用户一路下一步就等于把默认值落成明确配置。
func (u *UI) startOnboarding() {
	a := u.App
	home := a.Prefs.HomeRoot
	if strings.TrimSpace(home) == "" {
		home = a.HomeRoot()
	}
	botRoot := a.Prefs.BotRoot
	if strings.TrimSpace(botRoot) == "" {
		botRoot = a.BotRootDir()
	}
	u.onboard = onboardDraft{
		Name:        a.Prefs.Name,
		HomeRoot:    home,
		BotRoot:     botRoot,
		RuntimePath: a.Prefs.RuntimePath,
		AgentPreset: a.Prefs.AgentPreset,
		Provider:    a.Prefs.Provider,
		Endpoint:    a.Prefs.Endpoint,
		Model:       a.Prefs.Model,
		APIKey:      a.Prefs.APIKey,
	}
	u.onboardStep = 0
	u.onboardErr = ""
	u.onboardActive = true
}

// RerunOnboarding 是独立设置窗口请求主视图重新运行首次引导的入口。
// 它只在主视图生效：收起设置入口、按已保存偏好装入向导草稿并请求重绘；
// 独立设置视图自己调用会变成没有向导页面的空壳，因此明确拒绝。
func (u *UI) RerunOnboarding() {
	if u == nil || u.standaloneSettings {
		return
	}
	u.settingsPageOpen = false
	u.providerPageOpen = false
	u.startOnboarding()
	if u.win != nil && !u.win.IsDestroyed() {
		u.win.Invalidate()
	}
}

// onboardTitles 是每一步的标题(索引即步号)。
var onboardTitles = [onboardSteps]string{
	"数据与目录", "Agent", "模型供应商", "确认并开始",
}

// onboardingPage 画整页引导:标题 + 当前这一步 + 底部动作。
func (u *UI) onboardingPage(c *mui.Context, tk *theme.Tokens) {
	// Onevra 风格的欢迎/设置向导:暖白玻璃卡片浮在暖色页面上,顶部是赤陶
	// 色标记与标题,中间是真正的 Onevra Stepper 进度条,底部是当前步骤表单。
	// 外面套一层滚动:小窗口放不下整张卡片时,底部按钮仍要能滚出来。
	mui.Scroll(c).Fill().Children(func() {
		mui.Column(c).FillWidth().AlignItems(mui.Center).Padding(space3XL, space2XL).Children(func() {
			card := mui.Column(c).MaxWidth(780).FillWidth().Gap(space2XL).Padding(space4XL).
				Radius(20).Background(tk.BgContainer).Border(1, tk.Border)
			card.Shadow(0, design.SpaceXL, design.Space4XL, -8, mui.RGBA(84, 54, 30, 0.12))
			card.Children(func() {
				mui.Row(c).Gap(spaceXL).AlignItems(mui.Center).Children(func() {
					mui.Row(c).Size(48, 48).Shrink(0).Radius(design.RadiusCard).Center().
						Background(tk.Primary).Shadow(0, design.SpaceSM, design.Space2XL, -4, tk.Primary.Alpha(0.42)).
						Children(func() {
							mui.Icon(c, lucide.Sparkles()).FontSize(24).TextColor(tk.PrimaryForeground)
						})
					mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceXS).Children(func() {
						mui.Text(c, "欢迎使用 A哒").FontSize(24).FontWeight(700).LineHeight(1.25).TextColor(tk.Text)
						mui.Text(c, "分四步把环境配好，之后都能在设置里改。目录留空会跟随默认。").
							FontSize(13).LineHeight(1.5).TextColor(tk.TextSecondary)
					})
				})
				// 真正的 Onevra Stepper + 保留原有可读进度文案(对读屏与测试都友好)。
				mui.Column(c).Gap(spaceLG).Padding(space2XL, space2XL, space2XL, space2XL).
					Radius(design.RadiusCard).Background(tk.PrimaryFillQuaternary).Border(1, tk.BorderSecondary).
					Children(func() {
						steps := make([]components.StepperStep, onboardSteps)
						for i, title := range onboardTitles {
							steps[i] = components.StepperStep{Label: title}
						}
						components.Stepper(c, steps, u.onboardStep, components.StepperOptions{Label: "设置向导进度"})
						mui.Text(c, fmt.Sprintf("第 %d 步,共 %d 步 · %s", u.onboardStep+1, onboardSteps, onboardTitles[u.onboardStep])).
							FontSize(fontCaption).TextColor(tk.TextSecondary)
					})
				switch u.onboardStep {
				case 0:
					u.onboardBase(c, tk)
				case 1:
					u.onboardAgent(c, tk)
				case 2:
					u.onboardModel(c, tk)
				default:
					u.onboardSummary(c, tk)
				}
				if u.onboardErr != "" {
					mui.Text(c, u.onboardErr).FontSize(fontCaption).TextColor(tk.Error)
				}
				u.onboardFooter(c)
			})
		})
	})
}

// onboardFooter 画底部动作:稍后再说、上一步、下一步(最后一步是完成)。
func (u *UI) onboardFooter(c *mui.Context) {
	mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Margin(0, spaceSM, 0, 0).Children(func() {
		if kit.Button(c, "稍后再说", action.ButtonProps{Variant: action.Text}).Clicked() {
			u.skipOnboarding(c)
		}
		mui.Spacer(c)
		if u.onboardStep > 0 {
			if kit.Button(c, "上一步", action.ButtonProps{}).Clicked() {
				u.onboardStep--
				u.onboardErr = ""
			}
		}
		if u.onboardStep < onboardSteps-1 {
			if kit.Button(c, "下一步", action.ButtonProps{Variant: action.Primary}).Clicked() {
				u.onboardAdvance(c)
			}
		} else if kit.Button(c, "完成，开始使用", action.ButtonProps{Variant: action.Primary}).Clicked() {
			u.finishOnboarding(c)
		}
	})
}

// onboardAdvance 校验当前这一步,通过才进入下一步。校验失败的文案留在页面上。
func (u *UI) onboardAdvance(c *mui.Context) {
	var err error
	switch u.onboardStep {
	case 0:
		err = u.checkOnboardDirs(&u.onboard)
	case 1:
		err = u.checkOnboardAgent(&u.onboard)
	case 2:
		err = u.checkOnboardModel(&u.onboard)
	}
	if err != nil {
		u.onboardErr = err.Error()
		c.Invalidate()
		return
	}
	u.onboardErr = ""
	u.onboardStep++
}

// onboardStepHeader 是引导页每一步的标题与常驻说明：19px/600 的步骤名放在最前，
// 下面是该步做什么；后面的字段沿用常规设置的 settingsFieldRowSized 字段行。
func onboardStepHeader(c *mui.Context, tk *theme.Tokens, title, desc string) {
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Text(c, title).FontSize(fontHeading).FontWeight(600).TextColor(tk.Text)
		if desc != "" {
			mui.Text(c, desc).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
		}
	})
}

// onboardBase 是第一步:个人资料 + 两个目录(机器人根目录与家目录根)。
func (u *UI) onboardBase(c *mui.Context, tk *theme.Tokens) {
	d := &u.onboard
	mui.Column(c).Children(func() {
		onboardStepHeader(c, tk, "1. 数据与目录",
			"机器人/项目组的技能与记忆放在数据目录；新建机器人时，在机器人根目录下建项目目录。")
		settingsFieldRowSized(c, "显示名称", "显示在你发送的消息旁；可留空", false, spaceXL, func() {
			stretch(c, func() {
				kit.Input(c, &d.Name, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "你的名字(可留空)",
				})
			})
		})
		settingsFieldRowSized(c, "数据目录", "技能、长期记忆、MCP 与任务清单的根目录；留空跟随默认。", false, spaceXL, func() {
			u.settingsDirPath(c, &d.HomeRoot, "onboard-home", "数据目录", "留空跟随默认")
		})
		settingsFieldRowSized(c, "机器人根目录", "导入机器人时按名字新建项目目录；留空跟随默认。", false, spaceXL, func() {
			u.settingsDirPath(c, &d.BotRoot, "onboard-bots", "机器人根目录", "留空跟随默认")
		})
	})
}

// onboardAgent 是第二步:agent 路径与 preset。preset 必填——它是装配的入口,
// 缺了它机器人起不来,这正是原来的痛处。
func (u *UI) onboardAgent(c *mui.Context, tk *theme.Tokens) {
	d := &u.onboard
	mui.Column(c).Children(func() {
		onboardStepHeader(c, tk, "2. Agent",
			"RPC agent 与 preset；留空时回落到环境变量 ADA_BOT_RUNTIME / ADA_GO_AGENT_PRESET。")
		settingsFieldRowSized(c, "Agent 路径", "ada 可执行文件（或其他 RPC agent）；留空回落到环境变量 ADA_BOT_RUNTIME", false, spaceXL, func() {
			u.settingsPath(c, &d.RuntimePath, "onboard-runtime", "Agent 路径", "选择 ada.exe(可留空)")
		})
		settingsFieldRowSized(c, "Agent preset", "RPC 会话装配用的 preset；传给 ada rpc --preset，留空回落到 ADA_GO_AGENT_PRESET", true, spaceXL, func() {
			u.settingsPath(c, &d.AgentPreset, "onboard-preset", "Agent preset", "选择 rpc preset(必填)")
		})
	})
}

// onboardModel 是第三步:供应商。留空表示跟随 preset;选 OpenAI 兼容时要求 endpoint。
func (u *UI) onboardModel(c *mui.Context, tk *theme.Tokens) {
	d := &u.onboard
	mui.Column(c).Children(func() {
		onboardStepHeader(c, tk, "3. 模型供应商", "留空跟随 preset；填了就用这里的配置覆盖。")
		settingsFieldRowSized(c, "供应商", "跟随 preset，或在这里覆盖为 OpenAI 兼容 / Replay(回放)。", false, spaceXL, func() {
			provider := d.Provider
			kit.Select(c, &provider, field.SelectProps{
				Variant: field.InputOutlined, Options: []field.SelectOption{
					{Value: "", Label: "跟随 preset"},
					{Value: "openai", Label: "OpenAI 兼容"},
					{Value: "replay", Label: "Replay(回放)"},
				},
			})
			d.Provider = provider
		})
		if d.Provider == "openai" {
			settingsFieldRowSized(c, "Endpoint", "OpenAI 兼容接口的 /v1 地址；必须是 http(s) 地址。", false, spaceXL, func() {
				stretch(c, func() {
					kit.Input(c, &d.Endpoint, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "https://api.openai.com/v1",
					})
				})
			})
			settingsFieldRowSized(c, "模型", "填写模型 ID，例如 gpt-4o-mini；可留空。", false, spaceXL, func() {
				stretch(c, func() {
					kit.Input(c, &d.Model, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "例如 gpt-4o-mini(可留空)",
					})
				})
			})
			settingsFieldRowSized(c, "API Key", "保存在本机 config.json；留空时读 ADA_LLM_API_KEY。", false, spaceXL, func() {
				stretch(c, func() {
					input := kit.Input(c, &d.APIKey, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "sk-…",
					})
					input.Password()
				})
			})
		}
	})
}

// onboardSummary 是最后一步:把将写入的配置列出来,确认后才落盘。
func (u *UI) onboardSummary(c *mui.Context, tk *theme.Tokens) {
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
	mui.Column(c).Children(func() {
		onboardStepHeader(c, tk, "4. 确认", "确认后写入设置并进入工作台；之后都能在设置里改，引导不会创建任何机器人或项目组。")
		for _, row := range rows {
			value := row[1]
			settingsFieldRowSized(c, row[0], "", false, spaceXL, func() {
				// 路径可能很长:占满控件列并单行截断,不让摘要把卡片撑宽。
				mui.Text(c, value).FontSize(fontCaption).LineHeight(1.44).TextColor(tk.Text).SingleLine()
			})
		}
	})
}

// orDash 把空值显示成「(默认)」而不是一片空白。
func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（默认）"
	}
	return s
}

// providerLabel 把供应商的存储值翻成界面上的名字。
func providerLabel(v string) string {
	switch v {
	case "openai":
		return "OpenAI 兼容"
	case "replay":
		return "Replay(回放)"
	default:
		return "跟随 preset"
	}
}

// finishOnboarding 校验并写回偏好。目录不存在的默认路径会被建出来(引导页就是
// 把「默认值」落成明确配置),但用户手填的路径必须真实存在,不能凭空创建。
func (u *UI) finishOnboarding(c *mui.Context) {
	d := u.onboard
	u.onboardErr = ""
	if err := u.checkOnboardDirs(&d); err != nil {
		u.onboardErr = err.Error()
		c.Invalidate()
		return
	}
	if err := u.checkOnboardAgent(&d); err != nil {
		u.onboardErr = err.Error()
		c.Invalidate()
		return
	}
	if err := u.checkOnboardModel(&d); err != nil {
		u.onboardErr = err.Error()
		c.Invalidate()
		return
	}
	p := u.App.Prefs
	p.Name = strings.TrimSpace(d.Name)
	p.HomeRoot = strings.TrimSpace(d.HomeRoot)
	p.BotRoot = strings.TrimSpace(d.BotRoot)
	p.RuntimePath = strings.TrimSpace(d.RuntimePath)
	p.AgentPreset = strings.TrimSpace(d.AgentPreset)
	p.Provider = strings.TrimSpace(d.Provider)
	p.Endpoint = strings.TrimSpace(d.Endpoint)
	p.Model = strings.TrimSpace(d.Model)
	p.APIKey = strings.TrimSpace(d.APIKey)
	p.Onboarded = true
	u.App.Prefs = p
	if err := u.App.SavePrefs(); err != nil {
		u.onboardErr = "保存设置失败: " + err.Error()
		c.Invalidate()
		return
	}
	u.onboardActive = false
	u.settings.ResetTo(u.App.Prefs)
	// 引导只落配置:不建机器人,也不建项目组,空工作台交给用户自己开始。
	feedback.ShowToast(c, feedback.ToastProps{Title: "设置完成", Description: "目录、agent 与供应商都已保存;需要时可在设置里再改。", Type: feedback.ToastSuccess})
}

// skipOnboarding 跳过:只记「问过了」,不改任何配置;设置页仍能重新打开引导。
func (u *UI) skipOnboarding(c *mui.Context) {
	p := u.App.Prefs
	p.Onboarded = true
	u.App.Prefs = p
	_ = u.App.SavePrefs()
	u.onboardActive = false
	feedback.ShowToast(c, feedback.ToastProps{Title: "已跳过引导", Description: "可以在设置 → 常规设置里重新运行设置向导。", Type: feedback.ToastInfo})
}

// checkOnboardDirs 校验两个目录:空值跟随默认(不建也不写),非空必须是绝对路径;
// 目录不存在时**建出来**——引导页是把「我要用这个目录」落成配置的地方,让用户
// 先去资源管理器建目录,等于把这一步又推回给他。
func (u *UI) checkOnboardDirs(d *onboardDraft) error {
	for _, item := range []struct {
		label string
		value *string
	}{
		{"数据目录", &d.HomeRoot},
		{"机器人根目录", &d.BotRoot},
	} {
		raw := strings.TrimSpace(*item.value)
		if raw == "" {
			continue
		}
		abs, err := filepath.Abs(raw)
		if err != nil {
			return fmt.Errorf("%s 路径非法: %s", item.label, raw)
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			if mkErr := os.MkdirAll(abs, 0o755); mkErr != nil {
				return fmt.Errorf("%s 无法创建: %s", item.label, abs)
			}
		}
		*item.value = abs
	}
	return nil
}

// checkOnboardAgent 校验 agent:preset 必填(环境变量可替代),两者都必须是文件。
func (u *UI) checkOnboardAgent(d *onboardDraft) error {
	if d.AgentPreset == "" && os.Getenv("ADA_BOT_RUNTIME_ARGS") == "" {
		return fmt.Errorf("Agent preset 必填:留空时只有设置了环境变量 ADA_BOT_RUNTIME_ARGS 才能启动")
	}
	if raw := strings.TrimSpace(d.RuntimePath); raw != "" {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return fmt.Errorf("Agent 路径非法: %s", raw)
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			return fmt.Errorf("Agent 路径不存在或不是文件: %s", abs)
		}
		d.RuntimePath = abs
	}
	if raw := strings.TrimSpace(d.AgentPreset); raw != "" {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return fmt.Errorf("Agent preset 路径非法: %s", raw)
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			return fmt.Errorf("Agent preset 不存在或不是文件: %s", abs)
		}
		d.AgentPreset = abs
	}
	return nil
}

// checkOnboardModel 校验供应商:跟随 preset 时没有要求;OpenAI 兼容必须给 http(s) endpoint。
func (u *UI) checkOnboardModel(d *onboardDraft) error {
	d.Provider = strings.TrimSpace(d.Provider)
	switch d.Provider {
	case "", "openai", "replay":
	default:
		return fmt.Errorf("未知的供应商: %s", d.Provider)
	}
	if d.Provider != "openai" {
		return nil
	}
	parsed, err := url.Parse(strings.TrimSpace(d.Endpoint))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("Endpoint 必须是 http(s) 地址")
	}
	return nil
}
