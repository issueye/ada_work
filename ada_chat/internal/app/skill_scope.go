package app

// 技能的落点:技能是**目录数据**,发现规则只看几个固定根,所以「给谁创建」
// 最终一定化成「写到哪个目录」。
//
// 三个落点:
//
//	机器人私有  <工作区>/.ada/bot-skills/<机器人 id>/<技能 id>/SKILL.md
//	项目组共享  <组基准工作区>/skills/<技能 id>/SKILL.md
//	工作区共享  同上；机器人不属于项目组时就是它自己的工作区
//
// 机器人私有为什么还要再套一层机器人 id:项目组成员共享同一个基准工作区,
// 一个共享目录表达不了「只给这个机器人」——这正是「给它建技能却建成了项目组
// 技能」的来源。ada_go 侧按同一布局装载(ADA_SKILL_BOT_ROOT + ADA_BOT_ID,
// 见 platform/host/cli 的 resolveSkillScopes)。

import (
	"path/filepath"
	"strconv"
	"strings"
)

// BotSkillRoot 返回 bot 作用域的根(绝对路径):<工作区>/.ada/bot-skills。
func BotSkillRoot(workspace string) string {
	return filepath.Join(workspace, ".ada", "bot-skills")
}

// BotSkillDir 返回某个机器人私有的技能目录:<工作区>/.ada/bot-skills/<id>。
//
// 目录名用机器人 id 而不是名字:名字可以改,id 不会,改名不会让技能失联。
func BotSkillDir(workspace string, botID int) string {
	return filepath.Join(BotSkillRoot(workspace), strconv.Itoa(botID))
}

// SkillWorkspace 返回「给这个机器人建技能」用的基准工作区。
//
// 它**不看** TaskWorkspace:副本是任务临时的,技能写进去任务结束就没了。
func (a *App) SkillWorkspace(b *Bot) string {
	if b == nil {
		return ""
	}
	if t := a.TeamOfBot(b.ID); t != nil && strings.TrimSpace(t.Workspace) != "" {
		return t.Workspace
	}
	return b.Workspace
}
