package app

// plugin_contrib.go 是插件内容贡献的宿主归集处（契合改造批 3）：
// 汇报 Extra 段与桌面 preamble 插件段。分工与批 1/2 一致——状态
// 真相与呈现骨架留宿主，插件只供内容：
//
//   - 汇报段：插件在 turn-end 前经 host.report.section（UI 插件）/
//     report.section（agent 侧反向方法）提交 {pluginId,title,lines}，
//     宿主按轮归集、限长、标来源，收尾时并入 ExecReport.Extra。
//     判定字段（结论/契约核对/改动/产物/验证/未完成/风险/成本）
//     不在入参形状里，插件写不进去，防自报达成；标题撞宿主段名
//     直接拒绝，渲染恒标「· 插件 <id>」，冒充不了宿主段。
//   - preamble 段：插件先注册声明（段名/顺序带/适用模式），再预先
//     提交文本（host.preamble.set / preamble.set），宿主在 beginTurn
//     拼 preamble 时以只读 Turn 摘要取文本，拼在内置 11 段之后。
//     为什么不是轮次开始同步回调插件：UI 插件的 host.* 服务在
//     JS loop 上执行且要经 onUI 等 UI 线程，beginTurn 正在 UI 线程
//     同步回调必然死锁到超时；agent 侧反向通道只有插件→宿主，
//     没有宿主→插件调用。故注册+预提交是现有通道下唯一不静默
//     降级的形态，取文本失败/超时（provider 路径）明示成段内注记，
//     不阻断轮次、不停轮。
//
// 顺序带约束：插件段只能落在内置段全部之后（context 带在前、
// tail 带最后），插不到契约/验证等判定段之前冒充宿主说明；
// 内置 11 段顺序不变（turnPreambleSections 注册表不动）。
// 缓存口径（ada_go/docs/prompt-cache.md）：preamble 随本轮用户
// 消息以 user 角色拼在历史尾部，插件段同口径，永不进 system
// 头部；易变内容用 tail 带放最后，文本不变时逐字稳定。注入
// 确认/回滚与内置段同一条 PendingPreamble 路径；预提交文本不
// 随轮消费，发送失败下一轮仍在，不静默丢。

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// ReportSection 是插件贡献的一段汇报内容（ExecReport.Extra 的
// 一项）：PluginID 是来源（宿主按提交方核对后落盘，渲染恒标
// 来源），Title/Lines 是插件内容。旧汇报/旧 run 日志没有 Extra，
// 照常展示宿主段。
type ReportSection struct {
	PluginID string   `json:"pluginId"`
	Title    string   `json:"title"`
	Lines    []string `json:"lines"`
}

// 插件汇报段限长（rune）：入口校验，超限明示报错不截断。
const (
	PluginReportMaxSections    = 6
	PluginReportMaxPerPlugin   = 3
	PluginReportTitleMaxRunes  = 40
	PluginReportMaxLines       = 8
	PluginReportLineMaxRunes   = 200
	PluginPreambleMaxSections  = 16
	PluginPreambleMaxPerPlugin = 4
	// PluginPreambleMaxTextsPerSection 是每段预提交文本作用域
	// (sessionId 键)上限:防插件拿任意 sessionId 把 texts map
	// 撑爆;更新/撤回已有作用域不受限。
	PluginPreambleMaxTextsPerSection = 32
	PluginPreambleNameMaxRunes       = 32
	PluginPreambleTextMaxRunes       = 2000
	pluginPreambleProviderLimit      = 300 * time.Millisecond
)

// reservedReportTitles 是宿主汇报段名：插件标题撞名拒绝，防借
// 段名冒充判定段（渲染标来源是第二道）。
var reservedReportTitles = map[string]bool{
	"结论": true, "契约核对": true, "改动": true, "产物": true,
	"验证": true, "未完成": true, "风险": true, "成本": true,
	"模型用量": true, "汇报": true,
}

// PluginReportInput 是插件汇报段入参。SessionID/Turn 由宿主调用
// 方填归属（UI 侧当前会话、agent 侧会话绑定），插件作者面不
// 暴露；Turn 为 0 表示该会话当前生成中的机器人轮次。形状里
// 只有内容字段，判定字段无处可写。
type PluginReportInput struct {
	PluginID  string
	Title     string
	Lines     []string
	SessionID int
	Turn      int
}

// PluginReportResult 是提交结果：Sections 是本轮已归集段数。
type PluginReportResult struct {
	Recorded bool `json:"recorded"`
	Sections int  `json:"sections"`
	Turn     int  `json:"turn"`
}

// RecordPluginReportSection 校验并按轮归集一段插件汇报内容。
// 同一插件同标题重交是更新（替换旧段，不叠加）；无生成中的
// 机器人轮次（turn-end 后/AGENT 轮）明示报错，不静默丢弃。
func (a *App) RecordPluginReportSection(in PluginReportInput) (PluginReportResult, error) {
	pluginID := strings.TrimSpace(in.PluginID)
	if !validPluginInboxID(pluginID) {
		return PluginReportResult{}, fmt.Errorf("report.section: pluginId %q 非法（kebab-case 插件 id）", in.PluginID)
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return PluginReportResult{}, fmt.Errorf("report.section: title 不能为空")
	}
	if n := len([]rune(title)); n > PluginReportTitleMaxRunes {
		return PluginReportResult{}, fmt.Errorf("report.section: title %d 字超过上限 %d", n, PluginReportTitleMaxRunes)
	}
	if reservedReportTitles[title] {
		return PluginReportResult{}, fmt.Errorf("report.section: title %q 是宿主汇报段名，插件段不能冒充判定段，换一个标题（渲染会标来源插件）", title)
	}
	var lines []string
	for _, line := range in.Lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if n := len([]rune(line)); n > PluginReportLineMaxRunes {
			return PluginReportResult{}, fmt.Errorf("report.section: 每行 %d 字超过上限 %d", n, PluginReportLineMaxRunes)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return PluginReportResult{}, fmt.Errorf("report.section: lines 不能为空（空段不展示，也不要提交）")
	}
	if len(lines) > PluginReportMaxLines {
		return PluginReportResult{}, fmt.Errorf("report.section: lines %d 行超过上限 %d", len(lines), PluginReportMaxLines)
	}
	s := a.SessionByID(in.SessionID)
	if s == nil {
		return PluginReportResult{}, fmt.Errorf("report.section: 会话 %d 不存在（当前没有可用会话），汇报段未记录", in.SessionID)
	}
	var turn *Message
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m == nil || !m.Streaming {
			continue
		}
		if in.Turn != 0 && m.ID != in.Turn {
			continue
		}
		turn = m
		break
	}
	if turn == nil {
		return PluginReportResult{}, fmt.Errorf("report.section: 当前没有生成中的轮次（turn-end 后不能再补汇报段），汇报段未记录")
	}
	if NormalizeExecMode(turn.ExecMode) != ExecModeRobot {
		return PluginReportResult{}, fmt.Errorf("report.section: 本轮是 AGENT 模式，不生成汇报，汇报段未记录")
	}
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	if a.pendingReport == nil {
		a.pendingReport = map[reportTurnKey][]ReportSection{}
	}
	key := reportTurnKey{sessionID: s.ID, turn: turn.ID}
	sections := a.pendingReport[key]
	perPlugin := 0
	for i, sec := range sections {
		if sec.PluginID != pluginID {
			continue
		}
		if sec.Title == title {
			sections[i].Lines = lines
			a.pendingReport[key] = sections
			return PluginReportResult{Recorded: true, Sections: len(sections), Turn: turn.ID}, nil
		}
		perPlugin++
	}
	if perPlugin >= PluginReportMaxPerPlugin {
		return PluginReportResult{}, fmt.Errorf("report.section: 插件 %s 本轮已提交 %d 段，超过每插件上限 %d", pluginID, perPlugin, PluginReportMaxPerPlugin)
	}
	if len(sections) >= PluginReportMaxSections {
		return PluginReportResult{}, fmt.Errorf("report.section: 本轮汇报段已达上限 %d 段，未记录", PluginReportMaxSections)
	}
	sections = append(sections, ReportSection{PluginID: pluginID, Title: title, Lines: lines})
	a.pendingReport[key] = sections
	return PluginReportResult{Recorded: true, Sections: len(sections), Turn: turn.ID}, nil
}

// takePendingReportSections 取走一轮归集的插件汇报段（收尾并入
// ExecReport.Extra 时调用）；无归集返回 nil。进程崩溃后对账
// 重建汇报时内存归集已丢，Extra 为空——宿主段照常，不伪造。
func (a *App) takePendingReportSections(sessionID, turn int) []ReportSection {
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	key := reportTurnKey{sessionID: sessionID, turn: turn}
	sections := a.pendingReport[key]
	delete(a.pendingReport, key)
	if len(sections) == 0 {
		return nil
	}
	out := make([]ReportSection, len(sections))
	for i, sec := range sections {
		out[i] = ReportSection{PluginID: sec.PluginID, Title: sec.Title,
			Lines: append([]string(nil), sec.Lines...)}
	}
	return out
}

type reportTurnKey struct {
	sessionID int
	turn      int
}

// —— preamble 插件段 ——

// 顺序带：context 在内置段之后、tail 最后（最易变放尾部，
// 缓存口径见文件头）。没有更靠前的带，插件段插不到契约/
// 验证等判定段之前。
const (
	PreambleBandContext = "context"
	PreambleBandTail    = "tail"
)

// 适用模式：robot/agent/both。
const (
	PreambleModesBoth = "both"
)

// PluginPreambleDecl 是插件 preamble 段的注册声明：段名（插件
// 内唯一）、顺序带、适用模式、同带排序。声明本身不带文本，
// 文本经 SetPluginPreambleText 预提交。
type PluginPreambleDecl struct {
	PluginID string `json:"pluginId"`
	Name     string `json:"name"`
	Band     string `json:"band"`
	Modes    string `json:"modes"`
	Order    int    `json:"order,omitempty"`
}

// TurnSummary 是宿主取插件 preamble 文本时给的只读轮次摘要：
// 批 1 模式投影（execMode/kind/brief）+ 会话/机器人/轮次 id 与
// 本轮用户原话限长。只读：改它不回写宿主。
type TurnSummary struct {
	SessionID int        `json:"sessionId"`
	BotID     int        `json:"botId"`
	Turn      int        `json:"turn"`
	ExecMode  string     `json:"execMode"`
	Kind      string     `json:"kind"`
	Brief     *BriefInfo `json:"brief,omitempty"`
	Text      string     `json:"text,omitempty"`
}

// preambleProvider 是取文本的内部路径：预提交文本是默认实现；
// 宿主内部/测试可登记同步 provider，失败/超时/panic 都折成
// 段内明示注记，不阻断轮次。第三方插件不走这条（通道理由
// 见文件头），走注册+预提交。
type preambleProvider func(sum TurnSummary) (string, error)

// preambleText 是一份预提交文本:botID 是提交归属(0=桌面 UI
// 来源,>0=该机器人 agent 进程),回收时按归属摘,不误删另一
// 来源给同一会话的文本。
type preambleText struct {
	text  string
	botID int
}

type pluginPreambleEntry struct {
	decl     PluginPreambleDecl
	provider preambleProvider
	// texts 是预提交文本：key 为 sessionID，0=全部会话。
	texts map[int]preambleText
	// 登记来源:ui=桌面 UI 插件注册,agentBots=经反向方法注册
	// 的机器人集合(同工作区多机器人共享进程时可多个)。来源
	// 全部回收(卸载/进程退出/配置停用)才删段,不残留注入;
	// 单一来源回收不误杀另一来源的登记。
	ui        bool
	agentBots map[int]bool
}

func preambleKey(pluginID, name string) string { return pluginID + "/" + name }

// RegisterPluginPreambleSection 登记一段桌面 UI 插件的 preamble
// 声明。同插件同段名重注册是更新声明（已预提交文本保留）；
// 非法段名/顺序带/模式明示报错。注册只在内存：插件每次装载
// 时重新注册，卸载/停用回收（RemoveUIPreambleContributions /
// RemovePluginContributions），不残留注入。
func (a *App) RegisterPluginPreambleSection(decl PluginPreambleDecl) error {
	return a.registerPluginPreamble(decl, nil, 0)
}

// RegisterPluginPreambleSectionForBot 登记一段 agent 侧插件的
// preamble 声明，归属 botID 的机器人进程：进程退出/机器人移除/
// 该机器人停用此插件时按归属回收（RemoveAgentPreambleForBot /
// RemoveBotPluginPreamble），不靠插件自觉注销。
func (a *App) RegisterPluginPreambleSectionForBot(decl PluginPreambleDecl, botID int) error {
	if botID <= 0 {
		return fmt.Errorf("preamble.register: agent 侧注册需要归属机器人（botID=%d）", botID)
	}
	return a.registerPluginPreamble(decl, nil, botID)
}

// registerPluginPreamble 是注册实现:botID=0 为桌面来源,>0 为
// agent 来源并记归属。provider 路径(宿主内部/测试)按桌面来源。
func (a *App) registerPluginPreamble(decl PluginPreambleDecl, provider preambleProvider, ownerBot int) error {
	decl.PluginID = strings.TrimSpace(decl.PluginID)
	decl.Name = strings.TrimSpace(decl.Name)
	decl.Band = strings.TrimSpace(decl.Band)
	decl.Modes = strings.TrimSpace(decl.Modes)
	if !validPluginInboxID(decl.PluginID) {
		return fmt.Errorf("preamble.register: pluginId %q 非法（kebab-case 插件 id）", decl.PluginID)
	}
	if !validPluginInboxID(decl.Name) || len([]rune(decl.Name)) > PluginPreambleNameMaxRunes {
		return fmt.Errorf("preamble.register: name %q 非法（kebab-case、≤%d 字）", decl.Name, PluginPreambleNameMaxRunes)
	}
	if decl.Band != PreambleBandContext && decl.Band != PreambleBandTail {
		return fmt.Errorf("preamble.register: band %q 非法（只许 context/tail：插件段只能落在内置契约/判定段之后，不能插到它们之前）", decl.Band)
	}
	if decl.Modes != ExecModeRobot && decl.Modes != ExecModeAgent && decl.Modes != PreambleModesBoth {
		return fmt.Errorf("preamble.register: modes %q 非法（robot/agent/both）", decl.Modes)
	}
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	if a.preambleSections == nil {
		a.preambleSections = map[string]*pluginPreambleEntry{}
	}
	key := preambleKey(decl.PluginID, decl.Name)
	if entry, ok := a.preambleSections[key]; ok {
		entry.decl = decl
		if provider != nil {
			entry.provider = provider
		}
		entry.addSource(ownerBot)
		return nil
	}
	perPlugin := 0
	for _, entry := range a.preambleSections {
		if entry.decl.PluginID == decl.PluginID {
			perPlugin++
		}
	}
	if perPlugin >= PluginPreambleMaxPerPlugin {
		return fmt.Errorf("preamble.register: 插件 %s 已注册 %d 段，超过每插件上限 %d", decl.PluginID, perPlugin, PluginPreambleMaxPerPlugin)
	}
	if len(a.preambleSections) >= PluginPreambleMaxSections {
		return fmt.Errorf("preamble.register: 插件 preamble 段已达上限 %d，未注册", PluginPreambleMaxSections)
	}
	entry := &pluginPreambleEntry{decl: decl, provider: provider, texts: map[int]preambleText{}}
	entry.addSource(ownerBot)
	a.preambleSections[key] = entry
	return nil
}

// addSource 记一个登记来源(botID=0 桌面,>0 agent 机器人)。
func (e *pluginPreambleEntry) addSource(botID int) {
	if botID <= 0 {
		e.ui = true
		return
	}
	if e.agentBots == nil {
		e.agentBots = map[int]bool{}
	}
	e.agentBots[botID] = true
}

// hasSource 报告登记是否还有任一来源活着。
func (e *pluginPreambleEntry) hasSource() bool {
	return e.ui || len(e.agentBots) > 0
}

// SetPluginPreambleText 预提交一段已注册 preamble 段的文本
// （桌面来源）。sessionID=0 表示全部会话，>0 只对该会话（会话
// 专属优先于全局），会话必须存在；text 为空是撤回该作用域的
// 文本。未注册先提交明示报错（声明先行，防未声明贡献）；
// 超限/作用域数超上限报错不截断。
func (a *App) SetPluginPreambleText(pluginID, name string, sessionID int, text string) error {
	return a.setPluginPreambleText(pluginID, name, sessionID, 0, text)
}

// SetPluginPreambleTextForBot 预提交 agent 侧段文本:只许作用于
// botID 名下存在的会话(sessionID 必须 >0 且归属该机器人),
// 不能给别的机器人/会话塞注入,也不能写全局段串到全部机器人。
func (a *App) SetPluginPreambleTextForBot(pluginID, name string, sessionID, botID int, text string) error {
	if botID <= 0 || sessionID <= 0 {
		return fmt.Errorf("preamble.set: agent 侧提交需要归属机器人与绑定会话（botID=%d sessionId=%d）", botID, sessionID)
	}
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("preamble.set: 会话 %d 不存在，文本未提交", sessionID)
	}
	if s.BotID != botID {
		return fmt.Errorf("preamble.set: 会话 %d 归属机器人 %d，与提交方机器人 %d 不一致，文本未提交", sessionID, s.BotID, botID)
	}
	return a.setPluginPreambleText(pluginID, name, sessionID, botID, text)
}

func (a *App) setPluginPreambleText(pluginID, name string, sessionID, ownerBot int, text string) error {
	pluginID = strings.TrimSpace(pluginID)
	name = strings.TrimSpace(name)
	text = strings.TrimSpace(text)
	if sessionID < 0 {
		return fmt.Errorf("preamble.set: sessionId %d 非法（0=全部会话，>0=指定会话）", sessionID)
	}
	if sessionID > 0 && a.SessionByID(sessionID) == nil {
		return fmt.Errorf("preamble.set: 会话 %d 不存在，文本未提交", sessionID)
	}
	if n := len([]rune(text)); n > PluginPreambleTextMaxRunes {
		return fmt.Errorf("preamble.set: text %d 字超过上限 %d", n, PluginPreambleTextMaxRunes)
	}
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	entry, ok := a.preambleSections[preambleKey(pluginID, name)]
	if !ok {
		return fmt.Errorf("preamble.set: 插件 %s 的段 %q 未注册，先 preamble.register 声明段名/顺序带/适用模式", pluginID, name)
	}
	if entry.texts == nil {
		entry.texts = map[int]preambleText{}
	}
	if text == "" {
		delete(entry.texts, sessionID)
		return nil
	}
	if _, exists := entry.texts[sessionID]; !exists &&
		len(entry.texts) >= PluginPreambleMaxTextsPerSection {
		return fmt.Errorf("preamble.set: 段 %q 已有 %d 个文本作用域，超过上限 %d（先撤回不用的 sessionId）",
			name, len(entry.texts), PluginPreambleMaxTextsPerSection)
	}
	entry.texts[sessionID] = preambleText{text: text, botID: ownerBot}
	return nil
}

// RemovePluginContributions 回收一个插件的全部贡献登记（桌面+
// agent 来源一并;全局停用时调用）。已归集未收尾的汇报段保留
// 到本轮收尾——内容已提交，不因停用中途消失。
func (a *App) RemovePluginContributions(pluginID string) {
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	for key, entry := range a.preambleSections {
		if entry.decl.PluginID == pluginID {
			delete(a.preambleSections, key)
		}
	}
}

// RemoveUIPreambleContributions 回收一个插件的桌面来源登记
// (UI 插件卸载时由插件宿主调用):摘桌面来源与桌面提交的文本;
// 同 id 还有 agent 来源活着时段保留,不误杀机器人进程的登记。
func (a *App) RemoveUIPreambleContributions(pluginID string) {
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	for key, entry := range a.preambleSections {
		if entry.decl.PluginID != pluginID {
			continue
		}
		entry.ui = false
		for sid, t := range entry.texts {
			if t.botID == 0 {
				delete(entry.texts, sid)
			}
		}
		if !entry.hasSource() {
			delete(a.preambleSections, key)
		}
	}
}

// RemoveAgentPreambleForBot 回收某机器人 agent 进程的全部段
// 登记(进程退出/停止/机器人移除时调用):摘该机器人来源与它
// 提交的文本;还有桌面/别的机器人来源时段保留。
func (a *App) RemoveAgentPreambleForBot(botID int) {
	a.removeAgentPreamble(botID, "")
}

// RemoveBotPluginPreamble 回收某机器人名下单个插件的 agent
// 登记(该机器人停用此插件/配置移除时调用)。
func (a *App) RemoveBotPluginPreamble(botID int, pluginID string) {
	a.removeAgentPreamble(botID, pluginID)
}

func (a *App) removeAgentPreamble(botID int, pluginID string) {
	if botID <= 0 {
		return
	}
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	for key, entry := range a.preambleSections {
		if pluginID != "" && entry.decl.PluginID != pluginID {
			continue
		}
		if !entry.agentBots[botID] {
			continue
		}
		delete(entry.agentBots, botID)
		for sid, t := range entry.texts {
			if t.botID == botID {
				delete(entry.texts, sid)
			}
		}
		if !entry.hasSource() {
			delete(a.preambleSections, key)
		}
	}
}

// pluginPreambleText 拼本轮插件 preamble 段（内置段之后调用）：
// 按模式过滤、顺序带 context→tail、同带 order/插件/段名排序；
// 每段带来源头。无文本的段不注入（预提交为空即撤回，不是
// 失败）；provider 失败/超时折成明示注记段，不阻断轮次。
func (a *App) pluginPreambleText(sum TurnSummary) string {
	a.contribMu.Lock()
	var entries []*pluginPreambleEntry
	for _, entry := range a.preambleSections {
		if entry.decl.Modes != PreambleModesBoth && entry.decl.Modes != sum.ExecMode {
			continue
		}
		cp := *entry
		cp.texts = map[int]preambleText{}
		for k, v := range entry.texts {
			cp.texts[k] = v
		}
		entries = append(entries, &cp)
	}
	a.contribMu.Unlock()
	if len(entries) == 0 {
		return ""
	}
	bandRank := func(band string) int {
		if band == PreambleBandTail {
			return 1
		}
		return 0
	}
	sort.Slice(entries, func(i, j int) bool {
		x, y := entries[i].decl, entries[j].decl
		if bandRank(x.Band) != bandRank(y.Band) {
			return bandRank(x.Band) < bandRank(y.Band)
		}
		if x.Order != y.Order {
			return x.Order < y.Order
		}
		if x.PluginID != y.PluginID {
			return x.PluginID < y.PluginID
		}
		return x.Name < y.Name
	})
	var parts []string
	for _, entry := range entries {
		text, err := a.preambleEntryText(entry, sum)
		header := fmt.Sprintf("【插件上下文 · %s（插件 %s）】", entry.decl.Name, entry.decl.PluginID)
		switch {
		case err != nil:
			parts = append(parts, header+"\n（本轮获取失败，未注入该段内容："+err.Error()+"）")
		case strings.TrimSpace(text) != "":
			parts = append(parts, header+"\n"+strings.TrimSpace(text))
		}
	}
	return strings.Join(parts, "\n\n")
}

// preambleEntryText 取一段文本：provider 优先（带超时与 panic
// 兜底），否则预提交文本（会话专属优先于全局）。
func (a *App) preambleEntryText(entry *pluginPreambleEntry, sum TurnSummary) (string, error) {
	if entry.provider == nil {
		if t, ok := entry.texts[sum.SessionID]; ok {
			return t.text, nil
		}
		return entry.texts[0].text, nil
	}
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- result{err: fmt.Errorf("插件段 panic: %v", r)}
			}
		}()
		text, err := entry.provider(sum)
		done <- result{text: text, err: err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-time.After(pluginPreambleProviderLimit):
		return "", fmt.Errorf("获取超时（>%s）", pluginPreambleProviderLimit)
	}
}
