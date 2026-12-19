package ui

import (
	_ "embed"
	"sync"

	mui "github.com/egoist/mygo/ui"
)

// logo.png 是窗口/任务栏图标的源文件(256px,由 assets/logo 生成)。
//
//go:embed logo.png
var appIconPNG []byte

// AppIcon 返回窗口图标 PNG;cmd/ada_chat 在窗口创建后交给 mygo SetIcon。
func AppIcon() []byte { return appIconPNG }

var (
	appLogoOnce sync.Once
	appLogo     mui.ImageSource
)

// AppLogo 返回由同一份嵌入 PNG 解码并跨帧复用的品牌图标。窗口图标与侧栏
// 品牌行共用它，不必每帧重新解码，也不依赖运行目录里是否存在 assets。
func AppLogo() mui.ImageSource {
	appLogoOnce.Do(func() {
		appLogo, _ = mui.DecodeImage(appIconPNG)
	})
	return appLogo
}
