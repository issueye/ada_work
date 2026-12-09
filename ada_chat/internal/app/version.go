package app

// 发布版本号：由 scripts/package.ps1（或 build.bat）在编译期用 -ldflags -X 注入，
// 与 ada 二进制同源——两者都来自仓库根的 VERSION 文件。
//
// 源码直接 go build 时保持 "dev"：本地调试产物不该被当成正式发布版。

var (
	// Version 是发布版本号，例如 "0.1.1"。
	Version = "dev"
	// Commit 是发布对应的提交短哈希；没有时为空。
	Commit = ""
)

// VersionText 返回界面展示用的版本描述。发布包里带提交，便于对着包名核对。
func VersionText() string {
	if Commit == "" {
		return Version
	}
	return Version + "(提交 " + Commit + ")"
}
