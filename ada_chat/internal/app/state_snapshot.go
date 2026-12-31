package app

// 卡顿修复批 4(帧节奏):state 全量 marshal 后台化。
//
// 批 4 前 flushPersistAsync 在 UI 线程 json.Marshal 整份
// 投影(10MB 约 8-18ms),持续活动时 debounce 200ms 使
// 它约 5 次/秒打在帧上。现 UI 线程只做深拷贝快照
// (字符串不可变共享,只复制结构体/切片/映射骨架,
// 成本远低于 marshal 的转义+编码),marshal+写盘全在
// 后台 goroutine。代际口径不变:旧快照不覆盖新快照,
// SaveState 同步刷盘仍在调用线程完成(关闭窗口语义)。
//
// 深拷贝必须覆盖全部可变字段:漏一处就是后台 marshal
// 与 UI 线程并发读写同一内存(数据竞态+落盘撕裂)。
// json:"-" 的瞬时字段在拷贝里清零,后台编码不碰它们
// 指向的对象。新增落盘字段时同步补这里——守卫测试
// TestStateSnapshotDeepCopyIsolation 逐项改原对象验
// 快照不变,新字段请一并加进夹具。

import "ada_chat/internal/bus"

// snapshotState 在 UI 线程深拷贝一份落盘投影快照。
func (a *App) snapshotState() savedState {
	st := savedState{
		Version: stateSchema, NextID: a.nextID, ActiveID: a.ActiveID,
		Workspace: a.Workspace, BusSubs: cloneBusSubs(a.busStates()),
	}
	if a.Bots != nil {
		st.Bots = make([]*Bot, len(a.Bots))
		for i, b := range a.Bots {
			st.Bots[i] = cloneBotForState(b)
		}
	}
	if a.Sessions != nil {
		st.Sessions = make([]*Session, len(a.Sessions))
		for i, s := range a.Sessions {
			st.Sessions[i] = cloneSessionForState(s)
		}
	}
	if a.Inbox != nil {
		st.Inbox = make([]*InboxEntry, len(a.Inbox))
		for i, e := range a.Inbox {
			if e != nil {
				cp := *e
				cp.NoMainNote = false
				st.Inbox[i] = &cp
			}
		}
	}
	return st
}

func cloneBusSubs(in []bus.SubscriptionState) []bus.SubscriptionState {
	if in == nil {
		return nil
	}
	out := make([]bus.SubscriptionState, len(in))
	for i, s := range in {
		out[i] = s
		if s.Where != nil {
			out[i].Where = make(map[string]string, len(s.Where))
			for k, v := range s.Where {
				out[i].Where[k] = v
			}
		}
	}
	return out
}

func cloneBotForState(b *Bot) *Bot {
	if b == nil {
		return nil
	}
	cp := *b
	// 瞬时字段清零:后台 marshal 不碰进程状态/能力指针。
	cp.Soul, cp.State, cp.PID, cp.Err, cp.Caps = "", BotStopped, 0, "", nil
	cp.Retries, cp.LastExit, cp.restartPending = 0, "", false
	if b.Env != nil {
		cp.Env = make(map[string]string, len(b.Env))
		for k, v := range b.Env {
			cp.Env[k] = v
		}
	}
	if b.PluginOverrides != nil {
		cp.PluginOverrides = make(map[string]bool, len(b.PluginOverrides))
		for k, v := range b.PluginOverrides {
			cp.PluginOverrides[k] = v
		}
	}
	return &cp
}

func cloneSessionForState(s *Session) *Session {
	if s == nil {
		return nil
	}
	cp := *s
	cp.legacyQueue, cp.legacyQueueTaskIDs, cp.legacyQueueSentIDs = nil, nil, nil
	cp.legacyPendingContext, cp.legacyPendingContextTaken = nil, nil
	cp.preambleTaken = false
	cp.PendingHistory, cp.PendingPreamble = "", ""
	if s.UserSent != nil {
		cp.UserSent = append([]UserSentRecord(nil), s.UserSent...)
	}
	if s.Messages != nil {
		cp.Messages = make([]*Message, len(s.Messages))
		for i, m := range s.Messages {
			cp.Messages[i] = cloneMessageForState(m)
		}
	}
	cp.Todo = cloneTodoForState(s.Todo)
	if s.Usage != nil {
		u := *s.Usage
		cp.Usage = &u
	}
	return &cp
}

func cloneTodoForState(t *Todo) *Todo {
	if t == nil {
		return nil
	}
	cp := *t
	cp.Steps = cloneTodoSteps(t.Steps)
	return &cp
}

func cloneTodoSteps(in []TodoStep) []TodoStep {
	if in == nil {
		return nil
	}
	out := make([]TodoStep, len(in))
	for i, st := range in {
		out[i] = st
		out[i].BriefRefs = append([]string(nil), st.BriefRefs...)
	}
	return out
}

func cloneMessageForState(m *Message) *Message {
	if m == nil {
		return nil
	}
	cp := *m
	cp.Retry = nil
	cp.lastReasoningAt = m.lastReasoningAt
	if m.Tools != nil {
		cp.Tools = make([]*ToolCall, len(m.Tools))
		for i, c := range m.Tools {
			cp.Tools[i] = cloneToolCallForState(c)
		}
	}
	if m.Images != nil {
		cp.Images = append([]ImageAttachment(nil), m.Images...)
	}
	if m.Parts != nil {
		cp.Parts = append([]Part(nil), m.Parts...)
	}
	if m.Review != nil {
		r := *m.Review
		r.Kinds = append([]string(nil), m.Review.Kinds...)
		cp.Review = &r
	}
	cp.Brief = cloneBrief(m.Brief)
	cp.Report = cloneReport(m.Report)
	if m.Recovery != nil {
		r := *m.Recovery
		cp.Recovery = &r
	}
	cp.Compact = cloneCompactForState(m.Compact)
	if m.Usage != nil {
		u := *m.Usage
		cp.Usage = &u
	}
	cp.PlanSteps = cloneTodoSteps(m.PlanSteps)
	return &cp
}

func cloneToolCallForState(c *ToolCall) *ToolCall {
	if c == nil {
		return nil
	}
	cp := *c
	cp.LiveSubagent = false
	if c.Images != nil {
		cp.Images = append([]ImageAttachment(nil), c.Images...)
	}
	cp.Tags = append([]string(nil), c.Tags...)
	if c.ReadOnly != nil {
		ro := *c.ReadOnly
		cp.ReadOnly = &ro
	}
	return &cp
}

func cloneCompactForState(c *CompactInfo) *CompactInfo {
	if c == nil {
		return nil
	}
	cp := *c
	cp.OlderIDs = append([]int(nil), c.OlderIDs...)
	cp.KeptIDs = append([]int(nil), c.KeptIDs...)
	if c.Original != nil {
		cp.Original = make([]*Message, len(c.Original))
		for i, m := range c.Original {
			cp.Original[i] = cloneMessageForState(m)
		}
	}
	if c.GraphSkeleton != nil {
		cp.GraphSkeleton = make([]*Message, len(c.GraphSkeleton))
		for i, m := range c.GraphSkeleton {
			cp.GraphSkeleton[i] = cloneMessageForState(m)
		}
	}
	return &cp
}
