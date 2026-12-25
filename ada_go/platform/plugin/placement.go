package plugin

// 插件落点诊断:一个插件目录会不会被五级扫描层发现,放错了该往哪搬。
//
// 背景:机器人把插件建到工作区根 plugins/<id>(不在任何扫描层),
// 重启桌面与机器人都看不到,且没有任何提示——生成、校验都「成功」,
// 唯独装配时不存在。本文件给三处共用同一套判定:ada check 单目录、
// 桌面插件列表页、(TS 侧 plugin-helper 按同一规则镜像实现,因为
// 工具跑在脚本运行时里调不到 Go)。
//
// 扫描层口径与 MergeScoped/LoadDir 一致:等级目录自身、其直接子目录、
// 或(直接子目录都没有清单时)分类目录下的孙目录。误放扫描只查已知
// 误放候选位置且有界,不遍历整个工作区。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Misplaced 是一个不在扫描层内的插件目录的诊断。
type Misplaced struct {
	ID      string // 清单 id;清单读不出时退回目录名
	Dir     string // 插件目录(绝对路径)
	Reason  string // 为何不会被发现
	Suggest string // 建议搬到的目标目录;推不出时为空
}

// 误放扫描的界:每个候选目录最多看多少条目、最多报多少个。
// 工作区根可能有上万文件,诊断不能变成全仓遍历。
const (
	misplacedMaxEntries = 256
	misplacedMaxResults = 20
)

// Placement 报告 dir 是否会被 dirs 里的某一层扫描发现,返回命中的等级。
// 判定与 LoadDir 的三种形态对齐:层目录自身、直接子目录、分类孙目录
// (仅当层目录的直接子目录都没有 plugin.json 时,LoadDir 才下探一层)。
func Placement(dir string, dirs []ScopedDir) (Scope, bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for _, sd := range dirs {
		root, err := filepath.Abs(sd.Dir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if rel == "." {
			return sd.Scope, true
		}
		depth := len(strings.Split(rel, string(filepath.Separator)))
		if depth == 1 {
			return sd.Scope, true
		}
		if depth == 2 && !anyChildManifest(root) {
			return sd.Scope, true
		}
	}
	return "", false
}

// anyChildManifest 报告 root 的直接子目录里是否已有带 plugin.json 的。
func anyChildManifest(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			if _, err := os.Stat(filepath.Join(root, e.Name(), "plugin.json")); err == nil {
				return true
			}
		}
	}
	return false
}

// DiagnoseMisplaced 在已知误放候选位置找不在扫描层内的插件目录:
//
//   - <ws>/plugins/<id> 与 <ws>/plugins/<分类>/<id>(最常见的误放:
//     以为工作区根 plugins/ 会被扫,实际项目层是 <ws>/.ada/plugins/);
//   - <ws>/.ada/<非标准子目录>[/<id>](.ada 下只有 plugins/skills
//     是标准位置,放进 .ada/<id> 或 .ada/plugin/<id> 都不会被发现);
//   - <ws>/<id>(直接建在工作区根下;工作区自身是插件仓库时跳过,
//     子目录多是它的内部件/示例);
//   - 等级目录形如 <root>/.ada/plugins 时的 <root>/plugins/<id>
//     (全局层少写一层 .ada 的误放)。
//
// 命中扫描层的(Placement 为真)一律不报:某层恰好就是 <ws>/plugins
// 时那里是合法落点。workspace 可为空(无当前机器人),此时只查
// 等级目录推出的候选。结果按路径排序,上限 misplacedMaxResults。
func DiagnoseMisplaced(workspace string, dirs []ScopedDir) []Misplaced {
	type candidate struct {
		root   string // 候选集合根:其子/孙目录里找 plugin.json
		reason string
		deep   bool // 是否下探分类孙目录;工作区根只看直接子目录,免得变成两层遍历
	}
	var candidates []candidate
	seenRoot := map[string]bool{}
	addCandidate := func(root, reason string, deep bool) {
		if root == "" {
			return
		}
		abs, err := filepath.Abs(root)
		if err != nil || seenRoot[abs] {
			return
		}
		seenRoot[abs] = true
		candidates = append(candidates, candidate{root: abs, reason: reason, deep: deep})
	}

	if workspace != "" {
		ws, err := filepath.Abs(workspace)
		if err == nil {
			addCandidate(filepath.Join(ws, "plugins"),
				"位于工作区根 plugins/ 下,不在五级扫描层内:项目层是工作区 .ada/plugins/,桌面与机器人都不会扫描工作区根 plugins/", true)
			// .ada 下的非标准子目录逐个作候选根;.ada/plugins 是项目层
			// 本身,.ada/skills 是技能目录,都不查。
			if entries, err := os.ReadDir(filepath.Join(ws, ".ada")); err == nil {
				for _, e := range entries {
					if !e.IsDir() || e.Name() == "plugins" || e.Name() == "skills" {
						continue
					}
					addCandidate(filepath.Join(ws, ".ada", e.Name()),
						"位于工作区 .ada/"+e.Name()+"/ 下,不在五级扫描层内:.ada 下只有 plugins/ 是插件扫描层", true)
				}
			}
			// 工作区根直接子目录:根自身有 plugin.json 说明工作区就是
			// 一个插件仓库,子目录不按误放论。
			if _, err := os.Stat(filepath.Join(ws, "plugin.json")); err != nil {
				addCandidate(ws,
					"直接位于工作区根下,不在五级扫描层内:桌面与机器人只扫描等级目录,不会扫描工作区根", false)
			}
		}
	}
	for _, sd := range dirs {
		// <root>/.ada/plugins 的同级误放是 <root>/plugins(少写 .ada)。
		if filepath.Base(sd.Dir) == "plugins" && filepath.Base(filepath.Dir(sd.Dir)) == ".ada" {
			addCandidate(filepath.Join(filepath.Dir(filepath.Dir(sd.Dir)), "plugins"),
				"位于 "+filepath.Dir(filepath.Dir(sd.Dir))+" 的 plugins/ 下,不在五级扫描层内:该层扫描目录是 .ada/plugins/,少了 .ada 一层", true)
		}
	}

	suggestRoot := suggestRootFor(workspace, dirs)
	var out []Misplaced
	seenDir := map[string]bool{}
	for _, cand := range candidates {
		for _, dir := range pluginDirsUnder(cand.root, cand.deep) {
			if seenDir[dir] {
				continue
			}
			seenDir[dir] = true
			if _, found := Placement(dir, dirs); found {
				continue
			}
			// 工作区根候选会把 plugins/、.ada/ 本身当子目录看:
			// 它们没有 plugin.json,pluginDirsUnder 已滤掉;但
			// <ws>/plugins/<id> 会经两个候选重复命中,靠 seenDir 去重。
			id := manifestIDOrBase(dir)
			m := Misplaced{ID: id, Dir: dir, Reason: cand.reason}
			if suggestRoot != "" {
				m.Suggest = filepath.Join(suggestRoot, id)
			}
			out = append(out, m)
			if len(out) >= misplacedMaxResults {
				sortMisplaced(out)
				return out
			}
		}
	}
	sortMisplaced(out)
	return out
}

func sortMisplaced(out []Misplaced) {
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
}

// suggestRootFor 推导「应搬到哪层」的集合根:优先项目层目录
// (注入的 workspace 等级,或 <ws>/.ada/plugins),因为误放多发生在
// 工作区内,搬进项目层跟随仓库、改动最小。
func suggestRootFor(workspace string, dirs []ScopedDir) string {
	for _, sd := range dirs {
		if sd.Scope == ScopeWorkspace {
			if abs, err := filepath.Abs(sd.Dir); err == nil {
				return abs
			}
		}
	}
	if workspace != "" {
		if abs, err := filepath.Abs(workspace); err == nil {
			return filepath.Join(abs, ".ada", "plugins")
		}
	}
	return ""
}

// pluginDirsUnder 列出 root 下的插件目录:root 自身有 plugin.json 时
// 就是它自己;否则直接子目录中带 plugin.json 的;子目录都没有时再
// 下探一层(分类目录)。与 LoadDir 同形态,但不解析清单、不报错:
// 坏清单的目录同样要诊断落点。有界:每层最多看 misplacedMaxEntries 条。
func pluginDirsUnder(root string, deep bool) []string {
	if _, err := os.Stat(filepath.Join(root, "plugin.json")); err == nil {
		return []string{root}
	}
	children := childDirs(root)
	var out []string
	for _, dir := range children {
		if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err == nil {
			out = append(out, dir)
		}
	}
	if len(out) > 0 || !deep {
		return out
	}
	for _, dir := range children {
		for _, sub := range childDirs(dir) {
			if _, err := os.Stat(filepath.Join(sub, "plugin.json")); err == nil {
				out = append(out, sub)
			}
		}
	}
	return out
}

// childDirs 列出 root 的直接子目录(有界,跳过隐藏目录——.git/.ada
// 这类不可能是误放插件,且 .ada 已单独作候选)。
func childDirs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if len(out) >= misplacedMaxEntries {
			break
		}
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, filepath.Join(root, e.Name()))
	}
	return out
}

// manifestIDOrBase 读 plugin.json 的 id;读不出退回目录名——
// 诊断的目的是指出落点,清单坏不坏是 ada check 的事,不在这里拦。
func manifestIDOrBase(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err == nil {
		var m struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(data, &m) == nil && strings.TrimSpace(m.ID) != "" {
			return strings.TrimSpace(m.ID)
		}
	}
	return filepath.Base(dir)
}

// Text 是单条误放诊断的人话:在哪、为何看不到、搬到哪、搬完怎么激活。
// 三处呈现(桌面列表行、ada check 警告、工具结果)共用这一措辞,
// TS 侧镜像同一文案。
func (m Misplaced) Text() string {
	text := "插件 " + m.ID + " 在 " + m.Dir + ":" + m.Reason + "。"
	if m.Suggest != "" {
		text += "请把整个目录移到 " + m.Suggest + ",移动后调 plugin_activate 动态装配或重启进程生效。"
	} else {
		text += "请把整个目录移到五级扫描层之一(全局/编排/项目 .ada/plugins/机器人家目录),移动后调 plugin_activate 动态装配或重启进程生效。"
	}
	return text
}

// ScopeLabel 是等级的人话标签,供落点提示用。
func ScopeLabel(s Scope) string {
	switch s {
	case ScopeBuiltin:
		return "内置"
	case ScopeGlobal:
		return "全局"
	case ScopeShared:
		return "编排"
	case ScopeWorkspace:
		return "项目"
	case ScopePrivate:
		return "机器人"
	default:
		return string(s)
	}
}
