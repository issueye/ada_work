package bot

import (
	"encoding/json"
	"errors"
	"strings"

	"ada_chat/internal/app"
)

func teamItemSnapshot(it *app.TeamItem) *app.TeamItem {
	if it == nil {
		return nil
	}
	out := *it
	out.TaskIDs = append([]int(nil), it.TaskIDs...)
	return &out
}

// rpcTeamItemAdd 由项目组成员登记需求或问题；身份只来自会话绑定。
func (s *Supervisor) rpcTeamItemAdd(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Kind      string `json:"kind"`
		Title     string `json:"title"`
		Detail    string `json:"detail"`
		Priority  string `json:"priority,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/item.add 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out *app.TeamItem
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		it, err := s.app.TeamItemAdd(team.ID, botID, p.Kind, p.Title, p.Detail, p.Priority)
		if err != nil {
			op = err
			return
		}
		out = teamItemSnapshot(it)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}

// rpcTeamItemList 列出项目组登记的需求/问题，可按 kind、status 与文本过滤。
func (s *Supervisor) rpcTeamItemList(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Kind      string `json:"kind,omitempty"`
		Status    string `json:"status,omitempty"`
		Query     string `json:"query,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return nil, errors.New("team/item.list 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var (
		items  []*app.TeamItem
		counts map[string]int
		op     error
	)
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		items, op = s.app.TeamItemList(team.ID, p.Kind, p.Status, p.Query, p.Limit)
		if op != nil {
			return
		}
		counts = s.app.TeamItemCounts(team.ID)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return map[string]any{"items": items, "counts": counts}, nil
}

// rpcTeamItemUpdate 更新登记项的标题/说明/状态/优先级。
func (s *Supervisor) rpcTeamItemUpdate(r *instance, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		ItemID    int    `json:"itemId"`
		Title     string `json:"title,omitempty"`
		Detail    string `json:"detail,omitempty"`
		Status    string `json:"status,omitempty"`
		Priority  string `json:"priority,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" || p.ItemID <= 0 {
		return nil, errors.New("team/item.update 参数非法")
	}
	botID, err := s.bindingBot(r, p.SessionID)
	if err != nil {
		return nil, err
	}
	var out *app.TeamItem
	var op error
	if !s.app.OnUI(func() {
		team := s.app.TeamOfBot(botID)
		if team == nil {
			op = errors.New("当前机器人不在项目组里")
			return
		}
		it, err := s.app.TeamItemUpdate(team.ID, botID, p.ItemID, app.TeamItemPatch{
			Title: strings.TrimSpace(p.Title), Detail: strings.TrimSpace(p.Detail),
			Status: strings.TrimSpace(p.Status), Priority: strings.TrimSpace(p.Priority),
		})
		if err != nil {
			op = err
			return
		}
		out = teamItemSnapshot(it)
	}) {
		return nil, errors.New("界面线程未响应")
	}
	if op != nil {
		return nil, op
	}
	return out, nil
}
