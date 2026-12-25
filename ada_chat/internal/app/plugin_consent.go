package app

// 插件 consent 记录的桌面侧读写(批 G3)。
//
// 记录文件由机器人进程写 pending(ada_go/platform/assemble/consent.go,
// 契约见 ada_go/docs/plugin-authoring.md §5.3):每机器人一份
// BotDataDir(botID)/plugin-consent.json,schema version=1,records
// 以 pluginId+dir 为键。桌面只做两件事:读 pending 项在插件列表
// 行内展示;用户同意/拒绝后改对应记录并原子写回同一文件。不新造
// 传输通道——同意后 agent 再次调 plugin_activate,机器人进程重读
// 记录续跑装配。
//
// surface/approvedSurface 用 json.RawMessage 原样保留:桌面不解析
// 权限面结构(比较口径在机器人进程),同意时把 surface 原样抄到
// approvedSurface,未知字段也不会被桌面写回时丢掉。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// consent 状态词表,与机器人进程的记录 schema 一致。
const (
	PluginConsentPending  = "pending"
	PluginConsentApproved = "approved"
	PluginConsentRejected = "rejected"
)

// PluginConsentRecord 是一条同意记录的桌面视图。Expansion 是相对
// 已同意基线扩大的权限条目(caps:/host:/hostMethods:/ui:/assets:
// 前缀),行内展示以它为准,不只展示插件名。
type PluginConsentRecord struct {
	PluginID        string          `json:"pluginId"`
	Dir             string          `json:"dir"`
	Scope           string          `json:"scope"`
	Name            string          `json:"name,omitempty"`
	PluginVersion   string          `json:"pluginVersion,omitempty"`
	Status          string          `json:"status"`
	Surface         json.RawMessage `json:"surface"`
	ApprovedSurface json.RawMessage `json:"approvedSurface,omitempty"`
	Expansion       []string        `json:"expansion,omitempty"`
	RequestedAt     string          `json:"requestedAt,omitempty"`
	DecidedAt       string          `json:"decidedAt,omitempty"`
	DecidedBy       string          `json:"decidedBy,omitempty"`
	Note            string          `json:"note,omitempty"`
}

type pluginConsentFile struct {
	Version int                   `json:"version"`
	Records []PluginConsentRecord `json:"records"`
}

const pluginConsentFileVersion = 1

// BotPluginConsentFile 返回该机器人 consent 记录文件路径;没有
// 家目录时返回空串。supervisor 把它经
// ADA_RPC_PLUGIN_CONSENT_FILE 显式注入机器人进程,两边读同一份。
func (a *App) BotPluginConsentFile(botID int) string {
	return homePath(a.BotDataDir(botID), "plugin-consent.json")
}

// loadPluginConsent 读一份记录文件。文件不存在是正常态(还没有
// 任何待同意请求),返回空记录集;损坏/版本未知/状态非法明示
// 错误,不静默当成「没有待同意」——那会让用户以为没人申请权限,
// 实际是记录坏了、机器人侧也在 fail-closed。
func loadPluginConsent(path string) (pluginConsentFile, error) {
	if path == "" {
		return pluginConsentFile{Version: pluginConsentFileVersion}, nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return pluginConsentFile{Version: pluginConsentFileVersion}, nil
	}
	if err != nil {
		return pluginConsentFile{}, fmt.Errorf("读取插件同意记录 %s 失败: %w", path, err)
	}
	var f pluginConsentFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return pluginConsentFile{}, fmt.Errorf("插件同意记录 %s 损坏(%v):请修复或删除该文件后重试", path, err)
	}
	if f.Version != pluginConsentFileVersion {
		return pluginConsentFile{}, fmt.Errorf("插件同意记录 %s 版本 %d 不认识(只认 %d):请升级桌面或删除该文件", path, f.Version, pluginConsentFileVersion)
	}
	for _, r := range f.Records {
		switch r.Status {
		case PluginConsentPending, PluginConsentApproved, PluginConsentRejected:
		default:
			return pluginConsentFile{}, fmt.Errorf("插件同意记录 %s 中插件 %q 状态 %q 非法", path, r.PluginID, r.Status)
		}
	}
	return f, nil
}

// savePluginConsent 原子写回记录文件(同目录临时文件+rename,
// 与机器人进程同一口径):对方进程读到的要么是旧版要么是新版,
// 不会读到半截。
func savePluginConsent(path string, f pluginConsentFile) error {
	if path == "" {
		return fmt.Errorf("插件同意记录无处落盘(没有机器人家目录)")
	}
	f.Version = pluginConsentFileVersion
	if f.Records == nil {
		f.Records = []PluginConsentRecord{}
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建插件同意记录目录 %s 失败: %w", dir, err)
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
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("写入插件同意记录 %s 失败: %w", path, err)
	}
	return nil
}

// sameConsentDir 比较两个插件目录是否同一处:绝对化+Clean 后
// 比较,与机器人进程的记录键口径一致。
func sameConsentDir(a, b string) bool {
	ca, errA := filepath.Abs(a)
	cb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return filepath.Clean(ca) == filepath.Clean(cb)
}

// PluginConsentPending 返回该机器人待同意的记录。桌面重启后也
// 靠它展示(读文件,不只靠 consent-pending 事件)。
func (a *App) PluginConsentPending(botID int) ([]PluginConsentRecord, error) {
	if a == nil || botID <= 0 {
		return nil, nil
	}
	f, err := loadPluginConsent(a.BotPluginConsentFile(botID))
	if err != nil {
		return nil, err
	}
	var out []PluginConsentRecord
	for _, r := range f.Records {
		if r.Status == PluginConsentPending {
			out = append(out, r)
		}
	}
	return out, nil
}

// DecidePluginConsent 写回用户决定:同意写 status=approved、
// approvedSurface=surface、清空 expansion;拒绝写
// status=rejected,保留 approvedSurface 与被拒绝的 surface
// (同一权限面机器人侧不再重复请求)。两者都写 decidedAt
// (RFC3339)与 decidedBy=desktop。
//
// 只允许决定 pending 记录:已经决定过的再点(列表没刷新等)
// 明示错误,不把旧决定悄悄改掉。
func (a *App) DecidePluginConsent(botID int, pluginID, dir string, approve bool) error {
	if a == nil || botID <= 0 {
		return fmt.Errorf("没有当前机器人,无法记录插件同意决定")
	}
	path := a.BotPluginConsentFile(botID)
	f, err := loadPluginConsent(path)
	if err != nil {
		return err
	}
	for i := range f.Records {
		r := &f.Records[i]
		if r.PluginID != pluginID || !sameConsentDir(r.Dir, dir) {
			continue
		}
		if r.Status != PluginConsentPending {
			return fmt.Errorf("插件 %s 的这条权限申请已经处理过(状态 %s),刷新插件列表后重试", pluginID, r.Status)
		}
		r.DecidedAt = a.now().Format(time.RFC3339)
		r.DecidedBy = "desktop"
		if approve {
			r.Status = PluginConsentApproved
			r.ApprovedSurface = append(json.RawMessage(nil), r.Surface...)
			r.Expansion = nil
		} else {
			r.Status = PluginConsentRejected
		}
		return savePluginConsent(path, f)
	}
	return fmt.Errorf("找不到插件 %s 在 %s 的待同意记录,刷新插件列表后重试", pluginID, dir)
}

// PluginConsentBlocked 报告某个桌面插件目录是否被待同意/已拒绝
// 记录挡住:任一机器人有 pending/rejected 记录且没有任何机器人
// 已同意同一 pluginId+dir 时为真。
//
// 为什么桌面装载也要查:激活通知走 bus.publish 通道,agent 自己
// 也能往同一主题发消息;只认通知就装载,等于 agent 能绕过
// consent 把带 host 能力的面板挂进桌面。记录才是门禁依据——
// pending/rejected 不挂载,approved 或无记录(无权限面/存量
// 手动放置)才挂载。global/shared 插件在某个机器人已同意、
// 另一个机器人还 pending 时面板可挂(用户已对同一权限面表过
// 态),另一个机器人的后端仍由它自己的记录挡着。
//
// 记录文件损坏时按挡住处理(fail-closed)并给出原因。
func (a *App) PluginConsentBlocked(pluginID, dir string) (bool, string) {
	if a == nil || strings.TrimSpace(pluginID) == "" || strings.TrimSpace(dir) == "" {
		return false, ""
	}
	blocked := ""
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		f, err := loadPluginConsent(a.BotPluginConsentFile(b.ID))
		if err != nil {
			return true, err.Error()
		}
		for _, r := range f.Records {
			if r.PluginID != pluginID || !sameConsentDir(r.Dir, dir) {
				continue
			}
			switch r.Status {
			case PluginConsentApproved:
				return false, ""
			case PluginConsentPending:
				blocked = "插件 " + pluginID + " 有待同意的权限申请,同意前桌面不挂载它的面板"
			case PluginConsentRejected:
				blocked = "插件 " + pluginID + " 的权限申请已被拒绝,桌面不挂载它的面板"
			}
		}
	}
	return blocked != "", blocked
}
