package bot

import (
	"context"
	"encoding/json"
	"testing"

	"ada_chat/internal/app"
)

// TestRPCTeamItemLifecycle 守住登记簿的 RPC 链路：登记 → 列表/过滤 → 更新状态，
// 以及把登记项 id 传进 team_assign 后任务回指登记项。
func TestRPCTeamItemLifecycle(t *testing.T) {
	a, s, r := teamRPCFixture(t)
	add, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "kind": "requirement", "title": "支持需求登记",
		"detail": "分析后先登记需求，再按 itemId 派单。", "priority": "high",
	})
	raw, err := s.rpcTeamItemAdd(r, add)
	if err != nil {
		t.Fatalf("team/item.add 失败: %v", err)
	}
	item, ok := raw.(*app.TeamItem)
	if !ok || item.ID == 0 || item.Kind != app.TeamItemRequirement || item.Status != app.TeamItemOpen ||
		item.Priority != app.TeamItemPriorityHigh || item.CreatedByName != "小A" {
		t.Fatalf("add 结果不符: %#v", raw)
	}

	list, _ := json.Marshal(map[string]any{"sessionId": "s1", "kind": "requirement", "status": "open"})
	raw, err = s.rpcTeamItemList(r, list)
	if err != nil {
		t.Fatalf("team/item.list 失败: %v", err)
	}
	payload := raw.(map[string]any)
	items := payload["items"].([]*app.TeamItem)
	if len(items) != 1 || items[0].ID != item.ID {
		t.Fatalf("list 结果不符: %#v", raw)
	}
	if counts := payload["counts"].(map[string]int); counts[app.TeamItemRequirement] != 1 {
		t.Fatalf("counts 不符: %#v", counts)
	}

	update, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "itemId": item.ID, "status": "in_progress", "priority": "urgent",
	})
	raw, err = s.rpcTeamItemUpdate(r, update)
	if err != nil {
		t.Fatalf("team/item.update 失败: %v", err)
	}
	updated := raw.(*app.TeamItem)
	if updated.Status != app.TeamItemInProgress || updated.Priority != app.TeamItemPriorityUrgent {
		t.Fatalf("update 结果不符: %#v", raw)
	}

	assign, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小B", "title": "实现登记簿", "brief": "按登记需求实现",
		"itemId": item.ID,
	})
	raw, err = s.rpcTeamAssign(r, context.Background(), assign)
	if err != nil {
		t.Fatalf("带登记的 team/assign 失败: %v", err)
	}
	task := raw.(app.TeamTask)
	if task.ItemID != item.ID {
		t.Fatalf("任务未回指登记项: %+v", task)
	}
	after := a.TeamItemByID(task.TeamID, item.ID)
	if after == nil || len(after.TaskIDs) != 1 || after.TaskIDs[0] != task.ID {
		t.Fatalf("登记项没有记录任务关联: %+v", after)
	}

	missing, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "to": "小B", "title": "不存在", "brief": "x", "itemId": 999999,
	})
	if _, err := s.rpcTeamAssign(r, context.Background(), missing); err == nil {
		t.Fatal("不存在的 itemId 应报错")
	}
}
