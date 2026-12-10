package ui_test

// 工具行要把参数平铺显示在工具名后面(DSH 的形态),超宽由 SingleLine 收成省略号。
// 以前只有展开之后才看得到参数,用户扫过程区时不知道「这次到底跑了什么」。

import (
	"strconv"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// toolApp 造一轮带工具调用的回答;手写 Args 与结果,模拟 agent 上报的形态。
func toolApp(t *testing.T, name, args string) (*app.App, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	call := &app.ToolCall{ID: "c1", Name: name, Args: args, State: app.ToolDone, Result: "ok"}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, Text: "跑完了", Streaming: true,
		// 工具行按 Part 顺序渲染:只给 Tools 不铺 Parts,界面不会画这一行。
		Parts: []app.Part{{Kind: app.PartTool, ToolID: call.ID}},
		Tools: []*app.ToolCall{call},
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, tt
}

// TestToolRowShowsPrimaryParam 守住主参数上标题:run_shell 后面跟的是命令本身。
func TestToolRowShowsPrimaryParam(t *testing.T) {
	_, tt := toolApp(t, "run_shell", `{"command":".ada-tmp\\check3.bat","dir":"/workspace","timeoutSeconds":300}`)
	if !tt.HasText(".ada-tmp\\check3.bat") && !tt.HasText(".ada-tmp/check3.bat") {
		t.Fatalf("工具行应显示命令本身\n文本: %v", tt.Texts())
	}
	shot(t, tt, "tool-row-param.png")
}

// TestToolRowTruncatesLongParam 守住超宽:一行放不下时收成省略号,
// 而不是把状态和耗时的位置挤走(或让整行换行把过程区撑高)。
func TestToolRowTruncatesLongParam(t *testing.T) {
	long := "powershell -NoProfile -Command \"" + strings.Repeat("Write-Host '一段很长的输出';", 12) + "\""
	_, tt := toolApp(t, "run_shell", `{"command":`+strconv.Quote(long)+`}`)
	tt.Frame()
	if _, ok := tt.Find("已完成"); !ok {
		t.Fatalf("状态仍应在行尾可见")
	}
	shot(t, tt, "tool-row-long.png")
}

// TestToolRowFallsBackToPairs 守住没有主参数的插件工具:按 k=v 平铺。
func TestToolRowFallsBackToPairs(t *testing.T) {
	_, tt := toolApp(t, "some_plugin_tool", `{"alpha":"一","beta":2}`)
	if !tt.HasText("alpha=一, beta=2") {
		t.Fatalf("无主参数时应平铺成 k=v\n文本: %v", tt.Texts())
	}
}

// TestToolParamLine 直接守压缩函数:换行、超长都收成一行,结构型参数不展开。
func TestToolParamLine(t *testing.T) {
	cases := []struct {
		name, args, want string
	}{
		{"run_shell", `{"command":"echo a\nb"}`, "echo a b"},
		{"write_file", `{"path":"a.txt","content":"很长的正文"}`, "a.txt"},
		{"x_tool", `{"z":1,"a":"二"}`, "a=二, z=1"},
		{"x_tool", `{"data":{"k":1},"ok":true}`, "ok=true"},
		{"run_shell", ``, ""},
		{"run_shell", `not json`, ""},
	}
	for _, c := range cases {
		got := ui.ToolParamLineForTest(&app.ToolCall{Name: c.name, Args: c.args})
		if got != c.want {
			t.Fatalf("%s %s -> %q,期望 %q", c.name, c.args, got, c.want)
		}
	}
}
