package bot

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// rpcFixture 造一个绑定了 s1 会话的机器人小A,供反向方法回归用。
func rpcFixture(t *testing.T) (*app.App, *Supervisor, *instance) {
	t.Helper()
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(restore)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	a.Engine = &recordingEngine{}
	a.Bots[0].State, a.Bots[1].State = app.BotRunning, app.BotRunning
	a.SetDispatch(func(fn func()) { fn() })
	a.OpenBotChat(1)
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, SessionID: a.Current().ID}}}
	return a, s, r
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
