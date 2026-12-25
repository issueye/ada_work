package plugin

// 插件来源等级(scope)与同 id 冲突裁决。
//
// 一份清单从哪一层目录来,决定它能不能覆盖另一份同 id 清单。机制层只认
// 中性等级词,不认识宿主的业务划分;宿主把自己的目录映射到等级上注入:
//
//	builtin    随程序发布/preset 指定的清单,信任最高,永不被覆盖
//	global     用户级目录(所有实例共享),用户自建
//	shared     一组实例共享的目录,用户自建
//	workspace  跟随工作区/仓库的目录,可能来自他人,信任最低
//	private    单个实例的私有目录,用户自建
//
// 裁决规则(同 id 时,先比信任,再比优先级):
//
//  1. builtin 永不被覆盖:任何外部同 id 都被拒(影子覆盖被拒)。
//  2. 低信任不能覆盖高信任:workspace 只能新增,不能影子
//     global/shared/private 的同 id;反之高信任覆盖 workspace。
//  3. 同信任层内按优先级:private > shared > global;同等级同 id
//     先到者胜(不静默换掉已装载的那份)。
//
// 优先级里 workspace 排在 shared/global 之前只表达「新增插件的就近
// 原则」,不构成覆盖权:覆盖权由信任决定,workspace 对高信任层没有
// 覆盖权。这条区分是刻意的——项目目录跟着仓库走,克隆一个仓库不该
// 能悄悄换掉用户自己装的插件。
//
// 所有冲突都显式记录(Conflict),不静默吞:调用方打印并保留清单供
// 界面查询。装载成功的每份清单登记来源等级(SourceScope),供展示与
// 冲突报告追溯;登记在旁表里,不写进清单本身(清单是作者的数据契约,
// 来源是装载期的事实)。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Scope 是插件清单的来源等级。字符串值就是注入格式里的等级词。
type Scope string

const (
	ScopeBuiltin   Scope = "builtin"
	ScopeGlobal    Scope = "global"
	ScopeShared    Scope = "shared"
	ScopeWorkspace Scope = "workspace"
	ScopePrivate   Scope = "private"
)

// Valid 报告等级词是否认识。
func (s Scope) Valid() bool {
	switch s {
	case ScopeBuiltin, ScopeGlobal, ScopeShared, ScopeWorkspace, ScopePrivate:
		return true
	}
	return false
}

// trust 是信任序:越大越可信。用户自建的三层同级,workspace 最低,
// builtin 最高且单独特判(永不被覆盖,不只是「信任更高」)。
func (s Scope) trust() int {
	switch s {
	case ScopeBuiltin:
		return 3
	case ScopeGlobal, ScopeShared, ScopePrivate:
		return 2
	case ScopeWorkspace:
		return 1
	}
	return 0
}

// priority 是同信任层内的覆盖优先级:越具体(离单个实例越近)越高。
// workspace 的优先级只用于同层与新增语境,跨信任层不生效(见文件头)。
func (s Scope) priority() int {
	switch s {
	case ScopePrivate:
		return 4
	case ScopeWorkspace:
		return 3
	case ScopeShared:
		return 2
	case ScopeGlobal:
		return 1
	}
	return 0
}

// ScopedDir 是一个带来源等级的插件目录。
type ScopedDir struct {
	Scope Scope
	Dir   string
}

// MaxScopedDirs 是单次注入的目录上限,挡住环境变量被塞爆。
const MaxScopedDirs = 32

// ParseScopedDirs 解析注入的目录列表:每项必须是 `等级=路径`,以
// os.PathListSeparator 分隔。没有等级前缀或等级词不认识一律报错——
// 等级决定覆盖权,猜一个默认等级等于替注入方做信任决定,不猜。
func ParseScopedDirs(raw string) ([]ScopedDir, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, string(os.PathListSeparator))
	if len(parts) > MaxScopedDirs {
		return nil, fmt.Errorf("插件目录最多 %d 个,得到 %d 个", MaxScopedDirs, len(parts))
	}
	out := make([]ScopedDir, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		scope, dir, ok := strings.Cut(part, "=")
		if !ok || !Scope(scope).Valid() || Scope(scope) == ScopeBuiltin {
			return nil, fmt.Errorf("插件目录 %q 缺少合法等级前缀(应为 global/shared/workspace/private=路径)", part)
		}
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return nil, fmt.Errorf("插件目录 %q 的路径为空", part)
		}
		out = append(out, ScopedDir{Scope: Scope(scope), Dir: dir})
	}
	return out, nil
}

// Conflict 是一次同 id 冲突的裁决记录:保留了谁、丢弃了谁、为什么。
// 字段是中性等级词与路径,业务文案由宿主侧翻译。
type Conflict struct {
	ID           string
	KeptScope    Scope
	KeptDir      string
	DroppedScope Scope
	DroppedDir   string
	Reason       string
}

// 来源旁表:清单指针 -> 来源等级。装载期登记,进程内查询;
// 清单被裁决丢弃时不登记(它没有装载)。
var (
	sourceMu     sync.RWMutex
	sourceScopes = map[*Manifest]Scope{}
)

// RegisterSource 登记一份已装载清单的来源等级。
func RegisterSource(m *Manifest, scope Scope) {
	if m == nil {
		return
	}
	sourceMu.Lock()
	sourceScopes[m] = scope
	sourceMu.Unlock()
}

// SourceScope 查询一份清单的来源等级;未登记返回 false。
func SourceScope(m *Manifest) (Scope, bool) {
	if m == nil {
		return "", false
	}
	sourceMu.RLock()
	defer sourceMu.RUnlock()
	s, ok := sourceScopes[m]
	return s, ok
}

// incumbent 是当前胜出的那份清单及其在 manifests 里的位置。
type incumbent struct {
	manifest *Manifest
	scope    Scope
	index    int
}

// MergeScoped 把各等级目录里的清单并入 manifests,返回全部冲突记录。
//
// manifests 里已有的清单按 builtin 登记(随程序发布/preset 指定)。
// 目录不存在跳过;目录里有坏清单时整目录跳过并经 warn 报告——外部
// 目录是用户/agent 生成的,单个坏清单不能拖垮整个进程,但也不能
// 静默:跳过原因必须可见。kind 为 ui 的清单不进 agent 装配,跳过且
// 不算冲突(与既有口径一致)。
func MergeScoped(manifests *[]*Manifest, dirs []ScopedDir, warn func(format string, args ...any)) []Conflict {
	if warn == nil {
		warn = func(string, ...any) {}
	}
	byID := map[string]*incumbent{}
	for i, m := range *manifests {
		if m == nil {
			continue
		}
		RegisterSource(m, ScopeBuiltin)
		if _, dup := byID[m.ID]; !dup {
			byID[m.ID] = &incumbent{manifest: m, scope: ScopeBuiltin, index: i}
		}
	}
	var conflicts []Conflict
	for _, sd := range dirs {
		abs, err := filepath.Abs(sd.Dir)
		if err != nil {
			warn("跳过插件目录 %s: %v", sd.Dir, err)
			continue
		}
		info, err := os.Stat(abs)
		if err != nil {
			if !os.IsNotExist(err) {
				warn("跳过插件目录 %s: %v", abs, err)
			}
			continue
		}
		if !info.IsDir() {
			continue
		}
		extra, err := LoadDir(abs)
		if err != nil {
			warn("跳过无效插件目录 %s: %v", abs, err)
			continue
		}
		for _, m := range extra {
			if m == nil || m.Kind == "ui" {
				continue
			}
			cur, exists := byID[m.ID]
			if !exists {
				RegisterSource(m, sd.Scope)
				byID[m.ID] = &incumbent{manifest: m, scope: sd.Scope, index: len(*manifests)}
				*manifests = append(*manifests, m)
				continue
			}
			if win, reason := challengerWins(sd.Scope, cur.scope); win {
				conflicts = append(conflicts, Conflict{
					ID: m.ID, KeptScope: sd.Scope, KeptDir: m.Dir,
					DroppedScope: cur.scope, DroppedDir: cur.manifest.Dir, Reason: reason,
				})
				RegisterSource(m, sd.Scope)
				(*manifests)[cur.index] = m
				cur.manifest, cur.scope = m, sd.Scope
			} else {
				conflicts = append(conflicts, Conflict{
					ID: m.ID, KeptScope: cur.scope, KeptDir: cur.manifest.Dir,
					DroppedScope: sd.Scope, DroppedDir: m.Dir, Reason: reason,
				})
			}
		}
	}
	return conflicts
}

// ChallengerWins 是 challengerWins 的导出形态:动态激活同 id
// 不同目录时按同一套等级规则裁决,不另写一份。
func ChallengerWins(challenger, current Scope) (bool, string) {
	return challengerWins(challenger, current)
}

// challengerWins 裁决同 id 冲突:挑战者等级 vs 现任等级。
// 返回挑战者是否胜出与中文原因(中性表述,不带宿主业务词)。
func challengerWins(challenger, current Scope) (bool, string) {
	if current == ScopeBuiltin {
		return false, "内置插件永不被外部同 id 覆盖"
	}
	if challenger.trust() < current.trust() {
		return false, "低信任来源不能覆盖高信任来源的同 id 插件"
	}
	if challenger.trust() > current.trust() {
		return true, "高信任来源覆盖低信任来源的同 id 插件"
	}
	if challenger.priority() > current.priority() {
		return true, "同信任层内更具体的来源优先"
	}
	if challenger == current {
		return false, "同等级同 id 先到者胜"
	}
	return false, "同信任层内更具体的来源优先"
}
