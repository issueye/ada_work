package app

// 项目组导出/导入:一个项目组包(.adateam,zip)装着组的资料与它的**家目录**。
//
// 与机器人包同一套思路(见 bot_bundle.go),但内容不同:
//
//	manifest.json          资料与统计(format/version/team/skills/memorySize)
//	files/skills/...       组共享技能
//	files/memory.json      团队共享记忆
//	files/MEMORY.md        渲染出来的记忆摘要
//	files/plugins/...      组共享插件(可选)
//
// 刻意不含:项目目录路径、组的 id、成员机器人(它们各自有身份与家目录,导入时自己入组)、
// MCP 配置(可能含 token)、tasks/ 与 copies/(任务产物与副本是运行时数据,体积也大)。

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	// TeamBundleFormat 是项目组包的格式标记;不认识就拒绝导入。
	TeamBundleFormat = "ada-chat-team"
	// TeamBundleVersion 是项目组包的版本;字段语义变化时升版本。
	TeamBundleVersion = 1
	// TeamBundleExt 是项目组包的默认扩展名(.adateam 本质是 zip)。
	TeamBundleExt = ".adateam"
)

// TeamBundleInfo 是包里的项目组资料:不含本机路径、id 与成员。
type TeamBundleInfo struct {
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	Icon         string `json:"icon,omitempty"`
	Color        string `json:"color,omitempty"`
	SharePlugins bool   `json:"sharePlugins,omitempty"`
	Isolation    string `json:"isolation,omitempty"`
}

// TeamBundleManifest 是项目组包 manifest.json 的形状。
type TeamBundleManifest struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	ExportedAt time.Time      `json:"exportedAt"`
	App        string         `json:"app,omitempty"`
	Team       TeamBundleInfo `json:"team"`
	Skills     int            `json:"skills,omitempty"`
	MemorySize int64          `json:"memorySize,omitempty"`
}

// TeamBundleInfoOf 把项目组资料折成可导出的形状。
func TeamBundleInfoOf(t *Team) TeamBundleInfo {
	if t == nil {
		return TeamBundleInfo{}
	}
	return TeamBundleInfo{
		Name:         t.Name,
		Description:  t.Description,
		Icon:         t.Icon,
		Color:        t.Color,
		SharePlugins: t.SharePlugins,
		Isolation:    normalizeTeamIsolation(t.Isolation),
	}
}

// ExportTeam 把项目组导出到 dst,返回包里的清单(用于提示导出了什么)。
func (a *App) ExportTeam(id int, dst string) (TeamBundleManifest, error) {
	team := a.TeamByID(id)
	if team == nil {
		return TeamBundleManifest{}, fmt.Errorf("项目组不存在")
	}
	home := a.TeamHome(team.ID)
	if strings.TrimSpace(home) == "" {
		return TeamBundleManifest{}, fmt.Errorf("项目组没有家目录")
	}
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return TeamBundleManifest{}, fmt.Errorf("请选择保存位置")
	}
	if !strings.HasSuffix(strings.ToLower(dst), TeamBundleExt) {
		dst += TeamBundleExt
	}
	files, skills, memSize, err := collectHomeFiles(home, bundleCollectOpts{
		// 运行时数据与可能含 token 的配置不进包。
		skipDirs:  []string{"tasks", "copies"},
		skipFiles: []string{"mcp.json"},
		memFile:   "memory.json",
	})
	if err != nil {
		return TeamBundleManifest{}, err
	}
	man := TeamBundleManifest{
		Format: TeamBundleFormat, Version: TeamBundleVersion, ExportedAt: time.Now().UTC(),
		App: "ada_chat", Team: TeamBundleInfoOf(team), Skills: skills, MemorySize: memSize,
	}
	if err := writeBundle(dst, man, files); err != nil {
		return TeamBundleManifest{}, err
	}
	return man, nil
}

// ImportTeam 读取项目组包:新建一个空组(成员自己入组),把包里的文件写进它的家目录。
//
// 与机器人导入一样,项目组也要有个「项目目录」才有意义:在「机器人根目录」下按名字
// 新建一个,用户之后可以在「编辑项目组」里改成自己的仓库。名字重名时自动加序号。
func (a *App) ImportTeam(src string) (*Team, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("请选择项目组包")
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, fmt.Errorf("打开项目组包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()

	man, err := readTeamManifest(zr)
	if err != nil {
		return nil, err
	}
	entries, err := planBundleFiles(zr)
	if err != nil {
		return nil, err
	}
	ws, created, err := a.prepareImportWorkspace(man.Team.Name)
	if err != nil {
		return nil, err
	}
	share := man.Team.SharePlugins
	team, err := a.CreateTeam(TeamInput{
		Name:         uniqueTeamName(a, man.Team.Name),
		Description:  man.Team.Description,
		Icon:         man.Team.Icon,
		Color:        man.Team.Color,
		SharePlugins: &share,
		Isolation:    man.Team.Isolation,
		Workspace:    ws,
		// 家目录留空:按新组 id 落在数据目录下;用户之后可以改成自己的目录。
	})
	if err != nil {
		if created {
			_ = os.RemoveAll(ws)
		}
		return nil, fmt.Errorf("创建项目组失败: %w", err)
	}
	home := a.TeamHome(team.ID)
	if err := extractBundleFiles(entries, home); err != nil {
		_ = a.DeleteTeam(team.ID)
		if created {
			_ = os.RemoveAll(ws)
		}
		return nil, err
	}
	a.persist()
	return team, nil
}

// readTeamManifest 读取并校验项目组包的清单。
func readTeamManifest(zr *zip.ReadCloser) (TeamBundleManifest, error) {
	raw, err := readBundleManifestRaw(zr)
	if err != nil {
		return TeamBundleManifest{}, err
	}
	var man TeamBundleManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		return man, fmt.Errorf("清单不是合法 JSON: %w", err)
	}
	if man.Format != TeamBundleFormat || man.Version != TeamBundleVersion {
		return man, fmt.Errorf("不支持的项目组包格式: %s v%d", man.Format, man.Version)
	}
	man.Team.Name = strings.TrimSpace(man.Team.Name)
	if man.Team.Name == "" {
		man.Team.Name = "导入的项目组"
	}
	return man, nil
}

// uniqueTeamName 给重名的导入加序号;与 uniqueBotName 同一口径。
func uniqueTeamName(a *App, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "导入的项目组"
	}
	taken := func(n string) bool {
		for _, t := range a.Teams {
			if t != nil && strings.EqualFold(strings.TrimSpace(t.Name), n) {
				return true
			}
		}
		return false
	}
	if !taken(name) {
		return name
	}
	for i := 2; i <= 99; i++ {
		candidate := fmt.Sprintf("%s %d", name, i)
		if !taken(candidate) {
			return candidate
		}
	}
	return name
}
