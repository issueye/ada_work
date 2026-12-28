package ui

// 首次引导页:第一次启动、一个机器人都还没有时,分四步把「数据放哪、agent 用哪个
// preset、模型走哪个供应商」配好。每一步只问一件事,上一步/下一步可来回修改。
//
// 与设置页的关系:两者写的是同一份 Prefs,但引导页是**整页**不是弹窗——它要在
// 还没有任何内容可看时占住主区;设置页里的「重新运行设置向导」也回到这一页。
//
// 引导**不创建任何机器人**:初始化只落配置,空工作台由用户自己决定先加什么。

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	mui "ada_chat/internal/mui"
	"ada_chat/internal/lobe/feedback"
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
	// 引导只落配置:不建机器人,空工作台交给用户自己开始。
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
