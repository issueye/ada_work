package ui

// 插件动态发现与 consent 行内确认的界面侧(批 G3)。
//
// 时序:机器人进程激活成功发 topic/plugin/activated,待同意发
// topic/plugin/consent-pending;app 宿主在 bus publish 处理里
// 识别并回调 onPluginNotice(UI 线程,只做缓存失效+起异步)。
// activated 的异步段重扫插件目录挂载面板、重新 hello 刷新
// 工具明细;consent-pending 只重读记录文件,待同意项在插件
// 列表对应行内展示。无事件时列表页「刷新」走同一条重扫。
//
// consent 决定只改记录文件(弹窗深度 0,行内二次确认):同意后
// 不新造传输通道,文案明示让机器人再次激活续跑。待同意项读
// 文件展示,桌面重启后仍在。

import (
	"log"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// onPluginNotice 是激活/待同意通知的 UI 线程入口:先让列表
// 缓存失效(等级扫描/落点诊断/健康/待同意记录),重活异步做,
// 完成后再 dispatch 一帧。钩子必须快速返回——它站在机器人
// bus.publish 的 OnUI 投递里,堵住会拖住 agent 的工具调用。
func (u *UI) onPluginNotice(notice app.PluginNotice) {
	u.invalidatePluginCaches()
	switch notice.Topic {
	case app.TopicPluginConsentPending:
		// 待同意按机器人记录:列表只展示当前机器人的申请,
		// 不是当前机器人时明示先切换,免得用户找不到行。
		u.pluginNoticeText = "插件 " + notice.PluginID + " 有待同意的权限申请,在插件列表对应行内确认。"
		if u.App != nil {
			if bot := u.App.BotByID(notice.BotID); bot != nil {
				if cur := u.App.Current(); cur == nil || cur.BotID != notice.BotID {
					u.pluginNoticeText = "机器人 " + bot.Name + " 的插件 " + notice.PluginID +
						" 有待同意的权限申请:切换到该机器人后在插件列表对应行内确认。"
				}
			}
		}
		u.dispatchUI(func() {})
	case app.TopicPluginActivated:
		u.pluginNoticeText = "插件 " + notice.PluginID + " 已激活,正在重扫挂载面板并刷新工具明细…"
		// 重扫排到下一帧 UI 线程:装载要读停用表/consent 记录,
		// 与启停装载同口径在 UI 线程串行,不和界面改动竞态;
		// 钩子本身先返回,不堵 agent 的 bus.publish。
		u.dispatchUI(func() { u.handlePluginActivated(notice) })
	}
}

// handlePluginActivated 在 UI 线程重扫挂载面板;重新 hello
// 刷新明细走异步(等 RPC 不能堵界面),完成后 dispatch 一帧。
// hello 失败(进程已停等)只记日志,不回滚已挂载面板。
func (u *UI) handlePluginActivated(notice app.PluginNotice) {
	var notes []string
	if u.Plugins != nil {
		res := u.Plugins.Rescan(notice.PluginID, notice.Dir, notice.Scope)
		notes = append(notes, res.Notes...)
		for _, err := range res.Errors {
			log.Printf("[plugin] 激活后重扫: %v", err)
			notes = append(notes, "重扫提示:"+err.Error())
		}
		if len(res.Blocked) > 0 {
			notes = append(notes, "插件 "+strings.Join(res.Blocked, "、")+" 有待同意的权限申请,同意前不挂载面板。")
		}
	}
	text := "插件 " + notice.PluginID + " 已激活,插件列表与工具明细已刷新。"
	if notice.Scope == "workspace" {
		text = "插件 " + notice.PluginID + " 已在项目层激活:桌面不扫描项目层,面板不会挂载,工具明细已刷新。"
	}
	if len(notes) > 0 {
		text += " " + strings.Join(notes, " ")
	}
	u.invalidatePluginCaches()
	u.pluginNoticeText = text
	u.refreshCapsAsync(notice.BotID)
}

// refreshCapsAsync 异步重新 hello 刷新工具明细,完成后让列表
// 缓存失效并重绘一帧。
func (u *UI) refreshCapsAsync(botID int) {
	if u.App == nil || botID <= 0 {
		return
	}
	go func() {
		if err := u.App.RefreshBotCaps(botID); err != nil {
			log.Printf("[plugin] 刷新工具明细失败: %v", err)
		}
		u.dispatchUI(func() { u.invalidatePluginCaches() })
	}()
}

// refreshPlugins 是无事件时的手动刷新:重扫目录(新插件挂载、
// 已删除插件移除)、重读待同意记录、重新 hello 刷新明细。
func (u *UI) refreshPlugins(bot *app.Bot) {
	u.invalidatePluginCaches()
	u.pluginNoticeText = "正在刷新插件列表…"
	botID := 0
	if bot != nil {
		botID = bot.ID
	}
	// 与激活重扫同口径:排到下一帧 UI 线程串行装载。
	u.dispatchUI(func() {
		var notes []string
		if u.Plugins != nil {
			res := u.Plugins.Rescan("", "", "")
			notes = append(notes, res.Notes...)
			for _, err := range res.Errors {
				log.Printf("[plugin] 手动刷新重扫: %v", err)
				notes = append(notes, "重扫提示:"+err.Error())
			}
		}
		text := "插件列表已刷新。"
		if len(notes) > 0 {
			text += " " + strings.Join(notes, " ")
		}
		u.invalidatePluginCaches()
		u.pluginNoticeText = text
		u.refreshCapsAsync(botID)
	})
}

// invalidatePluginCaches 让插件列表的全部读盘缓存失效;只在
// UI 线程调用(缓存字段由 UI 线程独占)。
func (u *UI) invalidatePluginCaches() {
	u.pluginLevelCache = nil
	u.pluginLevelCacheKey = ""
	u.pluginMisplacedCache = nil
	u.pluginMisplacedCacheKey = ""
	u.pluginHealthStale = true
	u.pluginConsentLoaded = false
}

// dispatchUI 把 fn 送回 UI 线程并请求重绘;没有 dispatch 时
// 同步执行(测试/嵌入)。
func (u *UI) dispatchUI(fn func()) {
	if u.dispatch == nil {
		fn()
		return
	}
	u.dispatch(fn)
}

// cachedPluginConsent 返回当前机器人待同意记录;未读或机器人
// 变化时读文件。读失败明示在列表页,不静默当成没有申请。
func (u *UI) cachedPluginConsent(bot *app.Bot) []app.PluginConsentRecord {
	if bot == nil || u.App == nil {
		return nil
	}
	if u.pluginConsentLoaded && u.pluginConsentBotID == bot.ID {
		return u.pluginConsent
	}
	records, err := u.App.PluginConsentPending(bot.ID)
	u.pluginConsent = records
	u.pluginConsentBotID = bot.ID
	u.pluginConsentLoaded = true
	u.pluginConsentErr = ""
	if err != nil {
		u.pluginConsentErr = err.Error()
		log.Printf("[plugin] 读取待同意记录失败: %v", err)
	}
	return records
}

// consentLevel 把记录的 scope 折成等级标注;未知 scope 按未知。
func consentLevel(scope string) pluginLevel {
	switch scope {
	case "global":
		return levelGlobal
	case "shared":
		return levelShared
	case "workspace":
		return levelWorkspace
	case "private":
		return levelPrivate
	}
	return levelUnknown
}

// consentExpansionLabel 把一条扩大条目翻成人话:前缀是权限面
// 类别,后面是具体条目。未知前缀原样展示,不吞信息。
func consentExpansionLabel(item string) string {
	kind, value, ok := strings.Cut(item, ":")
	if !ok {
		return item
	}
	switch kind {
	case "caps":
		return "能力 " + value
	case "host":
		return "宿主命名空间 " + value
	case "hostMethods":
		return "宿主方法 " + value
	case "ui":
		return "界面能力 " + value
	case "assets":
		return "资产下载 " + value
	}
	return item
}

// pluginConsentSection 画一行内的待同意区:申请明细(expansion
// 逐条)、落点、同意/拒绝行内二次确认。弹窗深度 0;窄窗靠
// Wrap 与文本换行,不挤叠。
func (u *UI) pluginConsentSection(c *mui.Context, tk *theme.Tokens, r pluginRow, bot *app.Bot) {
	rec := r.Consent
	if rec == nil || bot == nil {
		return
	}
	key := rec.PluginID + "\x00" + rec.Dir
	confirm := u.pluginConsentConfirm[key]
	mui.Column(c).Gap(spaceSM).Padding(spaceLG, spaceXL).Radius(design.RadiusCard).
		Background(tk.BgContainer).Border(1, tk.Warning).Children(func() {
		mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.ShieldAlert()).FontSize(14).TextColor(tk.Warning)
			mui.Text(c, "待同意:机器人申请激活这个插件的新增权限").FontSize(fontBody).
				FontWeight(600).TextColor(tk.Text)
		})
		if len(rec.Expansion) > 0 {
			mui.Text(c, "新增权限明细:").FontSize(fontCaption).TextColor(tk.TextSecondary)
			for _, item := range rec.Expansion {
				mui.Text(c, "· "+consentExpansionLabel(item)).FontSize(fontCaption).
					TextColor(tk.TextSecondary).LineHeight(1.5)
			}
		} else {
			mui.Text(c, "新增权限明细:(记录里没有扩大条目,同意前请核对插件目录)").
				FontSize(fontCaption).TextColor(tk.TextSecondary).LineHeight(1.5)
		}
		mui.Text(c, "落点:"+rec.Dir+"（"+consentLevel(rec.Scope).Label()+"层）").
			FontSize(fontCaption).TextColor(tk.TextTertiary).LineHeight(1.5)
		if rec.Scope == "workspace" {
			mui.Text(c, "项目层插件的面板不会在桌面挂载(桌面不扫描项目层);同意后机器人侧工具可激活。").
				FontSize(fontCaption).TextColor(tk.TextTertiary).LineHeight(1.5)
		}
		switch confirm {
		case "approve":
			mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
				mui.Text(c, "确认同意以上权限?同意后请让机器人再次激活这个插件。").
					FontSize(fontCaption).TextColor(tk.TextSecondary)
				if kit.Button(c, "确认同意", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
					u.decidePluginConsent(c, bot, rec, true)
					return
				}
				if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small}).Clicked() {
					delete(u.pluginConsentConfirm, key)
					c.Invalidate()
				}
			})
		case "reject":
			mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
				mui.Text(c, "确认拒绝?同一权限面机器人不会再重复申请。").
					FontSize(fontCaption).TextColor(tk.TextSecondary)
				if kit.Button(c, "确认拒绝", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
					u.decidePluginConsent(c, bot, rec, false)
					return
				}
				if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small}).Clicked() {
					delete(u.pluginConsentConfirm, key)
					c.Invalidate()
				}
			})
		default:
			mui.Row(c).Gap(spaceSM).Wrap().AlignItems(mui.Center).Children(func() {
				if kit.Button(c, "同意", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Clicked() {
					if u.pluginConsentConfirm == nil {
						u.pluginConsentConfirm = map[string]string{}
					}
					u.pluginConsentConfirm[key] = "approve"
					c.Invalidate()
					return
				}
				if kit.Button(c, "拒绝", action.ButtonProps{Size: theme.Small}).Clicked() {
					if u.pluginConsentConfirm == nil {
						u.pluginConsentConfirm = map[string]string{}
					}
					u.pluginConsentConfirm[key] = "reject"
					c.Invalidate()
				}
			})
		}
	})
}

// decidePluginConsent 写回决定并明示下一步:同意后没有新传输
// 通道,靠 agent 再次调 plugin_activate 续跑,文案说清。
func (u *UI) decidePluginConsent(c *mui.Context, bot *app.Bot, rec *app.PluginConsentRecord, approve bool) {
	if u.App == nil || bot == nil || rec == nil {
		return
	}
	if err := u.App.DecidePluginConsent(bot.ID, rec.PluginID, rec.Dir, approve); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "记录插件同意决定失败", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	delete(u.pluginConsentConfirm, rec.PluginID+"\x00"+rec.Dir)
	u.pluginConsentLoaded = false
	if approve {
		feedback.ShowToast(c, feedback.ToastProps{
			Title:       "已同意插件 " + rec.PluginID + " 的权限申请",
			Description: "请在对话里告诉机器人已同意,让它再次调用 plugin_activate 激活;激活后面板会自动挂载。",
			Type:        feedback.ToastInfo,
		})
		u.pluginNoticeText = "已同意插件 " + rec.PluginID + ":请让机器人再次激活它,激活后面板会自动挂载。"
	} else {
		feedback.ShowToast(c, feedback.ToastProps{
			Title:       "已拒绝插件 " + rec.PluginID + " 的权限申请",
			Description: "同一权限面机器人不会再重复申请;权限面变化后才会重新请求。",
			Type:        feedback.ToastInfo,
		})
		u.pluginNoticeText = "已拒绝插件 " + rec.PluginID + " 的权限申请。"
	}
	c.Invalidate()
}
