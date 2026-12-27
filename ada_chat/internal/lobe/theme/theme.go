// Package theme 是 lobe-mygo theme 的自维护替代:令牌值源在
// ada_t/lobe(批 2 自维护),这里只做 ada_chat 侧的 Context 适配。
package theme

import (
	"ada_chat/internal/mui"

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
func TokensOf(c *mui.Context) *Tokens {
	if c == nil || c.Beta() == nil {
		return Light()
	}
	if tk := adat.TokensOf(c.Beta()); tk != nil {
		return tk
	}
	return Light()
}

// Apply 把配置的明/暗双主题设到窗口(跟随系统)。
func Apply(c *mui.Context, cfgs ...*Config) {
	cfg := Default()
	if len(cfgs) > 0 && cfgs[0] != nil {
		cfg = cfgs[0]
	}
	c.SetThemes(cfg.Theme(false), cfg.Theme(true))
}
