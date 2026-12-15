package app

import (
	"strings"
	"testing"
)

// TestTeamItemAddListUpdate 守住需求/问题登记簿的增查改、过滤与权限。
func TestTeamItemAddListUpdate(t *testing.T) {
	a, leader, member, team := teamTaskFixture(t)
	req, err := a.TeamItemAdd(team.ID, leader.ID, TeamItemRequirement, "支持需求登记",
		"leader 分析后先登记需求，再按 itemId 派单。", TeamItemPriorityHigh)
	if err != nil {
		t.Fatal(err)
	}
	if req.ID == 0 || req.Status != TeamItemOpen || req.Priority != TeamItemPriorityHigh ||
		req.CreatedBy != leader.ID || req.CreatedByName != leader.Name {
		t.Fatalf("新登记需求不对: %+v", req)
	}
	issue, err := a.TeamItemAdd(team.ID, member.ID, TeamItemIssue, "任务浮窗贴边",
		"复现：右上角任务卡离消息区边缘只有 12px；期望留出 16px。", "")
	if err != nil {
		t.Fatal(err)
	}
	if issue.Priority != TeamItemPriorityNormal || issue.Status != TeamItemOpen {
		t.Fatalf("问题默认优先级/状态不对: %+v", issue)
	}
	all, err := a.TeamItemList(team.ID, "", "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ID != issue.ID || all[1].ID != req.ID {
		t.Fatalf("列表应按新到旧: %+v", all)
	}
	reqs, err := a.TeamItemList(team.ID, TeamItemRequirement, "", "", 100)
	if err != nil || len(reqs) != 1 || reqs[0].ID != req.ID {
		t.Fatalf("kind 过滤失败: %+v %v", reqs, err)
	}
	open, err := a.TeamItemList(team.ID, "", TeamItemOpen, "", 100)
	if err != nil || len(open) != 2 {
		t.Fatalf("status 过滤失败: %+v %v", open, err)
	}
	found, err := a.TeamItemList(team.ID, "", "", "复现", 100)
	if err != nil || len(found) != 1 || found[0].ID != issue.ID {
		t.Fatalf("query 过滤失败: %+v %v", found, err)
	}
	got, err := a.TeamItemUpdate(team.ID, leader.ID, req.ID, TeamItemPatch{
		Status: TeamItemInProgress, Priority: TeamItemPriorityUrgent,
	})
	if err != nil || got.Status != TeamItemInProgress || got.Priority != TeamItemPriorityUrgent {
		t.Fatalf("更新状态/优先级失败: %+v %v", got, err)
	}
	if got.UpdatedAt.Before(req.UpdatedAt) {
		t.Fatal("更新时间不应倒退")
	}
	if got.Title != req.Title || got.Detail != req.Detail {
		t.Fatalf("未提供的字段不应被改动: %+v", got)
	}
	if _, err := a.TeamItemUpdate(team.ID, member.ID, req.ID, TeamItemPatch{Status: TeamItemDone}); err != nil {
		t.Fatalf("成员应能更新登记状态: %v", err)
	}
	if _, err := a.TeamItemUpdate(team.ID, 0, req.ID, TeamItemPatch{Status: TeamItemClosed}); err != nil {
		t.Fatalf("用户从界面应能更新登记状态: %v", err)
	}
	if got := a.TeamItemByID(team.ID, req.ID); got == nil || got.Status != TeamItemClosed {
		t.Fatalf("重新读取状态不对: %+v", got)
	}
	if counts := a.TeamItemCounts(team.ID); counts[TeamItemRequirement] != 1 || counts[TeamItemIssue] != 1 {
		t.Fatalf("登记计数不对: %+v", counts)
	}
	if info, err := a.TeamInfoForBot(leader.ID); err != nil || info.ItemCounts[TeamItemRequirement] != 1 || info.ItemCounts[TeamItemIssue] != 1 {
		t.Fatalf("team_info 登记计数不对: %+v %v", info.ItemCounts, err)
	}
	if _, err := a.TeamItemAdd(team.ID, leader.ID, "risk", "x", "y", ""); err == nil {
		t.Fatal("不支持的 kind 应报错")
	}
	if _, err := a.TeamItemAdd(team.ID, leader.ID, TeamItemRequirement, "无说明", " ", ""); err == nil ||
		!strings.Contains(err.Error(), "登记说明不能为空") {
		t.Fatalf("空说明应报错: %v", err)
	}
	outside := &Bot{ID: 99, Name: "外人", Workspace: t.TempDir()}
	a.Bots = append(a.Bots, outside)
	if _, err := a.TeamItemAdd(team.ID, outside.ID, TeamItemIssue, "x", "y", ""); err == nil {
		t.Fatal("非成员不能登记")
	}
	if _, err := a.TeamItemUpdate(team.ID, outside.ID, req.ID, TeamItemPatch{Status: TeamItemOpen}); err == nil {
		t.Fatal("非成员不能更新")
	}
}

// TestTeamTaskAssignRequiresRegisteredItem 守住「先登记、后指派」：带 itemId 的任务
// 会回指登记项并把它推进到处理中；不存在的/已关闭的登记项不能派单。
func TestTeamTaskAssignRequiresRegisteredItem(t *testing.T) {
	a, leader, member, team := teamTaskFixture(t)
	item, err := a.TeamItemAdd(team.ID, leader.ID, TeamItemRequirement, "登录页修复",
		"范围：错误码统一；验收：测试覆盖 4xxx 与 5xxx。", TeamItemPriorityHigh)
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.TeamTaskAssign(team.ID, leader.ID, member.Name, "修复登录错误码",
		"按需求 #"+itoaTest(item.ID)+" 执行并验证", "item-key", false, nil, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.ItemID != item.ID {
		t.Fatalf("任务应关联登记项 #%d，实际 itemId=%d", item.ID, task.ItemID)
	}
	after := a.TeamItemByID(team.ID, item.ID)
	if after == nil || after.Status != TeamItemInProgress || len(after.TaskIDs) != 1 || after.TaskIDs[0] != task.ID {
		t.Fatalf("派单后登记项应改为处理中并记录关联任务: %+v", after)
	}
	count := len(a.Tasks)
	if _, err := a.TeamTaskAssign(team.ID, leader.ID, member.Name, "不存在的项", "x", "", false, nil, 999999); err == nil {
		t.Fatal("不存在的 itemId 不应创建任务")
	}
	if len(a.Tasks) != count {
		t.Fatal("失败的指派不应留下任务")
	}
	if _, err := a.TeamItemUpdate(team.ID, leader.ID, item.ID, TeamItemPatch{Status: TeamItemClosed}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TeamTaskAssign(team.ID, leader.ID, member.Name, "已关闭的项", "x", "", false, nil, item.ID); err == nil {
		t.Fatal("已关闭的登记项不应继续派单")
	}
	if len(a.Tasks) != count {
		t.Fatal("关闭项上的失败指派不应留下任务")
	}
}

// TestTeamItemPersistsAndDeleteTeamCleans 守住登记簿随 state 落盘、重启后仍在，
// 以及删除项目组时不会留下孤儿登记项。
func TestTeamItemPersistsAndDeleteTeamCleans(t *testing.T) {
	a, leader, _, team := teamTaskFixture(t)
	it, err := a.TeamItemAdd(team.ID, leader.ID, TeamItemIssue, "重启丢失登记", "验证持久化", TeamItemPriorityHigh)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SaveState(); err != nil {
		t.Fatal(err)
	}
	b := &App{}
	b.restore()
	got := b.TeamItemByID(team.ID, it.ID)
	if got == nil || got.Title != it.Title || got.Kind != TeamItemIssue || got.Priority != TeamItemPriorityHigh {
		t.Fatalf("重启后登记项丢失或字段不对: %+v", got)
	}
	if b.nextID < it.ID {
		t.Fatalf("nextID 未把登记项 id 计入: nextID=%d item=%d", b.nextID, it.ID)
	}
	if err := a.DeleteTeam(team.ID); err != nil {
		t.Fatal(err)
	}
	if len(a.TeamItems) != 0 {
		t.Fatalf("删项目组后应清掉登记项: %+v", a.TeamItems)
	}
}

// itoaTest 是测试内小助手，避免为一个整数引入 strconv。
func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var d [20]byte
	i := len(d)
	for n > 0 {
		i--
		d[i] = byte('0' + n%10)
		n /= 10
	}
	return string(d[i:])
}
