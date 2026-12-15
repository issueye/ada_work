package bot

// agent 侧 host.skill.* 的实现:回顾把「可复用的做法」落成机器人私有技能。
//
// 身份只认会话绑定(agent sessionId → 机器人);技能只能写进自己的私有技能目录,
// 不碰项目组共享技能、不改用户已有技能(CreateSkill 已保证不覆盖)。
// 返回值不回传宿主绝对路径,只给 id 与写入/已存在计数。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"ada_chat/internal/app"
)

// skillWriteParams 是 skill.write 的参数。
type skillWriteParams struct {
	SessionID   string `json:"sessionId"`
	Name        string `json:"name"`
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	Body        string `json:"body"`
}

// 单条技能的上限:回顾生成的是「一段可复用做法」,不是一本手册。
const (
	maxSkillNameRunes = 60
	maxSkillDescRunes = 160
	maxSkillBodyRunes = 5000
	minSkillBodyRunes = 120
)

// rpcSkillWrite 处理 skill.write:只能写自己的机器人私有技能目录。
func (s *Supervisor) rpcSkillWrite(r *instance, params json.RawMessage) (any, error) {
	var in skillWriteParams
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("参数非法: %w", err)
	}
	botID, err := s.bindingBot(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	desc := strings.TrimSpace(in.Description)
	body := strings.TrimSpace(in.Body)
	if name == "" {
		return nil, fmt.Errorf("技能名称不能为空")
	}
	if utf8.RuneCountInString(name) > maxSkillNameRunes {
		return nil, fmt.Errorf("技能名称不能超过 %d 字", maxSkillNameRunes)
	}
	if desc == "" {
		return nil, fmt.Errorf("技能描述不能为空")
	}
	if utf8.RuneCountInString(desc) > maxSkillDescRunes {
		return nil, fmt.Errorf("技能描述不能超过 %d 字", maxSkillDescRunes)
	}
	if n := utf8.RuneCountInString(body); n < minSkillBodyRunes || n > maxSkillBodyRunes {
		return nil, fmt.Errorf("技能正文需在 %d-%d 字之间", minSkillBodyRunes, maxSkillBodyRunes)
	}
	var res app.SkillCreateResult
	var opErr error
	if !s.app.OnUI(func() {
		res, opErr = s.app.CreateSkill(app.SkillCreateInput{
			Name: name, ID: strings.TrimSpace(in.ID), Description: desc, Body: body,
			Scope: app.SkillScopeBot, BotID: botID,
		})
	}) {
		return nil, fmt.Errorf("界面线程未响应")
	}
	// 已存在不是失败:回顾不该因为「这条技能已经有了」而被记成写入失败。
	if len(res.Existing) > 0 && len(res.Written) == 0 && opErr != nil {
		return map[string]any{"id": res.ID, "written": 0, "existing": len(res.Existing)}, nil
	}
	if opErr != nil {
		return nil, opErr
	}
	return map[string]any{"id": res.ID, "written": len(res.Written), "existing": len(res.Existing)}, nil
}

// handleSkill 注册技能扩展方法。
func (s *Supervisor) handleSkill(r *instance) {
	r.rpc.Handle("skill.write", func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcSkillWrite(r, params)
	})
}
