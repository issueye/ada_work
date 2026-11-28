// Package plugin 定义 ada_t 插件清单(manifest)与能力声明。
//
// 新清单与 ada_go 共用同一份 plugin.json:后端字段(go/ts)与 ui 段都在这里,
// 桌面宿主只消费 ui 段与 id/version;旧清单(kind 缺省、entry 是组件名、
// slots/capabilities 在顶层)在 Parse 时归一成 ui 段,保证已有插件不用改文件。
//
// ui 段的形状、产物摘要与签名信封在 github.com/issueye/ada_plugin 里定义,
// 与 ada_go 共用,避免「同一份清单两边算出不同的摘要」。
package plugin

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	ap "github.com/issueye/ada_plugin"
)

// ManifestName 是插件目录里的清单文件名。
const ManifestName = "plugin.json"

// 宿主可注册的标准插槽名。宿主也可以自定义其它名字(通过 App.RegisterSlot)。
const (
	SlotSidebarItem     = "sidebar.item"       // 侧栏条目
	SlotChatHeader      = "chat.header_action" // 会话头部动作按钮
	SlotComposerAction  = "composer.action"    // 输入框旁的动作
	SlotMessageRenderer = "message.renderer"   // 自定义消息渲染
	SlotSettingsTab     = "settings.tab"       // 设置页签
	SlotCommand         = "command"            // 命令面板条目
)

// Contribution 是插件声明的一个槽位贡献(旧清单的 slots 字段类型)。
type Contribution = ap.Slot

// Inject 与 ada_go 的依赖声明同形:服务名,必需缺失 → pending。
type Inject struct {
	Required []string `json:"required,omitempty"`
	Optional []string `json:"optional,omitempty"`
}

// Manifest 是插件清单。
//
// 字段分为三组:新清单(与 ada_go 共用)、旧清单(仅兼容,Legacy=true 时生效)、
// 校验/签名辅助(Dir/Raw/Legacy,不来自 JSON)。
type Manifest struct {
	// —— 共用字段 ——
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Version     string `json:"version"`
	Kind        string `json:"kind,omitempty"` // ui | ts | go;缺省=旧清单
	Description string `json:"description,omitempty"`
	Publisher   string `json:"publisher,omitempty"`

	Artifact string            `json:"artifact,omitempty"`
	Inject   Inject            `json:"inject,omitempty"`
	Provide  []string          `json:"provide,omitempty"`
	Caps     []string          `json:"caps,omitempty"`
	Trust    string            `json:"trust,omitempty"`
	Engines  map[string]string `json:"engines,omitempty"`
	Config   map[string]any    `json:"config,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
	// Digest 是发布端写入的组合摘要(sigDigest);桌面端用它验签。
	Digest string `json:"digest,omitempty"`
	// UI 是 ui 段;旧清单在 Normalize 后同样落到这里。
	UI *ap.Spec `json:"ui,omitempty"`

	// —— 旧清单字段(新清单不再写) ——
	Entry        string    `json:"entry,omitempty"` // 新清单=后端入口;旧清单=组件名
	Deps         []string  `json:"deps,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Slots        []ap.Slot `json:"slots,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	Signature    string    `json:"signature,omitempty"`

	// —— 辅助(不序列化) ——
	Dir        string `json:"-"`
	Raw        []byte `json:"-"`
	Legacy     bool   `json:"-"`
	normalized bool   `json:"-"`
}

var (
	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+([-+][0-9A-Za-z.-]+)?$`)
	depPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// Normalize 把旧清单折算成 ui 段,并标记 Legacy。
//
// 旧清单没有 kind,entry 是组件名,slots/capabilities 在顶层;新清单把这三样
// 搬进 ui 段,顶层 entry 让给后端入口(plugin.ts)——同名字段语义不同,
// 所以必须以 kind 是否存在来分界,不能猜。
func (m *Manifest) Normalize() {
	if m.normalized {
		return
	}
	m.normalized = true
	if m.Kind != "" {
		m.Legacy = false
		return
	}
	m.Legacy = true
	ui := &ap.Spec{
		APIVersion:   ap.APIVersion,
		Dir:          ".",
		Entry:        m.Entry,
		Slots:        append([]ap.Slot(nil), m.Slots...),
		Capabilities: append([]string(nil), m.Capabilities...),
	}
	m.UI = ui
}

// UIEntry 返回入口组件名(两种清单都适用)。
func (m *Manifest) UIEntry() string {
	if m.UI != nil {
		return m.UI.Entry
	}
	return m.Entry
}

// UIDir 返回 UI 产物目录:旧清单与清单同目录,新清单默认 "ui"。
func (m *Manifest) UIDir() string {
	if m.Legacy {
		return "."
	}
	if m.UI != nil {
		return m.UI.UIDir()
	}
	return "."
}

// UISlots 返回槽位贡献(两种清单都适用)。
func (m *Manifest) UISlots() []ap.Slot {
	if m.UI != nil {
		return m.UI.Slots
	}
	return m.Slots
}

// UICapabilities 返回宿主服务白名单。注意这不是 ada_go 的 caps:
// 后者是资源授权,这里是桌面宿主服务(host.*)的调用白名单。
func (m *Manifest) UICapabilities() []string {
	if m.UI != nil {
		return m.UI.Capabilities
	}
	return m.Capabilities
}

// IsUIOnly 报告插件是否只有界面、没有 agent 后端。
func (m *Manifest) IsUIOnly() bool { return m.Kind == "ui" || m.Legacy }

// Validate 校验清单的基本形状;不做信任判断(那由宿主策略决定)。
func (m *Manifest) Validate() error {
	if m == nil {
		return fmt.Errorf("plugin: 清单为 nil")
	}
	m.Normalize()
	if !idPattern.MatchString(m.ID) {
		return fmt.Errorf("plugin: 非法插件 id %q(kebab-case,≤64)", m.ID)
	}
	if !versionPattern.MatchString(m.Version) {
		return fmt.Errorf("plugin %s: version 必须是 semver,得到 %q", m.ID, m.Version)
	}

	switch m.Kind {
	case "ui":
		if m.Entry != "" || m.Artifact != "" {
			return fmt.Errorf("plugin %s: kind=ui 时不能声明 entry/artifact", m.ID)
		}
		if len(m.Inject.Required) > 0 || len(m.Inject.Optional) > 0 {
			return fmt.Errorf("plugin %s: kind=ui 时 inject 必须为空", m.ID)
		}
		if m.UI == nil {
			return fmt.Errorf("plugin %s: kind=ui 时必须声明 ui 段", m.ID)
		}
	case "ts":
		if m.Entry == "" && m.Artifact == "" {
			return fmt.Errorf("plugin %s: kind=ts 时必须声明 entry 或 artifact", m.ID)
		}
	case "go":
	case "":
		// 旧清单(Legacy)没有 kind。
	default:
		return fmt.Errorf("plugin %s: kind 必须是 ui/ts/go,得到 %q", m.ID, m.Kind)
	}
	if m.UI == nil {
		return fmt.Errorf("plugin %s: 缺少 ui 段(旧清单需有 entry/slots)", m.ID)
	}
	if err := m.UI.Validate(); err != nil {
		return err
	}
	if !m.Legacy {
		if !hasCapability(m.Caps, "ui") {
			return fmt.Errorf("plugin %s: 带 ui 段的插件必须在 caps 里声明 ui", m.ID)
		}
	}
	seenDeps := map[string]bool{}
	for _, d := range m.Deps {
		if d == m.ID {
			return fmt.Errorf("plugin %s: deps 不能包含自己", m.ID)
		}
		if !depPattern.MatchString(d) {
			return fmt.Errorf("plugin %s: 非法依赖 id %q", m.ID, d)
		}
		if seenDeps[d] {
			return fmt.Errorf("plugin %s: 依赖 %q 重复", m.ID, d)
		}
		seenDeps[d] = true
	}
	if m.SHA256 != "" {
		h := strings.TrimPrefix(m.SHA256, "sha256:")
		if len(h) != 64 || !isHex(h) {
			return fmt.Errorf("plugin %s: sha256 必须是 64 位十六进制", m.ID)
		}
	}
	if m.Digest != "" && !ap.IsDigest(m.Digest) {
		return fmt.Errorf("plugin %s: digest 必须是 sha256:<64 位十六进制>", m.ID)
	}
	return nil
}

func hasCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

// Allows 报告清单是否声明了某个宿主服务能力。支持结尾通配:
// "host.*" 匹配 "host.bots.list","*" 匹配全部。
func (m *Manifest) Allows(capability string) bool {
	if m == nil {
		return false
	}
	for _, c := range m.UICapabilities() {
		if c == capability || wildcardMatch(c, capability) {
			return true
		}
	}
	return false
}

// AllowsCall 报告是否允许调用 service.method。
func (m *Manifest) AllowsCall(service, method string) bool {
	return m.Allows(service + "." + strings.TrimPrefix(method, service+"."))
}

// wildcardMatch 按 "*" 分段顺序匹配,如 "host.*.append" 匹配
// "host.bots.append";"*" 匹配任意。
func wildcardMatch(pattern, s string) bool {
	if !strings.Contains(pattern, "*") {
		return false
	}
	parts := strings.Split(pattern, "*")
	if parts[0] != "" && !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = strings.TrimPrefix(s, parts[0])
	last := parts[len(parts)-1]
	if last != "" {
		if !strings.HasSuffix(s, last) || len(s) < len(last) {
			return false
		}
		s = s[:len(s)-len(last)]
	}
	for _, p := range parts[1 : len(parts)-1] {
		if p == "" {
			continue
		}
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return true
}

// Parse 解析清单 JSON。
func Parse(b []byte) (*Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("plugin: 清单不是合法 JSON: %w", err)
	}
	m.Raw = append([]byte(nil), b...)
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Load 读取目录里的 plugin.json。
func Load(dir string) (*Manifest, error) {
	path := filepath.Join(dir, ManifestName)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("plugin: 读取清单失败 %s: %w", path, err)
	}
	m, err := Parse(b)
	if err != nil {
		return nil, err
	}
	m.Dir = dir
	return m, nil
}

// DigestHex 返回不带 "sha256:" 前缀的旧摘要串(签名消息体)。
func (m *Manifest) DigestHex() string {
	return strings.TrimPrefix(m.SHA256, "sha256:")
}

// VerifySignature 校验旧清单内嵌的 signature(对 sha256 字符串的 ed25519 签名)。
// 新清单用 plugin.sig.json 与 ada_plugin.VerifySignature;此函数只为兼容旧插件。
func (m *Manifest) VerifySignature(keys ...ed25519.PublicKey) error {
	if m == nil || m.Signature == "" {
		return fmt.Errorf("plugin: 清单没有签名")
	}
	if m.SHA256 == "" {
		return fmt.Errorf("plugin %s: 签名前必须先有 sha256 摘要", m.ID)
	}
	if len(keys) == 0 {
		return fmt.Errorf("plugin %s: 未配置发布者公钥", m.ID)
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return fmt.Errorf("plugin %s: 签名不是合法 base64: %w", m.ID, err)
	}
	msg := []byte(m.SHA256)
	for _, k := range keys {
		if len(k) != ed25519.PublicKeySize {
			continue
		}
		if ed25519.Verify(k, msg, sig) {
			return nil
		}
	}
	return fmt.Errorf("plugin %s: 签名校验失败(没有匹配的发布者公钥)", m.ID)
}

// Sign 用私钥为旧摘要生成签名(打包工具与测试用)。
func Sign(m *Manifest, priv ed25519.PrivateKey) error {
	if m.SHA256 == "" {
		return fmt.Errorf("plugin %s: 签名前必须先有 sha256 摘要", m.ID)
	}
	sig := ed25519.Sign(priv, []byte(m.SHA256))
	m.Signature = base64.StdEncoding.EncodeToString(sig)
	return nil
}

func isHex(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
