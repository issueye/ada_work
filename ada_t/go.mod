module github.com/issueye/ada_t

go 1.27.3

require (
	github.com/egoist/mygo v1.0.0-beta.17
	github.com/issueye/ada_plugin v0.0.0
)

require (
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

// UI 插件契约(ui 段/产物摘要/签名信封)与 ada_go 共用;本地开发用 replace。
replace github.com/issueye/ada_plugin => ../ada_plugin
