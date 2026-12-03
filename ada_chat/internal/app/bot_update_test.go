package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// strp 返回字符串指针,用来构造「显式给出这个字段」的 bot/update 输入。
func strp(s string) *string { return &s }

// TestUpdateBotByOps 守住 agent 修改机器人的规则:只改传入的字段、名字不能重名、
// 工作目录必须是绝对路径、权限不能高于发起方、不能改自己的进程级配置。
func TestUpdateBotByOps(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))

	a := &App{nextID: 10, Engine: &stubEngine{}}
	a.Bots = []*Bot{
		{ID: 1, Name: "小张", Workspace: dir, Permission: PermissionFull},
		{ID: 2, Name: "小林", Description: "旧介绍", Workspace: other, Permission: PermissionWorkspace},
	}

	// 只改名称与介绍:不动进程级配置,不应重启。
	info, err := a.UpdateBotByOps(1, "小林", BotUpdateInput{
		Name: strp("新名字"), Description: strp("新介绍"),
	})
	if err != nil {
		t.Fatalf("修改失败: %v", err)
	}
	if info.Name != "新名字" {
		t.Fatalf("名字没更新: %+v", info)
	}
	target := a.BotByID(2)
	if target.Name != "新名字" || target.Description != "新介绍" {
		t.Fatalf("字段没有写回机器人: %+v", target)
	}
	if got := a.Engine.(*stubEngine); len(got.started)+len(got.stopped) != 0 {
		t.Fatalf("只改资料不应重启进程: started=%v stopped=%v", got.started, got.stopped)
	}

	// 与别的机器人重名要拒绝。
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Name: strp("小张")}); err == nil ||
		!strings.Contains(err.Error(), "同名") {
		t.Fatalf("重名应拒绝,实际 %v", err)
	}
	// 工作目录不能为空,也不能是相对路径。
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Workspace: strp(" ")}); err == nil {
		t.Fatal("空工作目录应拒绝")
	}
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Workspace: strp("sub")}); err == nil ||
		!strings.Contains(err.Error(), "绝对路径") {
		t.Fatalf("相对工作目录应拒绝,实际 %v", err)
	}
	// 非法权限档位要拒绝。
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Permission: strp("root")}); err == nil {
		t.Fatal("非法权限档位应拒绝")
	}
	// 目标不存在时报错。
	if _, err := a.UpdateBotByOps(1, "不存在", BotUpdateInput{Name: strp("x")}); err == nil {
		t.Fatal("目标不存在应报错")
	}

	// 改目标的思考等级:写回并重启它的进程。
	target.State = BotRunning
	beforeThinkStart, beforeThinkStop := len(a.Engine.(*stubEngine).started), len(a.Engine.(*stubEngine).stopped)
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Thinking: strp("high")}); err != nil {
		t.Fatalf("改思考等级应允许: %v", err)
	}
	gotThink := a.Engine.(*stubEngine)
	if len(gotThink.stopped) != beforeThinkStop+1 || len(gotThink.started) != beforeThinkStart+1 {
		t.Fatalf("思考等级变化应重启进程: started=%v stopped=%v", gotThink.started, gotThink.stopped)
	}
	if a.BotByID(2).Thinking != "high" {
		t.Fatalf("思考等级没有写回: %q", a.BotByID(2).Thinking)
	}

	// 把目标从工作区修改提到完全权限:发起方也是完全权限,允许,且会重启它的进程。
	beforeStart, beforeStop := len(a.Engine.(*stubEngine).started), len(a.Engine.(*stubEngine).stopped)
	target.State = BotRunning
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Permission: strp(PermissionFull)}); err != nil {
		t.Fatalf("同档位权限应允许: %v", err)
	}
	got := a.Engine.(*stubEngine)
	if len(got.stopped) != beforeStop+1 || len(got.started) != beforeStart+1 {
		t.Fatalf("权限变化应重启进程: started=%v stopped=%v", got.started, got.stopped)
	}
	if a.BotByID(2).Permission != PermissionFull {
		t.Fatalf("权限没有写回: %q", a.BotByID(2).Permission)
	}

	// 发起方降成工作区修改后,不能再把目标升到完全权限。
	a.BotByID(1).Permission = PermissionWorkspace
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Permission: strp(PermissionFull)}); err == nil ||
		!strings.Contains(err.Error(), "不能高于") {
		t.Fatalf("提权应拒绝,实际 %v", err)
	}

	// 改自己的工作目录/权限/模型会重启承载当前这一轮的进程,必须拒绝。
	if _, err := a.UpdateBotByOps(1, "小张", BotUpdateInput{Permission: strp(PermissionReadOnly)}); err == nil ||
		!strings.Contains(err.Error(), "不能修改自己") {
		t.Fatalf("改自己的权限应拒绝,实际 %v", err)
	}
	if _, err := a.UpdateBotByOps(1, "小张", BotUpdateInput{Model: strp("other-model")}); err == nil {
		t.Fatal("改自己的模型应拒绝")
	}
	if _, err := a.UpdateBotByOps(1, "小张", BotUpdateInput{Thinking: strp("high")}); err == nil ||
		!strings.Contains(err.Error(), "不能修改自己") {
		t.Fatalf("改自己的思考等级应拒绝,实际 %v", err)
	}
	// 改自己的名字与介绍是允许的。
	if _, err := a.UpdateBotByOps(1, "小张", BotUpdateInput{Description: strp("改个介绍")}); err != nil {
		t.Fatalf("改自己的介绍应允许: %v", err)
	}
	if a.BotByID(1).Description != "改个介绍" {
		t.Fatalf("介绍没有写回: %q", a.BotByID(1).Description)
	}

	// 空串表示清空可选字段(介绍、提示词、模型)。
	if _, err := a.UpdateBotByOps(1, "新名字", BotUpdateInput{Model: strp(""), Description: strp("")}); err != nil {
		t.Fatalf("清空模型/介绍应允许: %v", err)
	}
	if a.BotByID(2).Model != "" || a.BotByID(2).Description != "" {
		t.Fatalf("空串应清空字段: %+v", a.BotByID(2))
	}
}
