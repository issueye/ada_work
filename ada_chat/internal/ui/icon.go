package ui

import _ "embed"

// logo.png 是窗口/任务栏图标的源文件(256px,由 assets/logo 生成)。
//
//go:embed logo.png
var appIconPNG []byte

// AppIcon 返回窗口图标 PNG;cmd/ada_chat 在窗口创建后交给 mygo SetIcon。
func AppIcon() []byte { return appIconPNG }
