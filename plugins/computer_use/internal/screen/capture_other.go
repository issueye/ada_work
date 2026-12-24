//go:build !windows

package screen

import (
	"image"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// nativePlatform 在非 Windows 平台返回「未实现」桩:插件照样注册,preset 不必按平台
// 分支;真正调用时返回 EUNIMPLEMENTED,由工具层如实告诉模型。
func nativePlatform() platform {
	unimplemented := func() error {
		return seamerr.Unimplemented(ProviderName, "截屏目前只支持 Windows")
	}
	return platform{
		monitors: func() ([]Monitor, error) {
			return nil, unimplemented()
		},
		cursorMonitor: func([]Monitor) (int, bool) { return 0, false },
		grab: func(image.Rectangle) (*image.RGBA, error) {
			return nil, unimplemented()
		},
	}
}
