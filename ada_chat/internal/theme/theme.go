// Package theme 是宿主主题令牌适配:令牌值源在 ada_t/lobe
// (批 2 自维护),这里只做 ada_chat 侧的 beta Context 适配
// (批 E 收尾从 internal/lobe 迁出,lobe 整删)。
package theme

import (
	"github.com/egoist/mygo/ui"

	adat "github.com/issueye/ada_t/lobe"
)

type (
	Tokens = adat.Tokens
	Config = adat.Config
	Size   = adat.Size
)

const (
	Small  = adat.Small
	Middle = adat.Middle
	Large  = adat.Large
)

var (
	Mix       = adat.Mix
	Light     = adat.Light
	Dark      = adat.Dark
	NewConfig = adat.NewConfig
	Default   = adat.DefaultConfig
)

// TokensOf 返回当前窗口主题的令牌(未设置时回落默认明色)。
func TokensOf(beta *ui.Context) *Tokens {
	if beta == nil {
		return Light()
	}
	if tk := adat.TokensOf(beta); tk != nil {
		return tk
	}
	return Light()
}

// Themes 返回配置的明/暗双主题(跟随系统,调用方 SetThemes)。
func Themes(cfgs ...*Config) (light, dark *ui.Theme) {
	cfg := Default()
	if len(cfgs) > 0 && cfgs[0] != nil {
		cfg = cfgs[0]
	}
	return cfg.Theme(false), cfg.Theme(true)
}
