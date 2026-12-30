package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo"

	"ada_chat/internal/app"
	chatplugins "ada_chat/internal/plugins"
)

// botGlyph is one icon choice; its color tints the avatar and the process
// status, so bots stay distinguishable without a color picker.
type botGlyph struct {
	key, label, color string
	svg               func() *ui.SVG
}

// 身份色口径(UED 批4 拍板):中性灰+靛蓝,不再五色相绕单一
// 强调;机器人靠图标字形区分,颜色只分靛蓝/中性两档。存量
// 饱和色在 botAccentThemes 渲染时迁移到这两档,存档不改写,
// 回退本批即恢复旧色(可回退)。
var botGlyphs = []botGlyph{
	{"bot", "机器人", "#5e6ad2", lucide.Bot}, // 默认身份色=靛蓝(设计稿 v2)
	{"sparkles", "灵感", "#62626a", lucide.Sparkles},
	{"brain", "思考", "#5e6ad2", lucide.Brain},
	{"code", "代码", "#62626a", lucide.Code},
	{"palette", "设计", "#5e6ad2", lucide.Palette},
	{"book", "知识", "#62626a", lucide.BookOpen},
	{"rocket", "上手", "#62626a", lucide.Rocket},
	{"wrench", "工具", "#62626a", lucide.Wrench},
}

// botAccentThemes 给机器人身份色一套明/暗变体,并承接存量
// 饱和色的迁移(UED 批4):旧粉/蓝/青/黄/绿/橙/紫在渲染时
// 统一落到中性灰或靛蓝档,浅色对比 ≥4:1、深色 ≥5:1(旧亮青
// 对白底仅 2.21:1)。存档里的原色值不改写——回退本批即恢复
// 旧呈现;未登记的自定义色仍原样使用(用户自选身份色保留)。
var botAccentThemes = func() map[string][2]string {
	indigo := [2]string{"#4653B8", "#9AA5FF"}  // 靛蓝档
	neutral := [2]string{"#4A4A52", "#A7ABB3"} // 中性灰档
	pairs := []struct {
		base  string
		light string
		dark  string
	}{
		{"#5e6ad2", indigo[0], indigo[1]},   // 靛蓝(默认机器人)
		{"#62626a", neutral[0], neutral[1]}, // 中性灰(新身份色)
		{"#7858f9", indigo[0], indigo[1]},   // 紫(存量)→靛蓝
		{"#eb2f96", neutral[0], neutral[1]}, // 粉(存量)→中性
		{"#1677ff", indigo[0], indigo[1]},   // 蓝(存量)→靛蓝
		{"#13c2c2", neutral[0], neutral[1]}, // 青(存量)→中性
		{"#faad14", neutral[0], neutral[1]}, // 黄(存量)→中性
		{"#52c41a", neutral[0], neutral[1]}, // 绿(存量)→中性
		{"#f88c13", neutral[0], neutral[1]}, // 橙(存量)→中性
		{"#383838", neutral[0], neutral[1]}, // 灰(存量)→中性
		// 旧明/暗变体若被存回存档,同样迁移,不漏档。
		{"#6941c6", indigo[0], indigo[1]},
		{"#c11574", neutral[0], neutral[1]},
		{"#175cd3", indigo[0], indigo[1]},
		{"#0e7090", neutral[0], neutral[1]},
		{"#b54708", neutral[0], neutral[1]},
		{"#067647", neutral[0], neutral[1]},
		{"#b93815", neutral[0], neutral[1]},
		{"#475467", neutral[0], neutral[1]},
	}
	m := make(map[string][2]string, len(pairs)*3)
	for _, p := range pairs {
		t := [2]string{p.light, p.dark}
		m[p.base], m[p.light], m[p.dark] = t, t, t
	}
	return m
}()

// botAccentColor 返回该机器人色在当前主题下的可读变体;未登记的自定义色原样使用。
func botAccentColor(tk *theme.Tokens, color string) style.Color {
	if color == "" {
		color = botGlyphs[0].color
	}
	if pair, ok := botAccentThemes[strings.ToLower(color)]; ok {
		if tk.Dark {
			return style.Hex(pair[1])
		}
		return style.Hex(pair[0])
	}
	return style.Hex(color)
}

func botGlyphSVG(key string) *ui.SVG {
	for _, g := range botGlyphs {
		if g.key == key {
			return g.svg()
		}
	}
	return lucide.Bot()
}

func botGlyphColor(key string) string {
	for _, g := range botGlyphs {
		if g.key == key {
			return g.color
		}
	}
	return botGlyphs[0].color
}

// compactPath 让侧栏的机器人行只显示最后两级目录；完整路径在提示里。
func compactPath(path string) string {
	path = strings.TrimRight(path, `/\`)
	base := filepath.Base(path)
	parent := filepath.Base(filepath.Dir(path))
	if parent == "" || parent == "." || parent == string(filepath.Separator) {
		return base
	}
	return parent + string(filepath.Separator) + base
}

const sessionIndent = 30

func (u *UI) botSessionCount(botID int) int {
	n := 0
	for _, s := range u.App.Sessions {
		if s.BotID == botID {
			n++
		}
	}
	return n
}

// toggleBotCollapsed 收起/展开一个机器人下面的全部会话。
func (u *UI) toggleBotCollapsed(botID int) {
	if u.botCollapsed == nil {
		u.botCollapsed = map[int]bool{}
	}
	u.botCollapsed[botID] = !u.botCollapsed[botID]
}

// botMenuInfo 把侧栏机器人转成插件可见的摘要(与 plugins.BotInfo 同构)。
func botMenuInfo(b *app.Bot) chatplugins.BotInfo {
	return chatplugins.BotInfo{
		ID: b.ID, Name: b.Name, State: int(b.State), Workspace: b.Workspace, Model: b.Model,
		DefaultExecMode: app.NormalizeExecMode(b.DefaultExecMode),
	}
}

// newBotSession 新开一条对话并切过去；runtime 侧会为它建独立的 agent session。
func (u *UI) newBotSession(c *hostui.Context, b *app.Bot) {
	u.closeHostPages()
	if _, err := u.App.NewBotSession(b.ID); err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "新建会话失败", Description: err.Error(), Type: hostui.ToastError,
		})
		return
	}
	u.App.StartBot(b.ID)
	hostui.ShowToast(c, hostui.ToastProps{
		Title: "已新建会话", Description: b.Name, Type: hostui.ToastSuccess,
	})
	c.Invalidate()
}

// newSideSessionMode 新开一条旁聊并切过去;不带主会话上下文。菜单不分
// 类型,模式由调用方传侧栏新建分段的当前状态,toast 明示定性结果。
func (u *UI) newSideSessionMode(c *hostui.Context, b *app.Bot, mode string) {
	u.closeHostPages()
	if _, err := u.App.NewSideSessionMode(b.ID, mode); err != nil {
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "新建旁聊失败", Description: err.Error(), Type: hostui.ToastError,
		})
		return
	}
	u.App.StartBot(b.ID)
	hostui.ShowToast(c, hostui.ToastProps{
		Title: "已新建旁聊", Description: b.Name + " · " + execModeLabel(mode) + " · 不影响主会话", Type: hostui.ToastSuccess,
	})
	c.Invalidate()
}

func (u *UI) restartBot(c *hostui.Context, b *app.Bot) {
	if b.State == app.BotStarting {
		return
	}
	if b.State == app.BotRunning {
		u.App.StopBot(b.ID)
	}
	u.App.StartBot(b.ID)
	hostui.ShowToast(c, hostui.ToastProps{
		Title: "机器人进程已重启", Description: b.Name, Type: hostui.ToastSuccess,
	})
}

func botTooltip(a *app.App, b *app.Bot, waiting []string, thinking string) string {
	state := botStateLabel(b.State)
	if a != nil {
		if home := a.BotHome(b.ID); home != "" {
			state += "\n家目录 " + home
		}
	}
	if len(waiting) > 0 {
		state += " · 等待 " + strings.Join(waiting, "、") + " 完成后唤醒"
	}
	if a != nil {
		// 总线订阅与队列是瞬时状态；只显示非零值，避免每行多一段噪音。
		if sum := a.BusSnapshot(b.ID); sum.Subscriptions > 0 || sum.Queue > 0 || sum.Dropped > 0 {
			if sum.Subscriptions > 0 {
				state += " · 总线订阅 " + strconv.Itoa(sum.Subscriptions)
			}
			if sum.Queue > 0 {
				state += " · 总线队列 " + strconv.Itoa(sum.Queue)
			}
			if sum.Dropped > 0 {
				state += " · 总线丢弃 " + strconv.Itoa(sum.Dropped)
			}
		}
	}
	if b.PID > 0 && b.State == app.BotRunning {
		state += " · pid " + strconv.Itoa(b.PID)
	}
	if b.Retries > 0 && !b.NextRetry.IsZero() {
		state += " · 自动重启第 " + strconv.Itoa(b.Retries) + " 次"
	}
	if b.Retries < 0 {
		state += " · 自动重启已暂停"
	}
	if b.Err != "" && b.State == app.BotError {
		state += " · " + b.Err
	}
	if b.Model != "" {
		state += "\n模型 " + b.Model
	}
	if thinking != "" {
		state += "\n思考 " + thinking
	}
	return b.Name + "\n" + b.Workspace + "\n" + state
}

// botStateLabel 是机器人状态的文字等价(状态点 tooltip/无障碍名
// 与机器人 tooltip 共用):状态不能只靠颜色传达。
func botStateLabel(s app.BotState) string {
	switch s {
	case app.BotStarting:
		return "启动中"
	case app.BotRunning:
		return "运行中"
	case app.BotError:
		return "启动失败"
	default:
		return "已停止"
	}
}

func botStateColor(tk *theme.Tokens, s app.BotState) style.Color {
	switch s {
	case app.BotStarting:
		return tk.Warning
	case app.BotRunning:
		return tk.Success
	case app.BotError:
		return tk.Error
	default:
		return tk.TextQuaternary
	}
}

// applyBotTemplate 把模板资料写进草稿,**不覆盖用户已经填过的名字与目录**。
func (u *UI) applyBotTemplate(t app.BotTemplate) {
	d := &u.botDraft
	// 角色模板可以一键创建：名字没填，或仍是上一张角色卡自动填的名字时，
	// 自动换成本角色在当前工作台里唯一的名字。用户自己改过名字则不碰。
	if t.Builtin && (strings.TrimSpace(d.Name) == "" || d.Name == u.botAutoName) {
		d.Name = u.App.NextBotName(t.Name)
		u.botAutoName = d.Name
	}
	d.Description = t.Description
	d.Instruction = t.Instruction
	if strings.TrimSpace(t.Soul) != "" {
		d.Soul = t.Soul
	}
	if t.Permission != "" {
		d.Permission = t.Permission
	}
	d.Model = t.Model
	d.Thinking = t.Thinking
	if t.Icon != "" {
		d.Icon = t.Icon
		d.Color = botGlyphColor(t.Icon)
	}
	if t.Color != "" {
		d.Color = t.Color
	}
	d.Template = t.Key
}

func (u *UI) openBotDialog() {
	icon := botGlyphs[0].key
	u.botEditID = 0
	u.botCollabLeaderID = 0
	u.botCollabPick = 0
	u.botTemplateKey = ""
	u.botAutoName = ""
	u.botSoulOrig = ""
	u.botSoulTruncated = false
	u.botDraft = app.Bot{
		Soul:       app.DefaultSoulTemplate(""),
		Workspace:  u.App.Workspace,
		Icon:       icon,
		Color:      botGlyphColor(icon),
		Permission: app.PermissionWorkspace,
		// 创建切换选定的模式预置进表单:创建时定性,主会话按此模式固定。
		DefaultExecMode: u.createExecMode(),
	}
	u.botErr = ""
	u.botDirErr = ""
	u.botEnvErr = ""
	u.botEnvRows = nil
	u.botTab = 0
	u.botUp = true
}

// openBotEdit 用现有机器人的资料填满同一个表单；保存走 UpdateBot。
func (u *UI) openBotEdit(b *app.Bot) {
	if b == nil {
		return
	}
	u.botEditID = b.ID
	u.botTemplateKey = ""
	u.botAutoName = ""
	soul, truncated, _ := u.App.ReadBotSoul(b.ID)
	u.botSoulOrig = soul
	u.botSoulTruncated = truncated
	u.botDraft = app.Bot{
		Soul:        soul,
		Name:        b.Name,
		Description: b.Description,
		Instruction: b.Instruction,
		Workspace:   b.Workspace,
		Permission:  app.EffectivePermission(b.Permission),
		Icon:        b.Icon,
		Model:       b.Model,
		// 分工模型与单轮预算必须回填:表单保存走 UpdateBot 全量
		// patch,漏回填等于编辑一次就静默清空分工/预算。
		PlannerModel:    b.PlannerModel,
		ExecutorModel:   b.ExecutorModel,
		TurnTokenBudget: b.TurnTokenBudget,
		Thinking:        b.Thinking,
		Color:           b.Color,
		DefaultExecMode: b.DefaultExecMode,
	}
	u.botErr = ""
	u.botEnvErr = ""
	u.botEnvRows = envRowsOf(b.Env)
	u.botDirErr = ""
	u.botTab = 0
	u.botUp = true
}

// openOrchMemberDialog 在协作页里直接新建一名成员：保存时机器人记录与
// 成员身份一次写成（见 App.CreateOrchMember）。新成员的常驻工作区默认
// 用编排基准，之后可单独改。
func (u *UI) openOrchMemberDialog(c *hostui.Context, view *orchView) {
	if view == nil {
		return
	}
	if len(view.Members) >= app.MaxOrchMembers {
		hostui.ShowToast(c, hostui.ToastProps{
			Title:       "编排名单已满",
			Description: "每份编排最多 " + strconv.Itoa(app.MaxOrchMembers) + " 个成员",
			Type:        hostui.ToastWarning,
		})
		return
	}
	u.openBotDialog()
	u.botCollabLeaderID = view.ID
	u.botDraft.Workspace = view.Workspace
	// 协作页保持打开、画在表单下面：取消就回到协作页，创建完也能直接看到新成员。
}

func (u *UI) botThinkingHint(d *app.Bot) string {
	desc := "当前跟随模型"
	if def := u.App.ModelThinking(d); def != "" {
		desc += "（" + def + "）"
	} else {
		desc += "（未配置）"
	}
	if d.Thinking != "" {
		desc = "当前使用「" + d.Thinking + "」"
	}
	return desc + "。"
}

// botPermissionOptions 与 ada_go 的 sandbox 模式同名:宿主把值注入
// ADA_BOT_PERMISSION,agent 装配前据此改沙箱模式与 fs 策略。
var botPermissionOptions = []struct {
	value, label, desc string
	icon               func() *ui.SVG
}{
	{app.PermissionReadOnly, "仅可查看", "可读文件与搜索；不能写文件，命令工具停用", lucide.Eye},
	{app.PermissionWorkspace, "工作区修改", "仅可改工作目录及 .ada_tmp，命令沿用 preset", lucide.PenLine},
	{app.PermissionFull, "完全权限", "文件、命令与网络全开；仅建议用于可信任务", lucide.ShieldAlert},
}

// permissionDesc 给出档位的一句话说明;空值按工作区修改。
func permissionDesc(value string) string {
	value = app.EffectivePermission(value)
	for _, opt := range botPermissionOptions {
		if opt.value == value {
			return opt.desc
		}
	}
	return ""
}

func (u *UI) pickWorkspaceDir() {
	if u.dirPicking {
		return
	}
	u.dirPicking = true
	pick := u.pickDir
	if pick == nil {
		pick = pickFolder
	}
	apply := func(dir string, err error) {
		u.dirPicking = false
		if err == nil && dir != "" {
			u.botDraft.Workspace = dir
			u.botDirErr = ""
		}
	}
	dispatch := u.dispatch
	if dispatch == nil {
		dir, err := pick()
		apply(dir, err)
		return
	}
	go func() {
		dir, err := pick()
		dispatch(func() { apply(dir, err) })
	}()
}

func pickFolder() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

type botEnvRow struct{ Key, Value string }

// envNameRe 与 shell 的变量名一致:字母、数字、下划线,不能以数字开头。
var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envRowsOf 把机器人保存的环境变量摊成可编辑的行(按键名排序,避免每帧跳动)。
func envRowsOf(env map[string]string) []botEnvRow {
	if len(env) == 0 {
		return nil
	}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	rows := make([]botEnvRow, 0, len(names))
	for _, name := range names {
		rows = append(rows, botEnvRow{Key: name, Value: env[name]})
	}
	return rows
}

// rowsToEnv 校验并合并编辑行:空行忽略、空值等于不设置、重名与非法名报错。
func rowsToEnv(rows []botEnvRow) (map[string]string, string) {
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		name := strings.TrimSpace(row.Key)
		value := row.Value
		if name == "" && strings.TrimSpace(value) == "" {
			continue
		}
		if !envNameRe.MatchString(name) {
			return nil, "环境变量名只能由字母、数字与下划线组成,且不能以数字开头: " + name
		}
		if _, dup := out[name]; dup {
			return nil, "环境变量名重复: " + name
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, ""
}
