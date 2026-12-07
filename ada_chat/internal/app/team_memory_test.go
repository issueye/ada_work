package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTeamMemoryAddSearchForget(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := a.TeamMemoryAdd(team.ID, bots[0].ID, "登录页错误码统一用 4xxx", []string{"决策", "api"}, true, "decision-1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ID == "" || !rec.Pinned || rec.BotName != bots[0].Name {
		t.Fatalf("记录字段不对: %+v", rec)
	}
	// 同 key 幂等。
	again, err := a.TeamMemoryAdd(team.ID, bots[1].ID, "另一条内容", nil, false, "decision-1")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != rec.ID {
		t.Fatalf("同 key 应返回原记录: %s vs %s", again.ID, rec.ID)
	}
	if _, err := a.TeamMemoryAdd(team.ID, bots[1].ID, "接口层先用 mock", []string{"决策"}, false, ""); err != nil {
		t.Fatal(err)
	}
	info, err := a.TeamMemoryList(team.ID, "4xxx", 10)
	if err != nil {
		t.Fatal(err)
	}
	if info.Count != 2 || len(info.Records) != 1 || info.Records[0].ID != rec.ID {
		t.Fatalf("搜索/列表不对: %+v", info)
	}
	if info.Revision != 2 {
		t.Fatalf("revision 应递增到 2, got %d", info.Revision)
	}
	// 成员不能删别人的记录；leader 可以。
	if err := a.TeamMemoryForget(team.ID, bots[1].ID, rec.ID); err == nil {
		t.Fatal("非作者/非 leader 不应能删")
	}
	if err := a.TeamMemoryForget(team.ID, bots[0].ID, rec.ID); err != nil {
		t.Fatal(err)
	}
	info, _ = a.TeamMemoryList(team.ID, "", 10)
	if info.Count != 1 {
		t.Fatalf("删除后应剩 1 条: %+v", info)
	}

	// JSON 与 MD 都落盘，摘要可用于前置说明。
	raw, err := os.ReadFile(teamMemoryPath(team))
	if err != nil || !strings.Contains(string(raw), "接口层先用 mock") {
		t.Fatalf("memory.json 未写入: %v %s", err, raw)
	}
	md, err := os.ReadFile(teamMemoryMDPath(team))
	if err != nil || !strings.Contains(string(md), "团队共享记忆") {
		t.Fatalf("memory.md 未写入: %v %s", err, md)
	}
	if digest := a.TeamMemoryDigest(team.ID); !strings.Contains(digest, "接口层先用 mock") {
		t.Fatalf("摘要缺少记录: %s", digest)
	}
	if p := teamPersonalMemoryPath(team, bots[0].ID); !strings.Contains(p, "private-") {
		t.Fatalf("个人记忆路径不对: %s", p)
	}
	if _, err := os.Stat(filepath.Dir(teamPersonalMemoryPath(team, bots[0].ID))); err != nil {
		t.Fatalf("个人记忆目录没有创建: %v", err)
	}
}

func TestTeamMemoryForgetByUser(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID, Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := a.TeamMemoryAdd(team.ID, bots[1].ID, "普通成员写的记录", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.TeamMemoryForgetByUser(team.ID, rec.ID); err != nil {
		t.Fatal(err)
	}
	if info, _ := a.TeamMemoryList(team.ID, "", 10); info.Count != 0 {
		t.Fatalf("用户删除后应清空: %+v", info)
	}
}

func TestTeamMemoryCorruptAndNonMember(t *testing.T) {
	a, bots := newTeamFixture(t, 2)
	team, err := a.CreateTeam(TeamInput{
		Name: "组", Workspace: t.TempDir(), LeaderID: bots[0].ID,
		Members: []int{bots[0].ID, bots[1].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(teamMemoryDir(team), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(teamMemoryPath(team), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TeamMemoryList(team.ID, "", 10); err == nil {
		t.Fatal("坏 JSON 应报错，不能静默清空")
	}
	if _, err := a.TeamMemoryAdd(team.ID, 99, "x", nil, false, ""); err == nil {
		t.Fatal("非成员不能写团队记忆")
	}
}
