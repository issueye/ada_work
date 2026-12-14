package ui

// 首次引导页:第一次启动、一个机器人都还没有时,先把「数据放哪、agent 用哪个
// preset、模型走哪个供应商」这三件事配好,而不是让用户对着空对话区自己摸索。
//
// 与设置弹窗的关系:两者写的是同一份 Prefs,但引导页是**整页**不是弹窗——它要在
// 还没有任何内容可看时占住主区;设置页里的「重新运行设置向导」也回到这一页。

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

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
// 用户直接点完成就等于把默认值落成明确配置。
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
	u.onboardErr = ""
	u.onboardActive = true
}

// onboardingPage 画整页引导:标题 + 三块配置 + 底部动作。
func (u *UI) onboardingPage(c *mui.Context, tk *theme.Tokens) {
	// 整页只有一张卡片:没有内容可看时,把注意力收在一处,不让空白区域分散它。
	// 外面套一层滚动:小窗口(768 高)放不下整张卡片时,底部按钮仍要能滚出来。
	mui.Scroll(c).Fill().Children(func() {
		mui.Column(c).FillWidth().AlignItems(mui.Center).Padding(24).Children(func() {
			mui.Column(c).MaxWidth(580).FillWidth().Gap(16).Padding(28, 26, 28, 24).
				Radius(tk.BorderRadiusLG).Background(tk.BgContainer).Children(func() {
				display.Text(c, "欢迎使用 Ada Chat", display.TextProps{Heading: 2})
				mui.Text(c, "先把三件事配好,之后都能在设置里改。目录留空会跟随默认,直接点完成即可。").
					FontSize(12).TextColor(tk.TextSecondary)
				u.onboardBase(c, tk)
				u.onboardAgent(c, tk)
				u.onboardModel(c, tk)
				if u.onboardErr != "" {
					mui.Text(c, u.onboardErr).FontSize(12).TextColor(tk.Error)
				}
				mui.Row(c).Gap(8).AlignItems(mui.Center).Margin(0, 4, 0, 0).Children(func() {
					if action.Button(c, "稍后再说", action.ButtonProps{Variant: action.Text}).Clicked() {
						u.skipOnboarding(c)
					}
					mui.Spacer(c)
					if action.Button(c, "完成，开始使用", action.ButtonProps{}).Clicked() {
						u.finishOnboarding(c)
					}
				})
			})
		})
	})
}

// onboardLabel 是引导页里输入框上方的小标题:field.Input 的 Label 在空值时不可见,
// 引导页必须让人一眼知道这行在填什么,所以自己画一行标题。
func onboardLabel(c *mui.Context, tk *theme.Tokens, text string) {
	mui.Text(c, text).FontSize(12).FontWeight(600).TextColor(tk.TextSecondary)
}

// onboardBase 是第一块:个人资料 + 两个目录(机器人根目录与家目录根)。
func (u *UI) onboardBase(c *mui.Context, tk *theme.Tokens) {
	d := &u.onboard
	botField(c, tk, "1. 数据与目录", false, "机器人/项目组的技能与记忆放数据目录;新建机器人时在机器人根目录下建项目目录", func() {
		mui.Column(c).Gap(10).Children(func() {
			mui.Column(c).Gap(4).Children(func() {
				onboardLabel(c, tk, "显示名称")
				stretch(c, func() {
					field.Input(c, &d.Name, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "你的名字(可留空)",
					})
				})
			})
			mui.Column(c).Gap(4).Children(func() {
				onboardLabel(c, tk, "数据目录")
				u.settingsDirPath(c, &d.HomeRoot, "onboard-home", "数据目录", "留空跟随默认")
			})
			mui.Column(c).Gap(4).Children(func() {
				onboardLabel(c, tk, "机器人根目录")
				u.settingsDirPath(c, &d.BotRoot, "onboard-bots", "机器人根目录", "留空跟随默认")
			})
		})
	})
}

// onboardAgent 是第二块:agent 路径与 preset。preset 必填——它是装配的入口,
// 缺了它机器人起不来,这正是原来的痛处。
func (u *UI) onboardAgent(c *mui.Context, tk *theme.Tokens) {
	d := &u.onboard
	botField(c, tk, "2. Agent", true, "RPC agent 与 preset;留空时回落到环境变量 ADA_BOT_RUNTIME / ADA_GO_AGENT_PRESET", func() {
		mui.Column(c).Gap(10).Children(func() {
			mui.Column(c).Gap(4).Children(func() {
				onboardLabel(c, tk, "Agent 路径")
				u.settingsPath(c, &d.RuntimePath, "onboard-runtime", "Agent 路径", "选择 ada.exe(可留空)")
			})
			mui.Column(c).Gap(4).Children(func() {
				onboardLabel(c, tk, "Agent preset")
				u.settingsPath(c, &d.AgentPreset, "onboard-preset", "Agent preset", "选择 rpc preset(必填)")
			})
		})
	})
}

// onboardModel 是第三块:供应商。留空表示跟随 preset;选 OpenAI 兼容时要求 endpoint。
func (u *UI) onboardModel(c *mui.Context, tk *theme.Tokens) {
	d := &u.onboard
	botField(c, tk, "3. 模型供应商", false, "留空跟随 preset;填了就用这里的配置覆盖", func() {
		mui.Column(c).Gap(10).Children(func() {
			provider := d.Provider
			mui.Column(c).Gap(4).Children(func() {
				onboardLabel(c, tk, "供应商")
				field.Select(c, &provider, field.SelectProps{
					Variant: field.InputOutlined, Options: []field.SelectOption{
						{Value: "", Label: "跟随 preset"},
						{Value: "openai", Label: "OpenAI 兼容"},
						{Value: "replay", Label: "Replay(回放)"},
					},
				})
			})
			d.Provider = provider
			if d.Provider == "openai" {
				mui.Column(c).Gap(4).Children(func() {
					onboardLabel(c, tk, "Endpoint")
					stretch(c, func() {
						field.Input(c, &d.Endpoint, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "https://api.openai.com/v1",
						})
					})
				})
				mui.Column(c).Gap(4).Children(func() {
					onboardLabel(c, tk, "模型")
					stretch(c, func() {
						field.Input(c, &d.Model, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "例如 gpt-4o-mini(可留空)",
						})
					})
				})
				mui.Column(c).Gap(4).Children(func() {
					onboardLabel(c, tk, "API Key")
					stretch(c, func() {
						input := field.Input(c, &d.APIKey, field.InputProps{
							Variant: field.InputOutlined, Placeholder: "sk-…",
						})
						input.Password()
					})
				})
			}
		})
	})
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
	if d.Provider == "openai" {
		if parsed, err := url.Parse(strings.TrimSpace(d.Endpoint)); err != nil || parsed.Host == "" ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") {
			u.onboardErr = "Endpoint 必须是 http(s) 地址"
			c.Invalidate()
			return
		}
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

// sameOnboardPath 比较两个路径是否指向同一处(Windows 大小写不敏感)。
func sameOnboardPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if filepath.Clean(aa) == filepath.Clean(bb) {
		return true
	}
	if os.PathSeparator == '\\' {
		return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
	}
	return false
}
