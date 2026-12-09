package version

// Build 是编译时注入的发布版本号，例如 "0.1.1"。
//
// 源码里保持 "dev"：从源码直接 `go build` 得到的产物不该被当成正式发布版；
// 正式版由 scripts/build.ps1 读仓库根的 VERSION 文件、经 -ldflags -X 写进来。
var Build = "dev"

// Commit 是编译时注入的提交短哈希；发布包里用它把「这一版到底是哪次提交」对上。
var Commit = ""

// String 返回展示用的版本描述：「0.1.1(提交 abc1234)」；没有提交信息时只有版本号。
func String() string {
	if Commit == "" {
		return Build
	}
	return Build + "(提交 " + Commit + ")"
}
