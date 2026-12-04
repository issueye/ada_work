module ada_chat

go 1.27.3

require (
	github.com/egoist/mygo v0.10.0
	github.com/firede/limu v0.5.1
	github.com/firede/limu/limumygo v0.5.1
	github.com/issueye/ada_plugin v0.0.0
	github.com/issueye/ada_t v0.0.0-20261124083554-a4f16242a7af
	github.com/lobehub/lobe-mygo v0.0.0-20261116124832-d88b4ad7f238
)

// UI 运行时与插件契约在同一个仓库,本地开发用 replace 指向同级目录;
// 发布包随二进制走,不需要模块缓存里的旧版本。
replace github.com/issueye/ada_t => ../ada_t

replace github.com/issueye/ada_plugin => ../ada_plugin

require (
	github.com/MoeForge/moejs v0.1.0-alpha.11 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/evanw/esbuild v0.28.2 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/image v0.47.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	rsc.io/qr v0.2.0 // indirect
)
