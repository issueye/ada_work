package bridge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain 把测试临时目录挪出虚拟路径命名空间。
//
// fs seam 的虚拟根是 /workspace、/tmp、/host、/plugin:插件代码拿到
// /tmp/... 一律按虚拟 tmp 解析,不当宿主绝对路径(宿主路径要编成
// /host/tmp/...)。POSIX 上 t.TempDir() 默认就在 /tmp 下,于是测试把
// 宿主临时目录当 workspace/技能目录/配置文件路径传给插件时,路径被
// 虚拟根截胡,落到 provider 自己的 tmp 根里找不到文件——Windows 的
// 临时目录带盘符不撞名,所以这批失败只在 Linux/macOS 出现
// (mcp/git/skill/text/plugin-helper 共 15 个)。
//
// 修法是让本包测试的临时目录避开虚拟根,而不是改虚拟根语义:
// /tmp 作为虚拟根是已发布的插件契约。仅当系统临时目录确实落在
// 虚拟根下时才迁移,迁移目标选用户缓存目录(不在任何虚拟根下)。
func TestMain(m *testing.M) {
	cleanup := relocateTempDir()
	code := m.Run()
	cleanup()
	os.Exit(code)
}

func relocateTempDir() func() {
	noop := func() {}
	if !underVirtualRoot(os.TempDir()) {
		return noop
	}
	base, err := os.UserCacheDir()
	if err != nil || underVirtualRoot(base) {
		if home, herr := os.UserHomeDir(); herr == nil {
			base = home
		}
	}
	if base == "" || underVirtualRoot(base) {
		return noop
	}
	dir, err := os.MkdirTemp(base, "ada-bridge-test-*")
	if err != nil {
		return noop
	}
	// t.TempDir/os.TempDir 读 TMPDIR(POSIX);TMP/TEMP 一并设,
	// 让被测代码里读这几个变量的路径也一致。
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		_ = os.Setenv(key, dir)
	}
	return func() { _ = os.RemoveAll(dir) }
}

func underVirtualRoot(p string) bool {
	slash := filepath.ToSlash(p)
	for _, root := range []string{"/workspace", "/tmp", "/host", "/plugin"} {
		if slash == root || strings.HasPrefix(slash, root+"/") {
			return true
		}
	}
	return false
}
