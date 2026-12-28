module ada_chat

go 1.27.3

require (
	ada_chat/ada_kako v0.0.0
	github.com/Cyenoch/mygoicons v0.5.0
	github.com/egoist/mygo v1.0.0-beta.17
	github.com/firede/limu v0.6.0
	github.com/firede/limu/limumygo v0.6.0
	github.com/issueye/ada_go_v2 v0.0.0
	github.com/issueye/ada_jsrt v0.0.0
	github.com/issueye/ada_plugin v0.0.0
	github.com/issueye/ada_t v0.0.0-20261124083554-a4f16242a7af
	github.com/issueye/ada_tsx v0.0.0
	golang.org/x/image v0.48.0
)

require (
	github.com/MoeForge/moego v0.1.0-alpha.3 // indirect
	github.com/MoeForge/moejs v0.1.1 // indirect
	github.com/aymanbagabas/go-pty v0.2.3 // indirect
	github.com/cloudflare/circl v1.6.3 // indirect
	github.com/creack/pty v1.1.24 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/evanw/esbuild v0.28.2 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/kr/fs v0.1.0 // indirect
	github.com/pkg/sftp v1.13.12 // indirect
	github.com/u-root/u-root v0.16.0 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

// UI 运行时与插件契约在同一个仓库,本地开发用 replace 指向同级目录;
// 发布包随二进制走,不需要模块缓存里的旧版本。
replace ada_chat/ada_kako => ../plugins/ada_kako

replace github.com/issueye/ada_t => ../ada_t

replace github.com/issueye/ada_plugin => ../ada_plugin

// 桌面宿主只 import ada_go 的「线格式 + 控制契约」子包(control-rpc/wire、control-rpc/client、
// seam/control、seamerr)与 L2 基础设施 platform/install(assets 下载缓存引擎,
// 语义索引模型下载用,批 D3),不 import 任何 agent 实现;这样两端共用同一份
// 编解码,S3 的 ACP/RPC 双跑才是在比同一件事(ADR 0026)。
replace github.com/issueye/ada_go_v2 => ../ada_go

replace github.com/issueye/ada_jsrt => ../ada_jsrt

replace github.com/issueye/ada_tsx => ../ada_tsx
