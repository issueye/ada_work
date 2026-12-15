package app

// 机器人模板:把一份可复用的机器人资料(提示词/权限/模型/图标)存成一个 key,
// 创建机器人时按 key 取用。模板不含本机路径、env、id —— 那些属于具体实例。
//
// 与 .adabot 包的关系:包是**跨机器导出**(带记忆与技能文件),模板是**本机复用**
// (只存资料,落在 config.json)。两者字段形状一致(BotBundleInfo),但用途不同:
// 模板是「快速新建同款机器人」,包是「把机器人搬走」。

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// BotTemplate 是一份机器人资料模板。
type BotTemplate struct {
	// Key 是模板的稳定标识,模型在 bot_add 里用它;小写字母/数字/连字符。
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	Permission  string `json:"permission,omitempty"`
	Model       string `json:"model,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Color       string `json:"color,omitempty"`
	// Skills 是模板配套的技能 id；创建机器人时写进它的私有技能目录。
	// 用户从现有机器人存下来的模板暂时不带技能（技能属于那个机器人的家目录）。
	Skills []string `json:"skills,omitempty"`
	// Builtin 表示这是随应用提供的角色模板，不可删除、也不保存在配置里。
	Builtin bool `json:"builtin,omitempty"`
	// From 记下它是从哪个机器人存下来的(只作说明,不参与创建)。
	From      string    `json:"from,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// BotTemplates 返回内置角色模板和用户保存的模板(按 key 排序,便于展示与稳定输出)。
func (a *App) BotTemplates() []BotTemplate {
	out := make([]BotTemplate, 0, len(builtinBotTemplates)+len(a.Prefs.BotTemplates))
	seen := make(map[string]bool, len(builtinBotTemplates))
	for _, t := range builtinBotTemplates {
		out = append(out, cloneBotTemplate(t))
		seen[strings.ToLower(t.Key)] = true
	}
	for _, t := range a.Prefs.BotTemplates {
		if seen[strings.ToLower(t.Key)] {
			continue // 内置 key 保留；旧配置里撞名的自定义模板不再露出
		}
		out = append(out, cloneBotTemplate(t))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// BotTemplateByKey 按 key 找模板(大小写不敏感,忽略首尾空白)。
func (a *App) BotTemplateByKey(key string) *BotTemplate {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	// 内置 key 保留给角色模板；用户存模板时也会避开它们。
	for _, t := range builtinBotTemplates {
		if strings.EqualFold(t.Key, key) {
			out := cloneBotTemplate(t)
			return &out
		}
	}
	for i := range a.Prefs.BotTemplates {
		if strings.EqualFold(a.Prefs.BotTemplates[i].Key, key) {
			out := cloneBotTemplate(a.Prefs.BotTemplates[i])
			return &out
		}
	}
	return nil
}

// cloneBotTemplate 防止调用方改到内置模板或 Prefs 里的共享切片。
func cloneBotTemplate(t BotTemplate) BotTemplate {
	t.Skills = append([]string(nil), t.Skills...)
	return t
}

// CreateBotTemplateFromBot 把一个现有机器人的资料存成模板。
//
// key 留空时由机器人名字生成;名字是纯中文(生成不出 ASCII)时退回 bot-<id>:
// 模板 key 是给模型在 bot_add 里用的机器标识,不像技能目录名那样要人读,
// 所以这里给一个稳定兜底比逼用户手填更合适。重名时自动补 -2/-3,不覆盖已有模板。
func (a *App) CreateBotTemplateFromBot(botID int, key, name string) (BotTemplate, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return BotTemplate{}, fmt.Errorf("机器人不存在")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		key = slugifySkillID(bot.Name)
		if key == "" {
			// 纯中文名字:用 id 兜底。加前缀避免与用户手写的 key 撞车。
			key = fmt.Sprintf("bot-%d", bot.ID)
		}
	}
	if !skillIDPattern.MatchString(key) {
		return BotTemplate{}, fmt.Errorf("模板 key 必须是小写字母/数字/连字符: %q", key)
	}
	unique := key
	for i := 2; a.BotTemplateByKey(unique) != nil; i++ {
		unique = fmt.Sprintf("%s-%d", key, i)
	}
	info := BundleInfoOf(bot)
	t := BotTemplate{
		Key:         unique,
		Name:        info.Name,
		Description: info.Description,
		Instruction: info.Instruction,
		Permission:  info.Permission,
		Model:       info.Model,
		Thinking:    info.Thinking,
		Icon:        info.Icon,
		Color:       info.Color,
		From:        bot.Name,
		CreatedAt:   a.now(),
	}
	if n := strings.TrimSpace(name); n != "" {
		t.Name = n
	}
	a.apply(func() {
		a.Prefs.BotTemplates = append(a.Prefs.BotTemplates, t)
	})
	if err := a.SavePrefs(); err != nil {
		return t, err
	}
	return t, nil
}

// DeleteBotTemplate 删掉一个模板。
func (a *App) DeleteBotTemplate(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("模板 key 不能为空")
	}
	for _, t := range builtinBotTemplates {
		if strings.EqualFold(t.Key, key) {
			return fmt.Errorf("内置角色模板 %q 不能删除", t.Name)
		}
	}
	found := false
	a.apply(func() {
		kept := make([]BotTemplate, 0, len(a.Prefs.BotTemplates))
		for _, t := range a.Prefs.BotTemplates {
			if strings.EqualFold(t.Key, key) {
				found = true
				continue
			}
			kept = append(kept, t)
		}
		a.Prefs.BotTemplates = kept
	})
	if !found {
		return fmt.Errorf("模板 %q 不存在", key)
	}
	return a.SavePrefs()
}

// applyTemplate 把模板填进一份机器人资料;**已有值优先**(调用方显式给的字段
// 不能被模板悄悄覆盖)。返回实际用到的模板。
func (a *App) applyTemplate(b Bot, key string) (Bot, *BotTemplate, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return b, nil, nil
	}
	t := a.BotTemplateByKey(key)
	if t == nil {
		known := make([]string, 0, len(a.Prefs.BotTemplates))
		for _, v := range a.BotTemplates() {
			known = append(known, v.Key)
		}
		hint := "当前没有机器人模板"
		if len(known) > 0 {
			hint = "可用模板: " + strings.Join(known, ", ")
		}
		return b, nil, fmt.Errorf("机器人模板 %q 不存在(%s)", key, hint)
	}
	if strings.TrimSpace(b.Name) == "" {
		b.Name = t.Name
	}
	if strings.TrimSpace(b.Description) == "" {
		b.Description = t.Description
	}
	if strings.TrimSpace(b.Instruction) == "" {
		b.Instruction = t.Instruction
	}
	if strings.TrimSpace(b.Permission) == "" {
		b.Permission = t.Permission
	}
	if strings.TrimSpace(b.Model) == "" {
		b.Model = t.Model
	}
	if strings.TrimSpace(b.Thinking) == "" {
		b.Thinking = t.Thinking
	}
	if strings.TrimSpace(b.Icon) == "" {
		b.Icon = t.Icon
	}
	if strings.TrimSpace(b.Color) == "" {
		b.Color = t.Color
	}
	b.Template = t.Key
	return b, t, nil
}
