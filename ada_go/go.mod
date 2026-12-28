module github.com/issueye/ada_go_v2

go 1.27.3

require (
	github.com/MoeForge/moejs v0.1.1
	github.com/issueye/ada_jsrt v0.0.0
	github.com/issueye/ada_plugin v0.0.0
	github.com/issueye/ada_tsx v0.0.0
	golang.org/x/sys v0.50.0
)

require (
	github.com/MoeForge/moego v0.1.0-alpha.3 // indirect
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/egoist/mygo v1.0.0-beta.17 // indirect
	github.com/evanw/esbuild v0.28.2 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

// 执行层(compile/jsrt)已抽到同级目录的独立库 ada_jsrt。
// 本地开发用 replace;ada_jsrt 发布后改成真实版本号并删除这一行,CI 才能只 checkout 本仓库。
replace github.com/issueye/ada_jsrt => ../ada_jsrt

// UI 插件契约(ui 段/产物摘要/签名信封)与 ada_t 共用;同样先用本地 replace。
replace github.com/issueye/ada_plugin => ../ada_plugin

// 前端插件 ada_tsx 运行时(format 3 bundle 编译,ada pack 用);同样先用本地 replace。
replace github.com/issueye/ada_tsx => ../ada_tsx
