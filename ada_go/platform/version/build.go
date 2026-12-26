package version

// Build 是编译时注入的发布版本号，例如 "0.1.1"。
//
// 源码里保持 "dev"：从源码直接 `go build` 得到的产物不该被当成正式发布版；
// 正式版由 scripts/build.ps1 读仓库根的 VERSION 文件、经 -ldflags -X 写进来。
var Build = "dev"

// Commit 是编译时注入的提交短哈希；发布包里用它把「这一版到底是哪次提交」对上。
var Commit = ""

// BuildTime 是编译时注入的构建时间（RFC3339）；dev 构建为空。
var BuildTime = ""

// String 返回展示用的版本描述：「0.1.1(提交 abc1234)」；没有提交信息时只有版本号。
func String() string {
	if Commit == "" {
		return Build
	}
	return Build + "(提交 " + Commit + ")"
}

// Line 是五件套统一的 --version 一行口径：「<名称> <版本> <提交> <构建时间>」，
// 缺失字段填「-」占位不省略——桌面端按空格切分核对同批提交，字段数恒定
// 才不会把旧版少报误读成对齐。ada/ada-relay 与各 sidecar 共用此形状。
func Line(name string) string {
	return name + " " + orDash(Build) + " " + orDash(Commit) + " " + orDash(BuildTime)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
