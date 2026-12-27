module ada_mobile

go 1.27.3

tool github.com/egoist/mygo/cmd/mygo

require (
	github.com/Cyenoch/mygoicons v0.5.0
	github.com/Cyenoch/mygoui v0.6.0
	github.com/egoist/mygo v1.0.0-beta.16
	github.com/issueye/ada_go_v2 v0.0.0
)

require (
	github.com/Cyenoch/mygostack v0.6.0 // indirect
	github.com/ProtonMail/go-crypto v1.5.2 // indirect
	github.com/cloudflare/circl v1.6.5 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/klauspost/compress v1.20.4 // indirect
	github.com/ulikunitz/xz v0.5.17 // indirect
	go.digitalxero.dev/rpm v0.3.4 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

replace github.com/issueye/ada_go_v2 => ../ada_go

replace github.com/issueye/ada_jsrt => ../ada_jsrt

replace github.com/issueye/ada_plugin => ../ada_plugin

// mygoui v0.6.0(上游最新)锁 mygo beta.14,与 beta.16 差一处 OnLink 签名;
// 本地裁剪 fork 只打该补丁,上游出适配版后删除,见 third_party/mygoui/README.md。
replace github.com/Cyenoch/mygoui => ./third_party/mygoui
