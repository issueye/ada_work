package bot

// schedule.* 反向方法的共享进程隔离回归:两个机器人共用同一个 RPC instance,
// 不同 agent sessionId 发起的 schedule.create/list/toggle/delete 必须落到
// 各自 botID 的家目录 schedules.json,而不是共享进程环境变量里的那一份。

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

func TestScheduleRPCHandlersIsolateSharedInstanceBots(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	ws := t.TempDir()
	eng := &schedTestEngine{}
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "甲", Workspace: ws},
			{ID: 2, Name: "乙", Workspace: ws},
		},
		Engine: eng,
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	// 同工作区共享一个 instance,rpcBindings 按会话区分机器人。
	r := &instance{rpcBindings: map[string]rpcBinding{
		"agent-sess-1": {BotID: 1, SessionID: 101},
		"agent-sess-2": {BotID: 2, SessionID: 102},
	}}

	create := func(sid, title string, enabled *bool) map[string]any {
		p, _ := json.Marshal(map[string]any{
			"sessionId": sid, "cron": "0 9 * * *", "prompt": title + "的提示", "title": title, "enabled": enabled,
		})
		out, err := s.rpcScheduleCreate(r, p)
		if err != nil {
			t.Fatalf("schedule.create(%s) 失败: %v", sid, err)
		}
		return out.(map[string]any)
	}
	off := false
	c1 := create("agent-sess-1", "甲任务", nil)
	c2 := create("agent-sess-2", "乙任务", &off)
	if c1["enabled"] != true || c2["enabled"] != false {
		t.Fatalf("enabled 参数未透传: c1=%v c2=%v", c1, c2)
	}

	// 文件级核对:各写各的 schedules.json,互不串号。
	if list := a.Schedules(1); len(list) != 1 || list[0].Title != "甲任务" {
		t.Fatalf("机器人 1 清单不符: %+v", list)
	}
	if list := a.Schedules(2); len(list) != 1 || list[0].Title != "乙任务" || list[0].Enabled {
		t.Fatalf("机器人 2 清单不符: %+v", list)
	}

	// toggle 显式 enabled=true 应开启(不是取反),且只改机器人 2 的任务。
	id2 := c2["id"].(string)
	pTog, _ := json.Marshal(map[string]any{"sessionId": "agent-sess-2", "id": id2, "enabled": true})
	if _, err := s.rpcScheduleToggle(r, pTog); err != nil {
		t.Fatal(err)
	}
	if list := a.Schedules(2); len(list) != 1 || !list[0].Enabled {
		t.Fatalf("toggle enabled=true 后应启用: %+v", list)
	}
	if list := a.Schedules(1); len(list) != 1 || !list[0].Enabled {
		t.Fatalf("机器人 1 不应被误改: %+v", list)
	}

	// list 只返回调用方自己的任务。
	pList, _ := json.Marshal(map[string]string{"sessionId": "agent-sess-2"})
	rawList, err := s.rpcScheduleList(r, pList)
	if err != nil {
		t.Fatal(err)
	}
	lm := rawList.(map[string]any)
	rows := lm["tasks"].([]scheduleRPCTask)
	if lm["count"] != 1 || len(rows) != 1 || rows[0].Title != "乙任务" {
		t.Fatalf("schedule.list 应按机器人隔离: %+v", lm)
	}

	// delete 不能越界删别的机器人的同 id(这里跨机器人 id 也验证不存在报错)。
	pDel1, _ := json.Marshal(map[string]string{"sessionId": "agent-sess-1", "id": id2})
	if _, err := s.rpcScheduleDelete(r, pDel1); err == nil {
		t.Fatal("机器人 1 不应能删掉机器人 2 的任务")
	}

	// 未绑定机器人或已删除机器人的会话拒绝操作。
	pBad, _ := json.Marshal(map[string]any{"sessionId": "unknown-sess", "limit": 10})
	if _, err := s.rpcScheduleList(r, pBad); err == nil {
		t.Fatal("未绑定会话应报错")
	}
	a.Bots = a.Bots[:1] // 移除机器人 2
	if _, err := s.rpcScheduleList(r, pList); err == nil {
		t.Fatal("已删除机器人应报错,不能静默建空清单")
	}
}

type schedTestEngine struct{}

func (*schedTestEngine) Start(b *app.Bot) error                  { b.State = app.BotRunning; return nil }
func (*schedTestEngine) Stop(int) error                          { return nil }
func (*schedTestEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (*schedTestEngine) Cancel(int, int) error                   { return nil }
func (*schedTestEngine) Approve(int, string, bool, string) error { return nil }
func (*schedTestEngine) Close() error                            { return nil }
