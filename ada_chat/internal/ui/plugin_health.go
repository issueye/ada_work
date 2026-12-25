package ui

// 插件健康面(列表页顶部健康区 + 行内健康标签/展开详情)。
//
// 口径:运行状态只认健康快照(agent 进程 plugin.health + 三个 sidecar
// 的 procplugin Status),不再拿「启停配置」冒充运行状态——启停徽标
// 只说配置意图,健康标签才说进程里实际发生了什么。拉取失败明示错误,
// 无运行中机器人明示空态,两者都不静默、不编造。

import (
	"errors"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
	"ada_chat/procplugin"
)

// healthPageState 是健康区当前该画哪一种面孔。
type healthPageState int

const (
	healthNoBot     healthPageState = iota // 没选机器人
	healthNoProcess                        // 机器人没在跑(空态)
	healthLoading                          // 拉取中且还没有数据
	healthFailed                           // 拉取失败(明示错误)
	healthReady                            // 有快照
)

// resolveHealthPageState 由页面输入折出健康区状态:有快照时即使刷新
// 失败也先画快照(错误行另行明示),没快照时失败/空态/加载互斥。
func resolveHealthPageState(hasBot, noProcess, loading bool, errText string, hasData bool) healthPageState {
	switch {
	case !hasBot:
		return healthNoBot
	case hasData:
		return healthReady
	case noProcess:
		return healthNoProcess
	case errText != "":
		return healthFailed
	case loading:
		return healthLoading
	default:
		return healthLoading
	}
}

// mergePluginHealth 把健康快照并进列表行:同 id 挂到已有行;健康里有、
// 列表里没有的插件(装配失败/等依赖的插件不在 hello caps 里)补一行
// 机器人侧行,否则最该看的失败插件反而看不见。fill 给补行补等级/
// 覆盖等页面口径(可为 nil)。rows 顺序不变,补行按健康快照顺序追加。
func mergePluginHealth(rows []pluginRow, health []app.PluginHealthInfo, fill func(*pluginRow)) []pluginRow {
	if len(health) == 0 {
		return rows
	}
	byID := make(map[string]int, len(rows))
	for i := range rows {
		byID[rows[i].ID] = i
	}
	out := rows
	for _, h := range health {
		h := h
		if i, ok := byID[h.ID]; ok {
			out[i].Health = &h
			out[i].Source |= SourceBot
			out[i].BotKnown = true
			continue
		}
		byID[h.ID] = len(out)
		row := pluginRow{
			ID: h.ID, Name: h.ID, Source: SourceBot, BotKnown: true,
			Enabled: true, Health: &h,
		}
		if fill != nil {
			fill(&row)
		}
		out = append(out, row)
	}
	return out
}

// healthStateLabel 把 fiber 状态词表翻成中文标签;未知词表原样露出,
// 不猜。
func healthStateLabel(state string) string {
	switch state {
	case "active":
		return "运行中"
	case "failed":
		return "已失败"
	case "pending":
		return "等待依赖"
	case "loading":
		return "装载中"
	case "unloading":
		return "卸载中"
	case "disposed":
		return "已卸载"
	default:
		return state
	}
}

// healthTagColor 是健康标签颜色:绿=运行中,红=失败,橙=等待/过渡,
// 灰=已卸载/未知。
func healthTagColor(state string) display.TagColor {
	switch state {
	case "active":
		return display.TagSuccess
	case "failed":
		return display.TagError
	case "pending", "loading", "unloading":
		return display.TagWarning
	default:
		return display.TagGray
	}
}

// pluginHealthDetailLine 是行内展开的健康详情一行:状态/重载/实例/
// 服务/副作用/最近错误。没有健康数据返回空串(展开区不画假详情)。
func pluginHealthDetailLine(h *app.PluginHealthInfo) string {
	if h == nil {
		return ""
	}
	parts := []string{"运行状态 " + healthStateLabel(h.State)}
	parts = append(parts, "重载 "+strconv.Itoa(h.Reloads)+" 次")
	if h.Fibers > 1 {
		parts = append(parts, "实例 "+strconv.Itoa(h.Fibers)+" 个")
	}
	if len(h.Services) > 0 {
		parts = append(parts, "服务 "+strings.Join(h.Services, " · "))
	}
	if h.Effects > 0 {
		parts = append(parts, "副作用登记 "+strconv.Itoa(h.Effects))
	}
	if h.Error != "" {
		parts = append(parts, "最近错误 "+h.Error)
	}
	return strings.Join(parts, "　")
}

// sidecarHealthRow 是一个 sidecar 的健康行(与插件健康同一区展示,
// 状态词表对齐:运行中/未启动/退避中/启动中)。
type sidecarHealthRow struct {
	Name   string
	State  string // 中文标签
	Detail string
	Bad    bool // 退避/崩溃过,标签标红
}

// sidecarHealthRows 从插件宿主读三个 sidecar 的结构化状态;ada_index
// 的覆盖率/generation 复用 IndexDetail(进程管理 Detail 同一份数据),
// 不在这里另算。宿主未就绪时返回 nil,调用方明示。
func (u *UI) sidecarHealthRows() []sidecarHealthRow {
	if u.Plugins == nil {
		return nil
	}
	return []sidecarHealthRow{
		sidecarRow("computer_use", u.Plugins.ComputerHealth(), ""),
		sidecarRow("PTY 终端 · ada_kako", u.Plugins.TerminalHealth(), ""),
		sidecarRow("ada_index 索引", u.Plugins.IndexHealth(), u.Plugins.IndexDetail()),
	}
}

func sidecarRow(name string, st procplugin.ProcessStatus, detail string) sidecarHealthRow {
	label := "未启动"
	switch {
	case st.InBackoff:
		label = "退避中"
	case st.Running && st.State == "starting":
		label = "启动中"
	case st.Running:
		label = "运行中"
	}
	parts := []string{}
	if st.PID > 0 {
		parts = append(parts, "PID "+strconv.Itoa(st.PID))
	}
	if st.RestartCount > 0 {
		parts = append(parts, "意外退出 "+strconv.Itoa(st.RestartCount)+" 次")
	}
	if st.ConsecutiveCrashes > 0 {
		parts = append(parts, "连续崩溃 "+strconv.Itoa(st.ConsecutiveCrashes)+" 次")
	}
	if st.InBackoff && !st.BackoffUntil.IsZero() {
		parts = append(parts, time.Until(st.BackoffUntil).Round(time.Second).String()+" 后可重试")
	}
	if st.DroppedEvents > 0 {
		parts = append(parts, "丢弃事件 "+strconv.FormatInt(st.DroppedEvents, 10))
	}
	if st.LastExitError != "" {
		parts = append(parts, "最近退出 "+st.LastExitError)
	}
	if detail != "" {
		parts = append(parts, detail)
	}
	return sidecarHealthRow{
		Name: name, State: label, Detail: strings.Join(parts, " · "),
		Bad: st.InBackoff || st.ConsecutiveCrashes > 0,
	}
}

// ensurePluginHealth 在健康快照过期(打开列表页/切机器人/点刷新)时
// 异步拉取;结果经 dispatch 回 UI 线程。无机器人不拉(空态由视图画)。
func (u *UI) ensurePluginHealth(bot *app.Bot) {
	if bot == nil || u.App == nil || u.pluginHealthLoading {
		return
	}
	if !u.pluginHealthStale && u.pluginHealthBotID == bot.ID {
		return
	}
	u.pluginHealthLoading = true
	u.pluginHealthStale = false
	botID := bot.ID
	work := func() ([]app.PluginHealthInfo, error) { return u.App.PluginHealth(botID) }
	apply := func(list []app.PluginHealthInfo, err error) {
		u.pluginHealthLoading = false
		u.pluginHealthBotID = botID
		u.pluginHealthNoProcess = errors.Is(err, app.ErrNoRunningBotProcess)
		switch {
		case err == nil:
			u.pluginHealth = list
			u.pluginHealthErr = ""
		case u.pluginHealthNoProcess:
			u.pluginHealth = nil
			u.pluginHealthErr = ""
		default:
			// 拉取失败明示,不清旧快照:旧数据 + 错误行比空白诚实。
			u.pluginHealthErr = err.Error()
		}
	}
	if u.dispatch == nil {
		list, err := work()
		apply(list, err)
		return
	}
	go func() {
		list, err := work()
		u.dispatch(func() { apply(list, err) })
	}()
}

// pluginHealthSection 画列表页顶部的运行健康区:机器人插件汇总 +
// sidecar 三行 + 刷新。行内展开,不用弹窗;窄窗靠 Wrap 换行不挤叠。
func (u *UI) pluginHealthSection(c *mui.Context, tk *theme.Tokens, bot *app.Bot) {
	hasData := bot != nil && u.pluginHealthBotID == bot.ID && u.pluginHealth != nil
	state := resolveHealthPageState(bot != nil,
		bot != nil && u.pluginHealthBotID == bot.ID && u.pluginHealthNoProcess,
		u.pluginHealthLoading, u.pluginHealthErr, hasData)
	mui.Column(c).Gap(spaceSM).Padding(spaceXL, space2XL).Radius(design.RadiusCard).
		Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
		mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.CheckCircle()).FontSize(14).TextColor(tk.TextSecondary)
			mui.Text(c, "运行健康").FontSize(fontBody).FontWeight(600).TextColor(tk.Text).SingleLine()
			if state == healthReady {
				mui.Text(c, healthSummary(u.pluginHealth)).FontSize(fontCaption).
					TextColor(tk.TextTertiary).SingleLine()
			}
			mui.Spacer(c)
			label := "刷新健康"
			if u.pluginHealthLoading {
				label = "拉取中…"
			}
			if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.pluginHealthLoading {
				u.pluginHealthStale = true
				c.Invalidate()
			}
		})
		switch state {
		case healthNoBot:
			mui.Text(c, "当前对话还没有绑定机器人：选一个机器人并启动它，这里显示其 agent 进程的插件运行状态。").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
		case healthNoProcess:
			mui.Text(c, "当前机器人没有运行中的进程：启动机器人后点「刷新健康」，这里显示每个插件的运行状态、最近错误与重载次数。").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
		case healthLoading:
			mui.Text(c, "正在拉取插件健康…").FontSize(fontCaption).TextColor(tk.TextTertiary)
		case healthFailed:
			mui.Text(c, "插件健康拉取失败："+u.pluginHealthErr).
				FontSize(fontCaption).TextColor(tk.Error)
		case healthReady:
			if u.pluginHealthErr != "" {
				mui.Text(c, "刷新失败（下面是上次快照）："+u.pluginHealthErr).
					FontSize(fontCaption).TextColor(tk.Error)
			}
			if len(u.pluginHealth) == 0 {
				mui.Text(c, "agent 进程里没有任何插件实例。").
					FontSize(fontCaption).TextColor(tk.TextTertiary)
			}
		}
		// sidecar 与插件健康同一区:它们是桌面侧独立进程,不随机器人
		// 进程启停,所以无机器人时也照常显示。
		rows := u.sidecarHealthRows()
		if rows == nil {
			mui.Text(c, "sidecar 健康不可用：插件宿主未就绪。").
				FontSize(fontCaption).TextColor(tk.TextTertiary)
			return
		}
		for _, r := range rows {
			r := r
			mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
				mui.Icon(c, lucide.Cpu()).FontSize(13).TextColor(tk.TextTertiary)
				mui.Text(c, r.Name).FontSize(fontCaption).TextColor(tk.TextSecondary).SingleLine()
				color := display.TagGray
				if r.State == "运行中" {
					color = display.TagSuccess
				} else if r.Bad {
					color = display.TagError
				}
				kit.Tag(c, r.State, display.TagProps{
					Variant: display.TagBorderless, Color: color, Size: theme.Small,
				})
				if r.Detail != "" {
					mui.Text(c, r.Detail).FontSize(fontCaption).TextColor(tk.TextTertiary)
				}
			})
		}
	})
}

// healthSummary 是健康区标题旁的一行汇总计数。
func healthSummary(health []app.PluginHealthInfo) string {
	counts := map[string]int{}
	for _, h := range health {
		counts[h.State]++
	}
	parts := []string{"共 " + strconv.Itoa(len(health)) + " 个插件"}
	for _, state := range []string{"active", "failed", "pending", "loading", "unloading", "disposed"} {
		if counts[state] > 0 {
			parts = append(parts, healthStateLabel(state)+" "+strconv.Itoa(counts[state]))
		}
	}
	return strings.Join(parts, " · ")
}
