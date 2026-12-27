module github.com/issueye/ada_t

go 1.27.3

require (
	github.com/Cyenoch/mygoicons v0.5.0
	github.com/MoeForge/moejs v0.1.0-alpha.11
	github.com/egoist/mygo v1.0.0-beta.16
	github.com/evanw/esbuild v0.28.2
	github.com/issueye/ada_jsrt v0.0.0
	github.com/issueye/ada_plugin v0.0.0
)

require (
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

// UI 插件契约(ui 段/产物摘要/签名信封)与 ada_go 共用;本地开发用 replace。
replace github.com/issueye/ada_plugin => ../ada_plugin

// esbuild 降级封装与 ada_go 共用 ada_jsrt/compile,不再自维护 scriptc 副本。
replace github.com/issueye/ada_jsrt => ../ada_jsrt
