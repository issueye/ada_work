package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// ---- 权限确认 ----

// permissionTimeout 是权限审批的最长等待；超时按取消回传并在会话内留注记。
// 测试可改小。
var permissionTimeout = 25 * time.Second

// permissionPrompt 是一次等待用户决定的权限请求。
type permissionPrompt struct {
	req      control.PermissionRequest
	reply    chan control.PermissionDecision
	deadline time.Time
}

// remainingText 是卡片上的倒计时文案；now 由 app 的秒级时钟驱动。
func remainingText(deadline time.Time, nowUnix int64) string {
	left := int(deadline.Unix() - nowUnix)
	if left < 0 {
		left = 0
	}
	if left >= 60 {
		return fmt.Sprintf("剩余 %d 分 %02d 秒", left/60, left%60)
	}
	return fmt.Sprintf("剩余 %d 秒", left)
}

func (a *app) handlePermission(ctx context.Context, raw json.RawMessage) (any, error) {
	var req control.PermissionRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.SessionID == "" {
		return control.PermissionDecision{Cancelled: true}, nil
	}
	p := &permissionPrompt{
		req:      req,
		reply:    make(chan control.PermissionDecision, 1),
		deadline: time.Now().Add(permissionTimeout),
	}
	a.startClock()
	a.postRun(func() {
		list := append(a.permissions.Peek(), p)
		a.permissions.Set(list)
		a.clock.Set(time.Now().Unix())
		a.notifyPending(req.SessionID, "需要审批", permissionNoticeDetail(req))
	})
	timer := time.NewTimer(permissionTimeout)
	defer timer.Stop()
	select {
	case dec := <-p.reply:
		return dec, nil
	case <-ctx.Done():
		a.postRun(func() { a.removePermission(p) })
		return control.PermissionDecision{Cancelled: true}, nil
	case <-timer.C:
		a.postRun(func() {
			a.removePermission(p)
			a.ensureChat(req.SessionID, "").addNotice(
				"需要审批的操作已超时取消（" + permissionNoticeDetail(req) + "），本轮操作未执行。")
		})
		return control.PermissionDecision{Cancelled: true}, nil
	}
}

// permissionNoticeDetail 是通知/注记里的一行摘要：优先标题，其次工具名。
func permissionNoticeDetail(req control.PermissionRequest) string {
	if t := strings.TrimSpace(req.Title); t != "" {
		return t
	}
	if t := strings.TrimSpace(req.Tool); t != "" {
		return t
	}
	return "一项操作"
}

// permOption 是界面上的一个权限按钮。
type permOption struct {
	ID    string
	Label string
	Kind  string
}

// permissionOptions 归一服务端选项：空选项时退回「允许一次 / 拒绝」，
// 并按「允许一次、拒绝一次、始终允许、始终拒绝」排序：第一行放一次性决定，
// 第二行放影响后续调用的持久决定，视觉分组与风险层级一致。
func permissionOptions(req control.PermissionRequest) []permOption {
	if len(req.Options) == 0 {
		return []permOption{
			{ID: control.OptionAllowOnce, Label: "允许一次", Kind: control.OptionAllowOnce},
			{ID: control.OptionRejectOnce, Label: "拒绝", Kind: control.OptionRejectOnce},
		}
	}
	out := make([]permOption, 0, len(req.Options))
	for _, o := range req.Options {
		id := strings.TrimSpace(o.ID)
		if id == "" {
			continue
		}
		kind := strings.TrimSpace(o.Kind)
		if kind == "" {
			kind = inferPermissionKind(id)
		}
		label := strings.TrimSpace(o.Label)
		if label == "" {
			label = permissionLabel(kind)
		}
		if label == "" {
			label = id
		}
		out = append(out, permOption{ID: id, Label: label, Kind: kind})
	}
	if len(out) == 0 {
		return permissionOptions(control.PermissionRequest{})
	}
	rank := func(kind string) int {
		switch kind {
		case control.OptionAllowOnce:
			return 0
		case control.OptionRejectOnce:
			return 1
		case control.OptionAllowAlways:
			return 2
		case control.OptionRejectAlways:
			return 3
		default:
			return 4
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i].Kind) < rank(out[j].Kind) })
	return out
}

func inferPermissionKind(id string) string {
	k := strings.ToLower(id)
	allow := strings.Contains(k, "allow") || strings.Contains(k, "approve")
	if strings.Contains(k, "always") {
		if allow {
			return control.OptionAllowAlways
		}
		return control.OptionRejectAlways
	}
	if allow {
		return control.OptionAllowOnce
	}
	return control.OptionRejectOnce
}

func permissionLabel(kind string) string {
	switch kind {
	case control.OptionAllowOnce:
		return "允许一次"
	case control.OptionAllowAlways:
		return "始终允许"
	case control.OptionRejectOnce:
		return "拒绝"
	case control.OptionRejectAlways:
		return "始终拒绝"
	default:
		return ""
	}
}

func (a *app) removePermission(p *permissionPrompt) {
	cur := a.permissions.Peek()
	kept := make([]*permissionPrompt, 0, len(cur))
	for _, x := range cur {
		if x != p {
			kept = append(kept, x)
		}
	}
	a.permissions.Set(kept)
}

// resolvePermission 回传一个选项；optionID 为空按取消处理。
func (a *app) resolvePermission(p *permissionPrompt, optionID string) {
	dec := control.PermissionDecision{OptionID: optionID}
	if optionID == "" {
		dec = control.PermissionDecision{Cancelled: true}
	}
	select {
	case p.reply <- dec:
	default:
	}
	a.removePermission(p)
}

func (a *app) cancelAllPermissions() {
	cur := a.permissions.Peek()
	for _, p := range cur {
		select {
		case p.reply <- control.PermissionDecision{Cancelled: true}:
		default:
		}
	}
	a.permissions.Set(nil)
}

// ---- Agent 提问（ask.request） ----

// askOptionView 是提问的一个选项。
type askOptionView struct {
	ID          string
	Label       string
	Description string
}

// askQuestionView 是一道题及其作答状态。
type askQuestionView struct {
	ID            string
	Question      string
	Multiple      bool
	AllowFreeText bool
	Options       []askOptionView

	picked *ui.Signal[[]string]
	text   *ui.Signal[string]
}

func (q *askQuestionView) selected(optID string) bool {
	for _, id := range q.picked.Get() {
		if id == optID {
			return true
		}
	}
	return false
}

// toggle 选择/取消一个选项：单选直接替换，多选切换。
func (q *askQuestionView) toggle(optID string) {
	if !q.Multiple {
		q.picked.Set([]string{optID})
		return
	}
	cur := q.picked.Peek()
	out := make([]string, 0, len(cur)+1)
	found := false
	for _, id := range cur {
		if id == optID {
			found = true
			continue
		}
		out = append(out, id)
	}
	if !found {
		out = append(out, optID)
	}
	q.picked.Set(out)
}

func (q *askQuestionView) answered() bool {
	if len(q.picked.Get()) > 0 {
		return true
	}
	return q.AllowFreeText && strings.TrimSpace(q.text.Get()) != ""
}

// freeLabel / freePlaceholder 是自由输入框的无障碍标签与占位文案。
func (q *askQuestionView) freeLabel() string {
	if len(q.Options) == 0 {
		return "你的回答"
	}
	return "补充说明"
}

func (q *askQuestionView) freePlaceholder() string {
	if len(q.Options) == 0 {
		return "输入你的回答…"
	}
	return "可选：补充说明…"
}

// askPrompt 是一次等待用户回答的提问（可多题）。
type askPrompt struct {
	sessionID string
	questions []*askQuestionView
	reply     chan map[string]any
	deadline  time.Time
}

func (p *askPrompt) complete() bool {
	if len(p.questions) == 0 {
		return false
	}
	for _, q := range p.questions {
		if !q.answered() {
			return false
		}
	}
	return true
}

type askQuestionParam struct {
	ID            string `json:"id"`
	Question      string `json:"question"`
	AllowFreeText bool   `json:"allowFreeText"`
	Multiple      bool   `json:"multiple"`
	Options       []struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

type askParams struct {
	SessionID      string             `json:"sessionId"`
	TimeoutSeconds int                `json:"timeoutSeconds"`
	Timeout        int64              `json:"timeout"`
	Questions      []askQuestionParam `json:"questions"`
}

// askTimeout 取本次提问最长等待：优先 timeoutSeconds，其次 timeout（纳秒），默认 5 分钟、封顶 15 分钟。
func askTimeout(p askParams) time.Duration {
	d := 5 * time.Minute
	switch {
	case p.TimeoutSeconds > 0:
		d = time.Duration(p.TimeoutSeconds) * time.Second
	case p.Timeout > 0:
		d = time.Duration(p.Timeout)
	}
	if d > 15*time.Minute {
		d = 15 * time.Minute
	}
	return d
}

// askCancelled 是与桌面端一致的取消响应形状；agent 侧据此按未回答处理。
func askCancelled() map[string]any { return map[string]any{"outcome": "cancelled"} }

// handleAsk 处理 agent 的 ask.request：展示表单并等待用户提交/跳过/超时。
func (a *app) handleAsk(ctx context.Context, raw json.RawMessage) (any, error) {
	var p askParams
	if err := json.Unmarshal(raw, &p); err != nil || p.SessionID == "" || len(p.Questions) == 0 {
		return askCancelled(), nil
	}
	prompt := &askPrompt{sessionID: p.SessionID, reply: make(chan map[string]any, 1)}
	for i, q := range p.Questions {
		id := strings.TrimSpace(q.ID)
		if id == "" {
			id = fmt.Sprintf("q%d", i+1)
		}
		question := strings.TrimSpace(q.Question)
		if question == "" {
			continue
		}
		qv := &askQuestionView{
			ID:            id,
			Question:      question,
			AllowFreeText: q.AllowFreeText,
			picked:        ui.NewSignalFunc[[]string](nil, nil),
			text:          ui.NewSignal(""),
		}
		for _, o := range q.Options {
			if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.Label) == "" {
				continue
			}
			qv.Options = append(qv.Options, askOptionView{ID: o.ID, Label: o.Label, Description: o.Description})
		}
		if len(qv.Options) == 0 {
			qv.AllowFreeText = true
		}
		qv.Multiple = q.Multiple && len(qv.Options) > 0
		prompt.questions = append(prompt.questions, qv)
	}
	if len(prompt.questions) == 0 {
		return askCancelled(), nil
	}
	prompt.deadline = time.Now().Add(askTimeout(p))
	a.startClock()
	a.postRun(func() {
		list := append(a.asks.Peek(), prompt)
		a.asks.Set(list)
		a.clock.Set(time.Now().Unix())
		a.notifyPending(p.SessionID, "提问", prompt.questions[0].Question)
	})
	timer := time.NewTimer(time.Until(prompt.deadline))
	defer timer.Stop()
	select {
	case resp := <-prompt.reply:
		return resp, nil
	case <-ctx.Done():
		a.postRun(func() { a.removeAsk(prompt) })
		return askCancelled(), nil
	case <-timer.C:
		a.postRun(func() {
			a.removeAsk(prompt)
			a.ensureChat(p.SessionID, "").addNotice(
				"提问已超时取消，已选答案未提交。")
		})
		return askCancelled(), nil
	}
}

func (a *app) removeAsk(p *askPrompt) {
	cur := a.asks.Peek()
	kept := make([]*askPrompt, 0, len(cur))
	for _, x := range cur {
		if x != p {
			kept = append(kept, x)
		}
	}
	a.asks.Set(kept)
}

// submitAsk 收集所有题目的答案并回传；未答完不提交。
func (a *app) submitAsk(p *askPrompt) {
	if !p.complete() {
		return
	}
	answers := make([]map[string]any, 0, len(p.questions))
	for _, q := range p.questions {
		item := map[string]any{"id": q.ID}
		if ids := q.picked.Peek(); len(ids) > 0 {
			item["optionIds"] = ids
			item["optionId"] = ids[0]
		}
		if text := strings.TrimSpace(q.text.Peek()); text != "" {
			item["text"] = text
		}
		answers = append(answers, item)
	}
	a.finishAsk(p, map[string]any{"outcome": "answered", "answers": answers})
}

func (a *app) skipAsk(p *askPrompt) { a.finishAsk(p, askCancelled()) }

func (a *app) finishAsk(p *askPrompt, resp map[string]any) {
	select {
	case p.reply <- resp:
	default:
	}
	a.removeAsk(p)
}

func (a *app) cancelAllAsks() {
	for _, p := range a.asks.Peek() {
		select {
		case p.reply <- askCancelled():
		default:
		}
	}
	a.asks.Set(nil)
}
