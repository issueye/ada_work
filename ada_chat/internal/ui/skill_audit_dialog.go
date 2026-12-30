package ui

// 技能自检对话框:把宿主写到 data/skill-audit.json 的报告、实际执行的动作
// 和 .archive 里的归档放到同一处。用户可以马上跑一次、恢复误归档的技能,
// 或彻底删除不再需要的归档。
//
// 界面只读报告和文件清单,真正的合并/归档规则仍在 app 层(SkillAuditLoop);
// 这里不复制任何判断,避免界面和后台各有一套「什么算过期」。

import (
	"github.com/egoist/mygo/ui"
	"os"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
)

func (u *UI) openSkillAuditDialog() {
	u.skillAuditConfirm = ""
	// 能力弹窗内打开自检:先关能力弹窗,单开不排队不可见
	// (弹窗深度 ≤1);登记返回层,关自检回能力弹窗。
	if u.capsUp {
		u.pushModalReturn("skill-audit", "session-caps", "能力",
			func() { u.capsUp = true })
	}
	u.noteModalOpened("skill-audit")
	u.capsUp = false
	u.skillAuditUp = true
}

func (u *UI) skillAuditDialog(c *hostui.Context) {
	if u.skillAuditUp {
		u.skillAuditContentPush(c, theme.TokensOf(c.Beta()))
	} else {
		u.skillAuditConfirm = ""
	}
	// 大弹窗口径:高度固定窗体 80%,正文区滚动。壳真保留式。
	u.modalPush(c, "skill-audit", &u.skillAuditUp, modalSpec{
		Title: "技能自检", Width: 720, Tall: true, NoFooter: true,
	}, func() {
		br := u.skillAuditBridge()
		br.Builds++
		br.view(u)
	}, nil, func() {
		u.skillAuditUp = false
		u.skillAuditConfirm = ""
		c.Invalidate()
	})
}

// runSkillAuditFromAudit 是对话框里的「立即自检」:只跑当前机器人,手动绕开关闭状态;
// 是否自动处理仍由「只报告」决定。
func (u *UI) runSkillAuditFromAudit(c *hostui.Context, botID int) {
	cfg := u.App.SkillAuditConfig()
	cfg.Enabled = true
	if !u.runSkillAuditAsync(botID, cfg) {
		u.skillAuditNotice = "自检没有完成:技能目录不可读或机器人不存在"
		c.Invalidate()
	}
}

// runSkillAuditFromSettings 用设置表单里的当前值跑一次,不要求先点保存:
// 用户填完周期/只报告后点「立即自检」,应该按眼前这份设置执行。
func (u *UI) runSkillAuditFromSettings(c *hostui.Context) {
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

// skillAuditSettingsSummaryText 是设置页「自检状态」概览一行
// (真保留式快照折算,批 E 第三轮)。
func (u *UI) skillAuditSettingsSummaryText() string {
	bot := u.botForSession(u.App.Current())
	if bot == nil {
		return "选中一个机器人后,这里显示它最近一次自检结果。"
	}
	report, ok := u.App.SkillAuditLastReport(bot.ID)
	if !ok {
		return "还没有自检报告;点「立即自检」马上跑一次。"
	}
	return "最近一次 " + report.GeneratedAt.Format("2006-01-02 15:04") +
		" · 共 " + strconv.Itoa(report.Total) + " 个技能 · 发现 " +
		strconv.Itoa(len(report.Findings)) + " 项 · 处理 " +
		strconv.Itoa(len(report.Actions)) + " 项"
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

func skillAuditKindIcon(kind string) *ui.SVG {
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
