package main

// bot_sessions.go 缓存每个本机机器人的会话目录：当前已连接机器人的列表随
// refreshSessions 同步；打开「机器人与项目组」抽屉时，其余已配置机器人经
// 临时连接拉一次目录，供机器人下方展示并可点选继续对话。

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_mobile/internal/ada"
)

// botSessionEntry 是一个机器人的会话目录缓存。
type botSessionEntry struct {
	Sessions []control.SessionInfo
	Loaded   bool
	Loading  bool
	Err      string
}

func (a *app) botSessionEntryFor(id string) botSessionEntry {
	m := a.botSessions.Get()
	if m == nil {
		return botSessionEntry{}
	}
	e := m[id]
	e.Sessions = append([]control.SessionInfo(nil), e.Sessions...)
	return e
}

func (a *app) storeBotSessionEntry(id string, e botSessionEntry) {
	old := a.botSessions.Get()
	next := make(map[string]botSessionEntry, len(old)+1)
	for k, v := range old {
		next[k] = v
	}
	next[id] = e
	a.botSessions.Set(next)
}

func (a *app) forgetBotSessionEntry(id string) {
	old := a.botSessions.Get()
	if _, ok := old[id]; !ok {
		return
	}
	next := make(map[string]botSessionEntry, len(old))
	for k, v := range old {
		if k != id {
			next[k] = v
		}
	}
	a.botSessions.Set(next)
}

// rememberBotSessions 记住当前已连接机器人的会话目录（已经按 updatedAt 排序）。
func (a *app) rememberBotSessions(id string, list []control.SessionInfo) {
	if id == "" {
		return
	}
	a.storeBotSessionEntry(id, botSessionEntry{
		Sessions: append([]control.SessionInfo(nil), list...), Loaded: true,
	})
}

func profileConnectConfig(p botProfile) connectConfig {
	cfg := connectConfig{
		Mode: modeNameLAN, Addr: strings.TrimSpace(p.Addr),
		RelayAddr: strings.TrimSpace(p.RelayAddr), Room: strings.TrimSpace(p.Room), Token: p.Token,
	}
	if profileModeName(p.Mode) == modeNameRelay {
		cfg.Mode = modeNameRelay
	}
	return cfg
}

// prefetchBotSessions 在已连接并打开抽屉时，为尚未缓存会话目录的其它机器人
// 拉一次列表；当前机器人用已连接的那条 transport，不额外占位。
func (a *app) prefetchBotSessions() {
	if a.status.Peek() != statusConnected {
		return
	}
	active := a.activeBot.Peek()
	for _, p := range a.bots.Peek() {
		if p.ID == active || !profileComplete(p) {
			continue
		}
		e := a.botSessionEntryFor(p.ID)
		if e.Loaded || e.Loading || e.Err != "" {
			continue
		}
		a.loadBotSessions(p.ID)
	}
}

// loadBotSessions 用一次临时连接读取指定机器人的会话目录，读完即关。
// 它不改变当前连接/屏幕；结果只更新 botSessions 缓存。
func (a *app) loadBotSessions(id string) {
	p, ok := a.findBot(id)
	if !ok || !profileComplete(p) {
		return
	}
	e := a.botSessionEntryFor(id)
	if e.Loading || e.Loaded {
		return
	}
	e.Loading = true
	e.Err = ""
	a.storeBotSessionEntry(id, e)
	cfg := profileConnectConfig(p)
	factory := a.factory
	if factory == nil {
		factory = dialReal
	}
	go func() {
		tr, _, err := factory(cfg, func(control.Update) {})
		if err == nil && tr != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			list, lerr := tr.ListSessions(ctx)
			cancel()
			_ = tr.Close()
			if lerr != nil {
				err = lerr
			} else {
				sort.SliceStable(list, func(i, j int) bool {
					return sessionWhen(list[i]).After(sessionWhen(list[j]))
				})
				a.postRun(func() {
					latest, still := a.findBot(id)
					if !still || latest != p {
						return
					}
					a.storeBotSessionEntry(id, botSessionEntry{
						Sessions: append([]control.SessionInfo(nil), list...), Loaded: true,
					})
				})
				return
			}
		}
		if err == nil {
			err = context.DeadlineExceeded
		}
		a.postRun(func() {
			latest, still := a.findBot(id)
			if !still || latest != p {
				return
			}
			cur := a.botSessionEntryFor(id)
			cur.Loading = false
			cur.Err = ada.ErrorText(err)
			a.storeBotSessionEntry(id, cur)
		})
	}()
}

// openBotSession 从机器人下的会话目录进入会话：当前机器人直接打开；其它
// 机器人先切连接，连接并刷新会话后自动打开目标会话（加载期间同一会话可重试）。
func (a *app) openBotSession(botID, sessionID string) {
	if _, ok := a.findBot(botID); !ok {
		return
	}
	a.drawerOpen.Set(false)
	if a.activeBot.Peek() == botID {
		if a.status.Peek() == statusConnected {
			a.openSession(sessionID)
			return
		}
		a.pendingOpenSession = sessionID
		if a.status.Peek() == statusDisconnected {
			a.screen.Set(int(screenHome))
			a.connect()
		}
		return
	}
	a.switchBotWithSession(botID, sessionID)
}
