package assemble

// consent 持久化记录(批 G2):agent 不能自己批准自己的新插件
// 权限。新插件/权限面扩大未同意时不装配,待同意请求落盘到
// 机器人数据目录的 plugin-consent.json,桌面插件列表行内确认
// (G3)读同一文件;桌面同意后 agent 再次调 plugin_activate,
// 本层重读记录续跑装配,不新造传输通道。
//
// 与既有 consent 的关系(同一口径,不另造):
//   - install consent:声明任一权限(caps/host/hostMethods/
//     ui.capabilities/assets)需用户确认——Surface 即该权限面;
//   - Reloader Gate:相对已同意基线扩大才重新同意,不变/缩小免问。
// install consent 没有持久化记录(安装时 -yes 即完成),所以
// 这里是第一份落盘记录;桌面同意写 approvedSurface,后续比较
// 都以它为准。
//
// 安全口径:
//   - 记录以 pluginId+dir 为键,同 id 不同目录不共用同意;
//   - 拒绝持久化:同一权限面再请求直接 rejected,不重复打扰;
//     权限面变化后才可重新 pending;
//   - 启动 gate:有记录且当前权限面未被 approvedSurface 覆盖的
//     外部插件,启动装配时禁用——否则 pending/rejected 插件留在
//     扫描层,重启会被 MergeScoped 自动装配绕过拒绝。无记录的
//     存量外部插件首见面捕获为已同意基线(手动放置即信任只
//     认首见面,此后扩大须同意);例外是 host 声明 brief(契约
//     修订写能力)永不 grandfather:无已同意记录覆盖时建
//     pending 并禁用,新声明 brief 不能靠重启不经同意生效
//     (赵云复核残余批 1);
//   - 文件损坏/版本未知 fail-closed:扩大不放行,不静默覆盖。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// Consent 状态。桌面只写 approved/rejected,pending 由本层写。
const (
	ConsentStatusPending  = "pending"
	ConsentStatusApproved = "approved"
	ConsentStatusRejected = "rejected"
)

// ConsentRecord 是一条同意记录(桌面契约,见
// docs/plugin-authoring.md §5.3)。Surface 是最近一次请求/
// 判定的完整权限面快照;ApprovedSurface 是用户已同意的完整
// 权限面(从未同意时缺省);Expansion 是相对已同意基线扩大的
// 条目,供桌面行内展示(同意后清空)。
type ConsentRecord struct {
	PluginID        string   `json:"pluginId"`
	Dir             string   `json:"dir"`
	Scope           string   `json:"scope"`
	Name            string   `json:"name,omitempty"`
	PluginVersion   string   `json:"pluginVersion,omitempty"`
	Status          string   `json:"status"`
	Surface         Surface  `json:"surface"`
	ApprovedSurface *Surface `json:"approvedSurface,omitempty"`
	Expansion       []string `json:"expansion,omitempty"`
	RequestedAt     string   `json:"requestedAt,omitempty"`
	DecidedAt       string   `json:"decidedAt,omitempty"`
	DecidedBy       string   `json:"decidedBy,omitempty"`
	Note            string   `json:"note,omitempty"`
}

type consentFile struct {
	Version int             `json:"version"`
	Records []ConsentRecord `json:"records"`
}

const consentFileVersion = 1

// ConsentStore 是 plugin-consent.json 的读写。每次判定都重读
// 文件(不缓存):桌面同意后 agent 再调 activate 立即续跑。
// 并发:同一机器人进程内由 Activator 串行调用;桌面是另一进程,
// 靠原子写(临时文件+rename)避免读到半截文件。
type ConsentStore struct {
	path string
	now  func() time.Time
}

// NewConsentStore 创建记录存储。path 为空表示无处落盘:
// 权限扩大一律 pending 且明示(无权限面插件不受影响)。
func NewConsentStore(path string) *ConsentStore {
	return &ConsentStore{path: path, now: time.Now}
}

// Path 返回记录文件路径(可能为空)。
func (s *ConsentStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *ConsentStore) load() (consentFile, error) {
	if s.path == "" {
		return consentFile{Version: consentFileVersion}, nil
	}
	raw, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return consentFile{Version: consentFileVersion}, nil
	}
	if err != nil {
		return consentFile{}, fmt.Errorf("读取 consent 记录 %s 失败: %w", s.path, err)
	}
	var f consentFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return consentFile{}, fmt.Errorf("consent 记录 %s 损坏(%v):为安全起见权限扩大不放行,请修复或删除该文件后重试", s.path, err)
	}
	if f.Version != consentFileVersion {
		return consentFile{}, fmt.Errorf("consent 记录 %s 版本 %d 不认识(只认 %d):权限扩大不放行,请升级宿主或删除该文件", s.path, f.Version, consentFileVersion)
	}
	for _, r := range f.Records {
		switch r.Status {
		case ConsentStatusPending, ConsentStatusApproved, ConsentStatusRejected:
		default:
			return consentFile{}, fmt.Errorf("consent 记录 %s 中插件 %q 状态 %q 非法:权限扩大不放行", s.path, r.PluginID, r.Status)
		}
	}
	return f, nil
}

func (s *ConsentStore) save(f consentFile) error {
	if s.path == "" {
		return fmt.Errorf("consent 记录无处落盘(未推导出机器人数据目录):权限扩大不能放行")
	}
	f.Version = consentFileVersion
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 consent 记录目录 %s 失败: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".plugin-consent-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("写入 consent 记录 %s 失败: %w", s.path, err)
	}
	return nil
}

func findRecord(f *consentFile, id, dir string) *ConsentRecord {
	for i := range f.Records {
		if f.Records[i].PluginID == id && sameDir(f.Records[i].Dir, dir) {
			return &f.Records[i]
		}
	}
	return nil
}

func sameDir(a, b string) bool {
	ca, errA := filepath.Abs(a)
	cb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return filepath.Clean(ca) == filepath.Clean(cb)
}

func surfaceEqual(a, b Surface) bool {
	return a.Covers(b) && b.Covers(a)
}

// CheckConsent 实现 ConsentChecker:有效基线 = 已同意权限面 ∪
// 当前装配基线;被覆盖放行(不变/缩小免问),未覆盖则落盘
// pending(或同面已拒绝时直接 rejected)。
func (s *ConsentStore) CheckConsent(_ context.Context, req ConsentRequest) (ConsentDecision, error) {
	f, err := s.load()
	if err != nil {
		return ConsentDecision{}, err
	}
	id := req.Manifest.ID
	rec := findRecord(&f, id, req.Dir)
	baseline := req.Baseline
	if rec != nil && rec.ApprovedSurface != nil {
		baseline = baseline.Union(*rec.ApprovedSurface)
	}
	expansion := req.Surface.Expansion(baseline)
	if len(expansion) == 0 {
		// 已被同意基线覆盖:记录状态归一为 approved(桌面刚同意
		// 时 expansion 已清空,这里主要收拾旧 pending 残留)。
		if rec != nil && rec.Status != ConsentStatusApproved {
			rec.Status = ConsentStatusApproved
			rec.Expansion = nil
			if err := s.save(f); err != nil {
				return ConsentDecision{}, err
			}
		}
		return ConsentDecision{Allowed: true, RecordPath: s.path}, nil
	}
	if rec != nil && rec.Status == ConsentStatusRejected && surfaceEqual(rec.Surface, req.Surface) {
		return ConsentDecision{
			Status:     ActivateStatusRejected,
			RecordPath: s.path,
			Message: fmt.Sprintf(
				"插件 %s 的该权限面已被用户拒绝(%s),未装配。权限面不变不要重复请求;把拒绝结果如实告诉用户。待同意权限:%s。",
				id, decidedText(rec), strings.Join(expansion, "、")),
		}, nil
	}
	now := s.now().Format(time.RFC3339)
	if rec == nil {
		f.Records = append(f.Records, ConsentRecord{PluginID: id, Dir: req.Dir})
		rec = &f.Records[len(f.Records)-1]
	}
	rec.Scope = string(req.Scope)
	rec.Name = req.Manifest.Name
	rec.PluginVersion = req.Manifest.Version
	rec.Status = ConsentStatusPending
	rec.Surface = req.Surface
	rec.Expansion = expansion
	rec.RequestedAt = now
	rec.DecidedAt = ""
	rec.DecidedBy = ""
	if err := s.save(f); err != nil {
		return ConsentDecision{}, err
	}
	return ConsentDecision{
		Status:     ActivateStatusPendingConsent,
		RecordPath: s.path,
		Message: fmt.Sprintf(
			"插件 %s 声明了需要用户同意的权限,尚未装配。待同意:%s。请用户在桌面插件列表里行内同意(记录 %s),同意后再次调 plugin_activate 完成装配;agent 不能自己批准,也不要反复重试。",
			id, strings.Join(expansion, "、"), s.path),
	}, nil
}

func decidedText(rec *ConsentRecord) string {
	if rec.DecidedAt == "" {
		return "拒绝时间未记录"
	}
	return rec.DecidedAt + " 拒绝"
}

// ApprovedSurface 返回该插件目录的已同意权限面与是否存在记录。
// Activator 用它修正基线:启动 gate 禁用的插件当前装配面不能
// 算基线,只有已同意面算。
func (s *ConsentStore) ApprovedSurface(id, dir string) (Surface, bool, error) {
	f, err := s.load()
	if err != nil {
		return Surface{}, false, err
	}
	rec := findRecord(&f, id, dir)
	if rec == nil {
		return Surface{}, false, nil
	}
	if rec.ApprovedSurface == nil {
		return Surface{}, true, nil
	}
	return *rec.ApprovedSurface, true, nil
}

// surfaceNoGrandfather 报告权限面是否含永不 grandfather 的
// 敏感维度:契约修订写能力(host brief 或 host *)与事件改写/
// 广播(waterfall/emit,下沉批0)。这些维度是后加的:存量插件
// 无记录时新声明它们,必须经用户同意,不能靠首见面捕获绕过。
func surfaceNoGrandfather(surface Surface) bool {
	if len(surface.Waterfalls) > 0 || len(surface.Emits) > 0 {
		return true
	}
	for _, h := range surface.Host {
		if h == "brief" || h == "*" {
			return true
		}
	}
	return false
}

// ApplyStartupGate 在启动装配前执行 consent 门禁:
//   - 有记录且当前权限面未被 approvedSurface 覆盖的外部插件
//     标记 Disabled 并告警;权限面变化时刷新 pending 记录供
//     桌面确认(rejected 且同面保持拒绝);
//   - 无记录的存量外部插件(手动放置)首见面捕获为已同意
//     基线落盘(decidedBy=startup-baseline),本次照常装配,
//     此后任何权限面扩大都走上面的 pending 路径——手动放置
//     即信任只认首见面,不再是永久免检;
//   - 例外:无记录且声明敏感维度(host brief 契约修订写、
//     waterfall 改写、emit 广播)的插件永不 grandfather——
//     建 pending 记录并禁用。它们是后加维度,存量插件新声明
//     必须经用户同意,不能靠「无记录 gate 跳过」重启生效
//     (赵云复核残余批 1;waterfall/emit 下沉批0 同口径)。
//   - 内置可信件豁免口径:builtin/preset 来源(无等级来源或
//     ScopeBuiltin)不走本 gate——它们随宿主发布、由 preset
//     分档决定装载,同意在发布/装配选择时已完成;外部等级
//     (private/global/shared/workspace)一律走本 gate 与动态
//     激活 consent,新增 waterfall/emit 触发重新同意。
//     记录无处落盘(path 为空)时同样禁用并告警,不拖垮其它
//     插件;桌面同意后重启或 plugin_activate 续跑。
//
// builtin/preset 插件(无等级来源)不走此 gate。返回被禁用
// 的插件 id 列表。记录损坏时返回 error(fail-closed:调用方
// 应阻止启动或至少禁用全部外部插件——见 cli 接线);pending
// 记录写不进去同样返回 error,仅基线捕获写失败时降级告警
// (本次装配口径不变,下次启动再捕获)。
func (s *ConsentStore) ApplyStartupGate(manifests []*plugin.Manifest, logf func(format string, args ...any)) ([]string, error) {
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	var disabled []string
	changed := false
	// mustPersist:本轮有 pending 记录必须落盘(桌面靠它确认);
	// 只有基线捕获时写失败可降级,不 fail-closed 全场。
	mustPersist := false
	for _, m := range manifests {
		if m == nil || m.Dir == "" {
			continue
		}
		scope, ok := plugin.SourceScope(m)
		if !ok || scope == plugin.ScopeBuiltin {
			continue
		}
		surface := SurfaceOf(m)
		rec := findRecord(&f, m.ID, m.Dir)
		if rec == nil {
			if surfaceNoGrandfather(surface) {
				m.Disabled = true
				disabled = append(disabled, m.ID)
				expansion := surface.Expansion(Surface{})
				if s.path != "" {
					f.Records = append(f.Records, ConsentRecord{
						PluginID: m.ID, Dir: m.Dir, Scope: string(scope),
						Name: m.Name, PluginVersion: m.Version,
						Status: ConsentStatusPending, Surface: surface,
						Expansion:   expansion,
						RequestedAt: s.now().Format(time.RFC3339),
					})
					changed = true
					mustPersist = true
				}
				if logf != nil {
					logf("插件 %s 声明了敏感权限(%s)但没有已同意记录,启动装配已禁用;请在桌面插件列表同意(记录 %s)后调 plugin_activate 或重启",
						m.ID, strings.Join(expansion, "、"), s.path)
				}
				continue
			}
			// 存量首见面捕获基线:本次照常装配,此后扩大须同意。
			if s.path != "" {
				approved := surface
				f.Records = append(f.Records, ConsentRecord{
					PluginID: m.ID, Dir: m.Dir, Scope: string(scope),
					Name: m.Name, PluginVersion: m.Version,
					Status: ConsentStatusApproved, Surface: surface,
					ApprovedSurface: &approved,
					DecidedAt:       s.now().Format(time.RFC3339),
					DecidedBy:       "startup-baseline",
					Note:            "存量手动放置首见面捕获为已同意基线;此后权限面扩大须经同意",
				})
				changed = true
			}
			continue
		}
		approved := Surface{}
		if rec.ApprovedSurface != nil {
			approved = *rec.ApprovedSurface
		}
		expansion := surface.Expansion(approved)
		if len(expansion) == 0 {
			continue
		}
		m.Disabled = true
		disabled = append(disabled, m.ID)
		if !(rec.Status == ConsentStatusRejected && surfaceEqual(rec.Surface, surface)) {
			rec.Status = ConsentStatusPending
			rec.Surface = surface
			rec.Expansion = expansion
			rec.Name = m.Name
			rec.PluginVersion = m.Version
			rec.RequestedAt = s.now().Format(time.RFC3339)
			rec.DecidedAt = ""
			rec.DecidedBy = ""
			changed = true
			mustPersist = true
		}
		if logf != nil {
			logf("插件 %s 权限面未同意(%s),启动装配已禁用;请在桌面插件列表同意(记录 %s)后调 plugin_activate 或重启",
				m.ID, strings.Join(expansion, "、"), s.path)
		}
	}
	if changed {
		if err := s.save(f); err != nil {
			if mustPersist {
				return disabled, err
			}
			if logf != nil {
				logf("consent 基线捕获落盘失败(本次装配不受影响,下次启动再捕获): %v", err)
			}
		}
	}
	return disabled, nil
}

// ConsentPathFor 推导 consent 记录位置(每机器人一份):
//  1. ADA_RPC_PLUGIN_CONSENT_FILE(必须绝对路径,桌面可显式注入);
//  2. ADA_RPC_SCHEDULES_FILE 同目录(即机器人 data 目录);
//  3. private 层 <botHome>/plugins → <botHome>/data/plugin-consent.json;
//  4. global 层 <config>/.ada/plugins → <config>/.ada/plugin-consent.json;
//  5. workspace 层 <ws>/.ada/plugins → <ws>/.ada/plugin-consent.json(独立 CLI 回退)。
//
// 推导不出返回空:权限扩大 fail-closed,无权限面插件不受影响。
func ConsentPathFor(getenv func(string) string, dirs []plugin.ScopedDir) (string, error) {
	if getenv != nil {
		if explicit := strings.TrimSpace(getenv("ADA_RPC_PLUGIN_CONSENT_FILE")); explicit != "" {
			if !filepath.IsAbs(explicit) {
				return "", fmt.Errorf("ADA_RPC_PLUGIN_CONSENT_FILE 必须是绝对路径,实际 %q", explicit)
			}
			return explicit, nil
		}
		if schedules := strings.TrimSpace(getenv("ADA_RPC_SCHEDULES_FILE")); schedules != "" && filepath.IsAbs(schedules) {
			return filepath.Join(filepath.Dir(schedules), "plugin-consent.json"), nil
		}
	}
	byScope := map[plugin.Scope]string{}
	for _, d := range dirs {
		if _, ok := byScope[d.Scope]; !ok {
			byScope[d.Scope] = d.Dir
		}
	}
	if dir, ok := byScope[plugin.ScopePrivate]; ok && filepath.Base(dir) == "plugins" {
		return filepath.Join(filepath.Dir(dir), "data", "plugin-consent.json"), nil
	}
	for _, scope := range []plugin.Scope{plugin.ScopeGlobal, plugin.ScopeWorkspace} {
		if dir, ok := byScope[scope]; ok && filepath.Base(dir) == "plugins" &&
			filepath.Base(filepath.Dir(dir)) == ".ada" {
			return filepath.Join(filepath.Dir(dir), "plugin-consent.json"), nil
		}
	}
	return "", nil
}
