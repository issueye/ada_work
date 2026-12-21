// Package plugin 定义 ada_t 插件清单的读取入口、旧清单兼容与能力查询。
//
// 清单字段、UI 访问器与两侧校验器都在 github.com/issueye/ada_plugin 里
// (并集 struct + ValidateAgent/ValidateUI,ADR 0027);本包只保留桌面侧的
// 解析入口与旧清单签名兼容,不再声明自己的字段。
package plugin

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	ap "github.com/issueye/ada_plugin"
)

// ManifestName 是插件目录里的清单文件名。
const ManifestName = "plugin.json"

// 宿主可注册的标准插槽名。宿主也可以自定义其它名字(通过 App.RegisterSlot)。
const (
	SlotSidebarItem    = "sidebar.item"       // 侧栏条目
	SlotChatHeader     = "chat.header_action" // 会话头部动作按钮
	SlotComposerAction = "composer.action"    // 输入框旁的动作
	// SlotMessageRenderer 是「消息级渲染」:宿主为每条消息按 key 各挂一份实例
	// (MountSlotInstance),根组件 props 是这条消息自己的数据({messageId, role, review})。
	// 它不进 SlotViews 的常驻视图,由宿主画在消息下方。
	SlotMessageRenderer = "message.renderer"
	SlotSettingsTab     = "settings.tab" // 设置页签
	SlotCommand         = "command"      // 命令面板条目
	// SlotPageMain 是「整页」:接管宿主的主内容区(旁边通常还留着导航)。
	// 与弹窗的区别是「换一块区域、随时可以返回」,而不是「盖住一切、必须先处理」。
	SlotPageMain = "page.main"
	// SlotDrawerRight 是「右侧抽屉」:滑出、不铺遮罩、不抢主区输入。
	SlotDrawerRight = "drawer.right"
	// SlotPanelRight 是常驻右侧信息栏里的一张卡:与宿主的任务面板/能力面板
	// 同宽、同右边缘,堆叠显示。适合「一直能看到的小结/状态」,
	// 需要交互时仍应走抽屉或弹窗。
	SlotPanelRight = "panel.right"
	// SlotWindowMain 是「独立窗口」:宿主为贡献此槽位的插件新建一个原生窗口,
	// 只画该插件自己的界面,不占主窗口的对话区;适合要与对话并排看的工具。
	SlotWindowMain = "window.main"
)

// Contribution 是插件声明的一个槽位贡献(旧清单的 slots 字段类型)。
type Contribution = ap.Slot

// Inject 与 ada_go 的依赖声明同形:服务名,必需缺失 → pending。
type Inject = ap.Inject

// Manifest 是插件清单。字段与两个校验器都来自 ada_plugin,两侧共用一份定义:
// agent 清单(没有 ui 段)在这里也只因「没有界面」被宿主跳过,而不是解析失败。
type Manifest = ap.PluginManifest

// Parse 解析清单 JSON。
func Parse(b []byte) (*Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("plugin: 清单不是合法 JSON: %w", err)
	}
	m.Raw = append([]byte(nil), b...)
	if err := Validate(&m); err != nil {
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

// Validate 校验清单的桌面侧形状(旧清单归一 + ui 段规则),不做信任判断。
//
// 之所以是包级函数而不是方法:Manifest 是 ada_plugin 的别名,方法定义在那里,
// 桌面侧特有的入口(这里)只做转发,避免两边各写一套规则。
func Validate(m *Manifest) error { return m.ValidateUI() }

// VerifySignature 校验旧清单内嵌的 signature(对 sha256 字符串的 ed25519 签名)。
// 新清单用 plugin.sig.json 与 ada_plugin.VerifySignature;此函数只为兼容旧插件。
func VerifySignature(m *Manifest, keys ...ed25519.PublicKey) error {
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
