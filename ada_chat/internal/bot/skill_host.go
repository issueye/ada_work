package bot

// agent 侧 host.skill.* 的实现:回顾把「可复用的做法」落成机器人私有技能。
//
// 身份只认会话绑定(agent sessionId → 机器人);技能只能写进自己的私有技能目录,
// 不碰编排共享技能、不改用户已有技能(CreateSkill 已保证不覆盖)。
// 返回值不回传宿主绝对路径,只给 id 与写入/已存在计数。

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

var skillTouchIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// skillWriteParams 是 skill.write 的参数。
type skillWriteParams struct {
	SessionID   string `json:"sessionId"`
	Name        string `json:"name"`
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	Body        string `json:"body"`
}

// skillTouchParams 是 skill.touch 的参数;id 可带 "bot/" 前缀。
type skillTouchParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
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
			Origin: app.SkillOriginRetrospect, Scope: app.SkillScopeBot, BotID: botID,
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

// rpcSkillTouch 记录一次真实使用(skill_show 成功返回正文后调用)。
// 只更新已有来源边车;没有边车的用户/旧技能不凭空造来源。
func (s *Supervisor) rpcSkillTouch(r *instance, params json.RawMessage) (any, error) {
	var in skillTouchParams
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("参数非法: %w", err)
	}
	botID, err := s.bindingBot(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	id := strings.TrimPrefix(strings.TrimSpace(in.ID), "bot/")
	if !skillTouchIDPattern.MatchString(id) {
		return nil, fmt.Errorf("技能 id 非法: %q", in.ID)
	}
	var usage int
	var found bool
	if !s.app.OnUI(func() {
		dir := filepath.Join(s.app.BotSkillDir(botID), id)
		meta, ok, _ := app.ReadSkillMeta(dir)
		if !ok {
			return
		}
		meta.UsageCount++
		meta.LastUsedAt = time.Now()
		if err := app.WriteSkillMeta(dir, meta); err != nil {
			return
		}
		usage, found = meta.UsageCount, true
	}) {
		return nil, fmt.Errorf("界面线程未响应")
	}
	if !found {
		return map[string]any{"ok": false}, nil
	}
	return map[string]any{"ok": true, "usageCount": usage}, nil
}

// rpcSkillList 处理 skill.list:只读列当前机器人可见技能的
// id/名称/描述,供回顾判定前注入已有清单(同主题不重复生成)。
// 不回正文与宿主路径;上限 100 条,超出截断并明示总数。
func (s *Supervisor) rpcSkillList(r *instance, params json.RawMessage) (any, error) {
	var in struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, fmt.Errorf("参数非法: %w", err)
	}
	botID, err := s.bindingBot(r, in.SessionID)
	if err != nil {
		return nil, err
	}
	type skillBrief struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Scope       string `json:"scope,omitempty"`
	}
	var out []skillBrief
	total := 0
	if !s.app.OnUI(func() {
		bot := s.app.BotByID(botID)
		if bot == nil {
			return
		}
		skills := s.app.SkillsForBot(bot)
		total = len(skills)
		for _, sk := range skills {
			if len(out) >= 100 {
				break
			}
			out = append(out, skillBrief{ID: sk.ID, Name: sk.Name,
				Description: sk.Description, Scope: sk.Scope})
		}
	}) {
		return nil, fmt.Errorf("界面线程未响应")
	}
	if out == nil {
		out = []skillBrief{}
	}
	return map[string]any{"skills": out, "total": total}, nil
}

// handleSkill 注册技能扩展方法。
func (s *Supervisor) handleSkill(r *instance, reg helloRegistrar) {
	reg.Handle(control.MethodSkillWrite, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcSkillWrite(r, params)
	})
	reg.Handle(control.MethodSkillTouch, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcSkillTouch(r, params)
	})
	reg.Handle(control.MethodSkillList, func(_ context.Context, params json.RawMessage) (any, error) {
		return s.rpcSkillList(r, params)
	})
}
