package main

import (
	"strconv"
	"strings"

	"ada_mobile/internal/ada"
)

// 客户端目录是本机保存的 agent 连接配置：一个客户端对应一条 ada agent 连接
// （局域网地址或中继房间），项目组只是把客户端归类展示，不改动电脑端配置。

const (
	defaultBotID   = "default"
	defaultBotName = "本机 Agent"
)

// botProfile 是 mobile.json 里的一个客户端连接配置。
type botProfile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Mode      string `json:"mode,omitempty"` // lan（默认）/ relay
	Addr      string `json:"addr,omitempty"`
	RelayAddr string `json:"relayAddr,omitempty"`
	Room      string `json:"room,omitempty"`
	Token     string `json:"token,omitempty"`
	Group     string `json:"group,omitempty"` // 所属项目组；空表示未分组
}

// dirRow 是抽屉列表的一行：分组小标题、项目组标题或客户端行。
type dirRow struct {
	Key   string
	Kind  string // section / group / bot
	Title string
	Group string
	BotID string
}

const (
	dirKindSection = "section"
	dirKindGroup   = "group"
	dirKindBot     = "bot"
)

func defaultBotProfile() botProfile {
	return botProfile{ID: defaultBotID, Name: defaultBotName, Mode: modeNameLAN, Addr: ada.DefaultAddr}
}

func profileModeName(raw string) string {
	if strings.TrimSpace(raw) == modeNameRelay {
		return modeNameRelay
	}
	return modeNameLAN
}

func normalizeProfile(p botProfile) botProfile {
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	p.Mode = profileModeName(p.Mode)
	p.Addr = strings.TrimSpace(p.Addr)
	p.RelayAddr = strings.TrimSpace(p.RelayAddr)
	p.Room = strings.TrimSpace(p.Room)
	p.Token = strings.TrimSpace(p.Token)
	p.Group = strings.TrimSpace(p.Group)
	if p.Name == "" {
		p.Name = "未命名客户端"
	}
	return p
}

// normalizeProfiles 清理列表并保证 id 唯一、至少有一个客户端。
func normalizeProfiles(in []botProfile) []botProfile {
	out := make([]botProfile, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		p := normalizeProfile(raw)
		if p.ID == "" || seen[p.ID] {
			p.ID = nextBotID(out)
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	if len(out) == 0 {
		out = append(out, defaultBotProfile())
	}
	return out
}

func nextBotID(list []botProfile) string {
	for n := 1; ; n++ {
		id := "bot-" + strconv.Itoa(n)
		used := false
		for _, p := range list {
			if p.ID == id {
				used = true
				break
			}
		}
		if !used {
			return id
		}
	}
}

func findProfileIn(list []botProfile, id string) (botProfile, bool) {
	for _, p := range list {
		if p.ID == id {
			return p, true
		}
	}
	return botProfile{}, false
}

func (a *app) findBot(id string) (botProfile, bool) {
	return findProfileIn(a.bots.Get(), id)
}

func (a *app) botNameByID(id, fallback string) string {
	if p, ok := a.findBot(id); ok && strings.TrimSpace(p.Name) != "" {
		return p.Name
	}
	return fallback
}

// activeProfile 返回当前选中的客户端；目录里找不到时回退第一个。
func (a *app) activeProfile() botProfile {
	list := a.bots.Get()
	if p, ok := findProfileIn(list, a.activeBot.Peek()); ok {
		return p
	}
	if len(list) > 0 {
		return list[0]
	}
	return defaultBotProfile()
}

func profileComplete(p botProfile) bool {
	if profileModeName(p.Mode) == modeNameRelay {
		return strings.TrimSpace(p.RelayAddr) != "" && strings.TrimSpace(p.Room) != ""
	}
	return strings.TrimSpace(p.Addr) != ""
}

// profileEndpoint 是抽屉里的连接端点文案；房间号默认打码，revealed
// 为真（点按眼睛后）才显示原文。
func profileEndpoint(p botProfile, revealed bool) string {
	if profileModeName(p.Mode) == modeNameRelay {
		relay := strings.TrimSpace(p.RelayAddr)
		room := strings.TrimSpace(p.Room)
		switch {
		case relay == "" && room == "":
			return "中继 · 尚未配置"
		case room == "":
			return "中继 · " + relay
		case relay == "":
			return "中继 · 房间 " + maskedRoom(room, revealed)
		default:
			return "中继 · " + relay + " · 房间 " + maskedRoom(room, revealed)
		}
	}
	addr := strings.TrimSpace(p.Addr)
	if addr == "" {
		return "局域网 · 尚未配置"
	}
	return "局域网 · " + addr
}

// applyProfile 把客户端配置写进「我的」页的连接字段（连接逻辑仍读这些字段）。
func (a *app) applyProfile(p botProfile) {
	if profileModeName(p.Mode) == modeNameRelay {
		a.mode.Set(modeRelay)
	} else {
		a.mode.Set(modeLAN)
	}
	a.addr.Set(strings.TrimSpace(p.Addr))
	a.relayAddr.Set(strings.TrimSpace(p.RelayAddr))
	a.room.Set(strings.TrimSpace(p.Room))
	a.token.Set(p.Token)
}

// syncActiveFields 把当前连接字段写回当前客户端（保存、切换前调用）。
func (a *app) syncActiveFields() {
	id := a.activeBot.Peek()
	list := append([]botProfile(nil), a.bots.Peek()...)
	changed := false
	for i := range list {
		if list[i].ID != id {
			continue
		}
		mode := modeNameLAN
		if a.mode.Peek() == modeRelay {
			mode = modeNameRelay
		}
		list[i].Mode = mode
		list[i].Addr = strings.TrimSpace(a.addr.Peek())
		list[i].RelayAddr = strings.TrimSpace(a.relayAddr.Peek())
		list[i].Room = strings.TrimSpace(a.room.Peek())
		list[i].Token = a.token.Peek()
		changed = true
		break
	}
	if changed {
		a.bots.Set(list)
	}
}

// buildDirRows 把客户端列表整理成抽屉行：先按项目组分组，再列未分组客户端。
func buildDirRows(list []botProfile) []dirRow {
	order := make([]string, 0)
	groups := map[string][]botProfile{}
	free := make([]botProfile, 0)
	for _, p := range list {
		g := strings.TrimSpace(p.Group)
		if g == "" {
			free = append(free, p)
			continue
		}
		if _, ok := groups[g]; !ok {
			order = append(order, g)
		}
		groups[g] = append(groups[g], p)
	}
	rows := make([]dirRow, 0, len(list)+len(order)+2)
	if len(order) > 0 {
		rows = append(rows, dirRow{Key: "section:teams", Kind: dirKindSection, Title: "项目组"})
		for _, g := range order {
			rows = append(rows, dirRow{Key: "group:" + g, Kind: dirKindGroup, Title: g, Group: g})
			for _, p := range groups[g] {
				rows = append(rows, dirRow{Key: "bot:" + p.ID, Kind: dirKindBot, BotID: p.ID, Group: g})
			}
		}
	}
	if len(free) > 0 || len(order) == 0 {
		rows = append(rows, dirRow{Key: "section:bots", Kind: dirKindSection, Title: "客户端"})
		for _, p := range free {
			rows = append(rows, dirRow{Key: "bot:" + p.ID, Kind: dirKindBot, BotID: p.ID})
		}
	}
	return rows
}

func (a *app) groupCount(name string) int {
	n := 0
	for _, p := range a.bots.Get() {
		if strings.TrimSpace(p.Group) == name {
			n++
		}
	}
	return n
}

// openDrawer 打开客户端抽屉前先同步当前表单里的连接字段。
// 覆盖层互斥：打开抽屉时关闭图片预览，保证弹窗深度 ≤1。
func (a *app) openDrawer() {
	a.syncActiveFields()
	a.previewOpen.Set(false)
	a.drawerOpen.Set(true)
	a.refreshSessions()
}

// switchBot 是抽屉里点客户端的入口：有待审批/草稿时先在抽屉内内联确认，
// 避免误触静默取消审批；无待处理事项时一键直达。
func (a *app) switchBot(id string) {
	if _, ok := a.findBot(id); !ok {
		return
	}
	if id == a.activeBot.Peek() {
		a.drawerOpen.Set(false)
		return
	}
	if a.needsInlineConfirm() {
		a.confirmAction.Set(confirmRequest{kind: confirmSwitchBot, botID: id})
		return
	}
	a.forceSwitchBot(id)
}

// forceSwitchBot 真正切换当前客户端：保存旧连接的字段与草稿，应用新客户端
// 的连接配置并重连。
func (a *app) forceSwitchBot(id string) {
	if _, ok := a.findBot(id); !ok {
		return
	}
	if id == a.activeBot.Peek() {
		a.drawerOpen.Set(false)
		return
	}
	// 草稿必须在 activeBot 变化前按旧客户端落盘。
	a.flushDrafts()
	a.syncActiveFields()
	target, ok := a.findBot(id)
	if !ok {
		return
	}
	a.activeBot.Set(id)
	a.applyProfile(target)
	a.drawerOpen.Set(false)
	a.botEditorOpen.Set(false)
	a.botDeleteArmed.Set(false)
	a.editingBot = ""
	a.errText.Set("")
	active := a.status.Peek() == statusConnected || a.status.Peek() == statusConnecting
	if active {
		a.disconnect()
	}
	a.resetSessionState()
	a.screen.Set(int(screenHome))
	a.connect()
}

func (a *app) resetSessionState() {
	a.sessions.Set(nil)
	a.clientBots.Set(nil)
	a.chats = map[string]*chatState{}
	a.currentChat.Set(nil)
	a.activeSession.Set("")
	a.search.Set("")
}

// openBotEditor 在抽屉内原地切换到添加/编辑客户端表单（不再叠 Dialog，
// 弹窗深度恒为 1）；id 为空表示新增。抽屉未开时一并打开。
func (a *app) openBotEditor(id, presetGroup string) {
	a.editingBot = id
	a.botErr.Set("")
	a.botDeleteArmed.Set(false)
	a.previewOpen.Set(false)
	a.drawerOpen.Set(true)
	if id != "" {
		if p, ok := a.findBot(id); ok {
			a.botName.Set(p.Name)
			if profileModeName(p.Mode) == modeNameRelay {
				a.botMode.Set(modeRelay)
			} else {
				a.botMode.Set(modeLAN)
			}
			a.botAddr.Set(p.Addr)
			a.botRelayAddr.Set(p.RelayAddr)
			a.botRoom.Set(p.Room)
			a.botToken.Set(p.Token)
			a.botGroup.Set(p.Group)
			a.botEditorOpen.Set(true)
			return
		}
	}
	a.botName.Set("")
	a.botMode.Set(modeLAN)
	a.botAddr.Set("")
	a.botRelayAddr.Set("")
	a.botRoom.Set("")
	a.botToken.Set("")
	a.botGroup.Set(strings.TrimSpace(presetGroup))
	a.botEditorOpen.Set(true)
}

// closeBotEditor 从表单返回抽屉内的客户端列表（抽屉本身保持打开）。
func (a *app) closeBotEditor() {
	a.botEditorOpen.Set(false)
	a.botDeleteArmed.Set(false)
	if a.confirmAction.Peek().kind == confirmSaveActiveBot {
		a.confirmAction.Set(confirmRequest{})
	}
	a.editingBot = ""
	a.botErr.Set("")
}

// validateBotDraft 校验表单并生成待保存的客户端配置；不通过时写 botErr。
func (a *app) validateBotDraft() (botProfile, bool) {
	name := strings.TrimSpace(a.botName.Get())
	if name == "" {
		a.botErr.Set("请填写客户端名称")
		return botProfile{}, false
	}
	mode := modeNameLAN
	if a.botMode.Get() == modeRelay {
		mode = modeNameRelay
	}
	addr := strings.TrimSpace(a.botAddr.Get())
	relay := strings.TrimSpace(a.botRelayAddr.Get())
	room := strings.TrimSpace(a.botRoom.Get())
	if mode == modeNameRelay {
		if relay == "" {
			a.botErr.Set("请填写中继地址")
			return botProfile{}, false
		}
		if room == "" {
			a.botErr.Set("请填写房间号")
			return botProfile{}, false
		}
	} else if addr == "" {
		a.botErr.Set("请填写客户端地址")
		return botProfile{}, false
	}
	return normalizeProfile(botProfile{
		ID:        a.editingBot,
		Name:      name,
		Mode:      mode,
		Addr:      addr,
		RelayAddr: relay,
		Room:      room,
		Token:     strings.TrimSpace(a.botToken.Get()),
		Group:     strings.TrimSpace(a.botGroup.Get()),
	}), true
}

// saveBotDraft 是表单保存入口：编辑当前客户端且已连接时保存会断开重连，
// 有待审批/草稿时先在表单内内联确认，不静默取消审批。
func (a *app) saveBotDraft() {
	if a.saving.Peek() {
		return
	}
	if _, ok := a.validateBotDraft(); !ok {
		return
	}
	editingActive := a.editingBot != "" && a.editingBot == a.activeBot.Peek()
	active := a.status.Peek() == statusConnected || a.status.Peek() == statusConnecting
	if editingActive && active && a.needsInlineConfirm() {
		a.confirmAction.Set(confirmRequest{kind: confirmSaveActiveBot})
		return
	}
	a.doSaveBotDraft()
}

// doSaveBotDraft 真正保存客户端表单；编辑当前客户端时同步连接字段并在已连接时重连。
// saving 进行中态防重复点击，经 postRun 延到下一帧让「保存中…」渲染出来。
func (a *app) doSaveBotDraft() {
	if a.saving.Peek() {
		return
	}
	if _, ok := a.validateBotDraft(); !ok {
		return
	}
	a.saving.Set(true)
	a.postRun(func() {
		a.saving.Set(false)
		a.applySaveBotDraft()
	})
}

func (a *app) applySaveBotDraft() {
	updated, ok := a.validateBotDraft()
	if !ok {
		return
	}
	list := append([]botProfile(nil), a.bots.Peek()...)
	editing := a.editingBot
	replaced := false
	if editing != "" {
		for i := range list {
			if list[i].ID == editing {
				list[i] = updated
				replaced = true
				break
			}
		}
	}
	if !replaced {
		updated.ID = nextBotID(list)
		list = append(list, updated)
	}
	wasActive := a.activeBot.Peek() == updated.ID
	a.bots.Set(list)
	if wasActive {
		a.applyProfile(updated)
	}
	a.botEditorOpen.Set(false)
	a.botDeleteArmed.Set(false)
	a.editingBot = ""
	a.botErr.Set("")
	a.saveConfig()
	a.toast("已保存客户端")
	if wasActive && (a.status.Peek() == statusConnected || a.status.Peek() == statusConnecting) {
		a.flushDrafts()
		a.disconnect()
		a.resetSessionState()
		a.connect()
	}
}

// deleteEditingBot 删除正在编辑的客户端；至少保留一个。确认已改为表单底部
// 内联展开的危险区（botDeleteArmed），这里只执行删除本身。
func (a *app) deleteEditingBot() {
	a.botDeleteArmed.Set(false)
	id := a.editingBot
	if id == "" {
		return
	}
	list := append([]botProfile(nil), a.bots.Peek()...)
	if len(list) <= 1 {
		a.botErr.Set("至少保留一个客户端")
		return
	}
	next := make([]botProfile, 0, len(list)-1)
	for _, p := range list {
		if p.ID != id {
			next = append(next, p)
		}
	}
	wasActive := a.activeBot.Peek() == id
	if wasActive {
		// 草稿按被删客户端落盘保留，切回同名新配置时仍可恢复。
		a.flushDrafts()
	}
	a.bots.Set(next)
	if wasActive {
		p := next[0]
		a.activeBot.Set(p.ID)
		a.applyProfile(p)
		connected := a.status.Peek() == statusConnected || a.status.Peek() == statusConnecting
		if connected {
			a.disconnect()
		}
		a.resetSessionState()
		a.botEditorOpen.Set(false)
		a.editingBot = ""
		a.botErr.Set("")
		a.saveConfig()
		if connected {
			a.screen.Set(int(screenHome))
			a.connect()
		}
		return
	}
	a.botEditorOpen.Set(false)
	a.editingBot = ""
	a.botErr.Set("")
	a.saveConfig()
}
