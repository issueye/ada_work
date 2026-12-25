module ada_chat/ada_index

replace ada_chat => ../../ada_chat

go 1.27.3

require (
	ada_chat v0.0.0
	golang.org/x/text v0.44.0
)

require github.com/issueye/ada_go_v2 v0.0.0 // indirect

// 与 computer_use 相同的本地 replace：ada_chat 传递依赖同仓模块，
// 发布包随二进制走，不需要模块缓存里的旧版本。
replace github.com/issueye/ada_go_v2 => ../../ada_go

replace github.com/issueye/ada_t => ../../ada_t

replace github.com/issueye/ada_plugin => ../../ada_plugin

replace github.com/issueye/ada_jsrt => ../../ada_jsrt
