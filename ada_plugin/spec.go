// Package ada_plugin 是 ada_go 与 ada_t 共用的插件契约:
// 清单里的 ui 段、UI 产物清单与摘要、插件签名信封。
//
// 只依赖标准库:agent 运行时(ada_go)与桌面宿主(ada_chat/ada_tsx)必须对同一份清单、
// 同一份产物算出同一个摘要,否则「一份包、两个运行时」在验签处就会分叉。
package ada_plugin

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// APIVersion 是 ui 段的接口版本:2 = ada_tsx 运行时(批2)。
// 与 ui.manifest.json 的 format(产物清单形状,当前 3)分开;
// apiVersion 1(ada_t 受限表达式运行时)已失效,清单必须改 2 并
// 按 ada_tsx 语义重写组件,宿主不静默按新运行时解释旧声明。
const APIVersion = 2

// ArtifactName 是 UI 产物清单文件名。
const ArtifactName = "ui.manifest.json"

var (
	namePattern   = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
	capPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_*-]+)+$`)
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Slot 是插件往宿主界面投放的一个槽位贡献。
//
// 插件只声明「放哪个槽位、用哪个组件」;位置、尺寸、主题、顺序由宿主决定。
// Title/Description 是宿主画菜单类贡献(bot.menu 菜单项、command
// 输入区指令)时用的文案:宿主统一画,插件只供文本,不自绘行。
type Slot struct {
	Slot      string `json:"slot"`
	Component string `json:"component"`
	Order     int    `json:"order,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Title     string `json:"title,omitempty"`
	// Description 是菜单/指令行的副文案(command 指令面板的说明行);
	// 缺省时宿主用「来自插件 <id>」兜底,不留空行。
	Description string `json:"description,omitempty"`
}

// KnownSlots 是桌面宿主注册的全部 UI 槽位名(18 个),check 槽位
// 门禁与宿主 registeredSlots 同源于此:拼错槽位名在 check 期就
// 报错,不等装载期整包失败、用户侧只看到插件消失。新增槽位先
// 加这里,再同步宿主注册与作者文档槽位表(宿主有同源测试守)。
var KnownSlots = []string{
	"sidebar.item",
	"composer.action",
	"chat.header_action",
	"chat.overlay.top_right",
	"settings.tab",
	"command",
	"composer.above.left",
	"composer.above.center",
	"composer.above.right",
	"composer.above.row",
	"dialog.layer",
	"bot.menu",
	"page.main",
	"drawer.right",
	"panel.right",
	"window.main",
	"window.pet",
	"message.renderer",
}

// IsKnownSlot 报告槽位名是否在宿主注册全集内。
func IsKnownSlot(slot string) bool {
	for _, known := range KnownSlots {
		if known == slot {
			return true
		}
	}
	return false
}

// SlotTitleMax/SlotDescriptionMax 是槽位文案限长(rune):菜单行与
// 指令面板是单行展示,超限在校验期报错,不靠宿主截断静默吞字。
const (
	SlotTitleMax       = 60
	SlotDescriptionMax = 120
)

// Spec 是 plugin.json 的 ui 段:一个插件最多一个 UI 功能包。
type Spec struct {
	APIVersion int      `json:"apiVersion"`
	Dir        string   `json:"dir,omitempty"`
	Entry      string   `json:"entry"`
	Components []string `json:"components,omitempty"`
	Slots      []Slot   `json:"slots,omitempty"`
	// Capabilities 是桌面宿主服务白名单(service.method);不进入 ada_go 的 caps.Parse。
	Capabilities []string `json:"capabilities,omitempty"`
	// Digest 是 ui.manifest.json 的规范化摘要(发布工具写入,存在即校验)。
	Digest string `json:"digest,omitempty"`
}

// UIDir 返回 UI 产物目录(相对插件目录),缺省 "ui"。
func (s *Spec) UIDir() string {
	if s == nil || s.Dir == "" {
		return "ui"
	}
	return s.Dir
}

// Validate 校验 ui 段的基本形状,不做信任判断。
func (s *Spec) Validate() error {
	if s == nil {
		return fmt.Errorf("ui: ui 段为 nil")
	}
	if s.APIVersion != APIVersion {
		return fmt.Errorf("ui: apiVersion 必须是 %d(ada_tsx 运行时),得到 %d;apiVersion 1 已失效,请改清单并按新运行时重写/重新打包签名", APIVersion, s.APIVersion)
	}
	if err := validName(s.Entry, "entry"); err != nil {
		return err
	}
	if err := validRelDir(s.UIDir()); err != nil {
		return err
	}
	seenComp := map[string]bool{}
	for _, c := range s.Components {
		if err := validName(c, "components"); err != nil {
			return err
		}
		if seenComp[c] {
			return fmt.Errorf("ui: 组件 %q 重复声明", c)
		}
		seenComp[c] = true
	}
	if len(s.Components) > 0 && !seenComp[s.Entry] {
		return fmt.Errorf("ui: entry %q 不在 components 里", s.Entry)
	}
	seenSlot := map[string]bool{}
	for i, c := range s.Slots {
		if strings.TrimSpace(c.Slot) == "" {
			return fmt.Errorf("ui: slots[%d] 缺少 slot", i)
		}
		if err := validName(c.Component, "slots"); err != nil {
			return fmt.Errorf("ui: slots[%d]: %w", i, err)
		}
		if c.Order < 0 || c.Width < 0 || c.Height < 0 {
			return fmt.Errorf("ui: slots[%d] 的 order/尺寸不能为负", i)
		}
		if n := len([]rune(strings.TrimSpace(c.Title))); n > SlotTitleMax {
			return fmt.Errorf("ui: slots[%d] 的 title %d 字超过上限 %d", i, n, SlotTitleMax)
		}
		if n := len([]rune(strings.TrimSpace(c.Description))); n > SlotDescriptionMax {
			return fmt.Errorf("ui: slots[%d] 的 description %d 字超过上限 %d", i, n, SlotDescriptionMax)
		}
		key := c.Slot + "/" + c.Component
		if seenSlot[key] {
			return fmt.Errorf("ui: 槽位贡献 %s 重复", key)
		}
		seenSlot[key] = true
	}
	seenCap := map[string]bool{}
	for _, c := range s.Capabilities {
		if c != "*" && !capPattern.MatchString(c) {
			return fmt.Errorf("ui: 非法能力名 %q(形如 host.bots.list 或 host.*)", c)
		}
		if seenCap[c] {
			return fmt.Errorf("ui: 能力 %q 重复", c)
		}
		seenCap[c] = true
	}
	if s.Digest != "" && !digestPattern.MatchString(s.Digest) {
		return fmt.Errorf("ui: digest 必须是 sha256:<64 位十六进制>,得到 %q", s.Digest)
	}
	return nil
}

// Allows 报告能力白名单是否命中 service.method;通配支持 *、host.*、host.*.append。
func (s *Spec) Allows(capability string) bool {
	if s == nil {
		return false
	}
	for _, c := range s.Capabilities {
		if c == capability || wildcardMatch(c, capability) {
			return true
		}
	}
	return false
}

// wildcardMatch 按 "*" 分段顺序匹配,如 "host.*.append" 匹配 "host.bots.append"。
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

func validName(name, field string) error {
	if name == "" {
		return fmt.Errorf("ui: %s 不能为空", field)
	}
	if !namePattern.MatchString(name) {
		return fmt.Errorf("ui: %s %q 不是合法标识符", field, name)
	}
	return nil
}

// validRelDir 只接受插件目录内的相对路径;"." 表示组件与清单同目录(旧布局)。
func validRelDir(dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	if strings.Contains(dir, `\`) {
		return fmt.Errorf("ui: dir %q 必须用 / 分隔", dir)
	}
	if path.IsAbs(dir) || strings.Contains(dir, ":") {
		return fmt.Errorf("ui: dir %q 必须是相对路径", dir)
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("ui: dir %q 含非法路径段", dir)
		}
	}
	return nil
}
