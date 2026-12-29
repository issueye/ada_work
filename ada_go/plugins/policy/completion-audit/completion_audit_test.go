package completionaudit_test

// 端到端验证：真实 agent-loop + completion-audit 插件下，
// 「写后只跑 ls」小结不再谎称已验证；「写后跑 go test 成功」才记验证已跑。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	agentloop "github.com/issueye/ada_go_v2/plugins/core/agent-loop"
	replay "github.com/issueye/ada_go_v2/plugins/provider/llm-replay"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func callStep(id, name, args string) replay.Step {
	return replay.Step{Response: llm.Response{
		Message:   llm.Message{Role: llm.RoleAssistant},
		ToolCalls: []llm.ToolCall{{ID: id, Name: name, Args: json.RawMessage(args)}},
		Finish:    llm.FinishToolCalls,
		Usage:     llm.Usage{InputTokens: 1, OutputTokens: 1},
	}}
}

func stopStep(text string) replay.Step {
	return replay.Step{Response: llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}},
		Finish:  llm.FinishStop,
		Usage:   llm.Usage{InputTokens: 1, OutputTokens: 1},
	}}
}

func runScripted(t *testing.T, steps []replay.Step) string {
	t.Helper()
	ctx := context.Background()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	for _, id := range []string{"seam-session", "session-memory", "seam-prompts", "seam-llm", "seam-tools"} {
		kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), id, nil)
	}
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "llm-replay", map[string]any{
		"steps": steps, "models": []llm.ModelInfo{{ID: "replay", ContextWindow: 8192}}, "defaultModel": "replay",
	})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "agent-loop", map[string]any{"model": "replay"})
	kernaltest.MountByIDReady(t, ctx, app, builtins.Plugins(), "completion-audit", nil)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	for name, tags := range map[string][]string{
		"write_file": {tools.TagWrite}, "run_shell": {tools.TagShell},
	} {
		if _, err := reg.Register(tools.ToolDef{
			Name: name, Tags: tags,
			Handler: func(_ context.Context, c tools.CallInfo) (tools.Result, error) {
				return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	ag := kernaltest.Service[*agentloop.Agent](t, app, "agent")
	sess, err := ag.Open(ctx, session.Meta{ExecMode: "robot", Kind: "main"})
	kernaltest.NoErr(t, err)
	res, err := ag.Run(ctx, sess, "改文件")
	kernaltest.NoErr(t, err)
	return res.Text
}

func TestWriteAfterOnlyLsDoesNotClaimVerified(t *testing.T) {
	txt := runScripted(t, []replay.Step{
		callStep("w1", "write_file", `{"path":"a.go"}`),
		callStep("s1", "run_shell", `{"command":"ls"}`),
		stopStep("改完了"),
	})
	if !strings.Contains(txt, "【完成核对】") ||
		!strings.Contains(txt, "验证:写后未确认已知验证通过") ||
		!strings.Contains(txt, "a.go") {
		t.Fatalf("写后只跑 ls 不应声称已验证: %s", txt)
	}
}

func TestWriteAfterGoTestClaimsVerifiedWithCaveat(t *testing.T) {
	txt := runScripted(t, []replay.Step{
		callStep("w1", "write_file", `{"path":"a.go"}`),
		callStep("s1", "run_shell", `{"command":"go test ./..."}`),
		stopStep("改完了"),
	})
	if !strings.Contains(txt, "验证:写后已跑已知验证命令") || strings.Contains(txt, "未完成/不符") {
		t.Fatalf("写后 go test 通过应记验证已跑: %s", txt)
	}
}
