module ada_chat/computer_use

replace ada_chat => ../../ada_chat

go 1.27.3

require (
	ada_chat v0.0.0
	github.com/issueye/ada_go_v2 v0.0.0
	golang.org/x/sys v0.50.0
)

replace github.com/issueye/ada_go_v2 => ../../ada_go

replace github.com/issueye/ada_t => ../../ada_t

replace github.com/issueye/ada_plugin => ../../ada_plugin

replace github.com/issueye/ada_jsrt => ../../ada_jsrt
