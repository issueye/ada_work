package app

// 技能的落点与发现规则。
//
// 技能是**目录数据**,发现规则只看几个固定根,所以「给谁建技能」最终一定化成
// 「写到哪个目录」。解绑工作区之后,技能全部落在**家目录**,与项目目录无关:
//
//	项目技能     <项目目录>/skills/ 与 <项目目录>/.ada/skills/   ← 跟着仓库走
//	项目组技能   <家目录>/teams/<组 id>/skills/                  ← 组内成员共享
//	机器人私有   <家目录>/bots/<机器人 id>/skills/               ← 只给它自己
//	插件自带     各插件包里的 skills/                             ← 清单声明
//
// 项目技能留在项目里是刻意的:它是「这个工程开发环境的一部分」,跟着仓库分发才对;
// 机器人自己的技能不该因为换项目就消失,所以进家目录。
//
// ada_go 侧按同一布局装载:宿主把三个绝对路径注入 agent 进程
// (ADA_SKILL_GLOBAL / ADA_SKILL_TEAM / ADA_SKILL_BOT,见 platform/host/cli)。

import (
	"path/filepath"
	"strings"
)

// 技能作用域取值,与 ada_go 的 skill id 前缀同名。
const (
	// SkillScopeWorkspace 表示项目目录里的共享技能(跟着仓库走)。
	SkillScopeWorkspace = "workspace"
	// SkillScopeTeamDir 表示项目组共享技能(组家目录)。
	SkillScopeTeamDir = "team"
	// SkillScopeBotDir 表示只给一个机器人私有(机器人家目录)。
	SkillScopeBotDir = "bot"
)

// skillRoots 是项目目录下的技能根:仓库里的 skills/ 与隐藏的 .ada/skills/。
var skillRoots = []string{"skills", filepath.Join(".ada", "skills")}

// SkillDirs 是「这个机器人能看见哪些技能目录」:项目技能 + 组技能 + 它自己的。
//
// 顺序即优先级展示顺序;同名技能在不同作用域下各算一个(scope 不同,id 带前缀)。
// project 是项目目录(可以是空的:没有项目目录时只剩组与机器人两层)。
func (a *App) SkillDirs(project string, botID int) []skillDir {
	out := make([]skillDir, 0, len(skillRoots)+2)
	if strings.TrimSpace(project) != "" {
		for _, r := range skillRoots {
			out = append(out, skillDir{SkillScopeWorkspace, filepath.Join(project, r)})
		}
	}
	if botID > 0 {
		if t := a.TeamOfBot(botID); t != nil {
			if dir := a.TeamSkillDir(t.ID); dir != "" {
				out = append(out, skillDir{SkillScopeTeamDir, dir})
			}
		}
		if dir := a.BotSkillDir(botID); dir != "" {
			out = append(out, skillDir{SkillScopeBotDir, dir})
		}
	}
	return out
}

// skillDir 是一个技能根与它的作用域。
type skillDir struct {
	scope string
	dir   string
}

// TeamSkillDirOf 返回这个机器人所在组的组技能目录;不在组里返回空串。
func (a *App) TeamSkillDirOf(botID int) string {
	t := a.TeamOfBot(botID)
	if t == nil {
		return ""
	}
	return a.TeamSkillDir(t.ID)
}
