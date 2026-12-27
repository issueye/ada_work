package app

// 只读总览投影（批 F）：收件箱/断点恢复/四块记忆的只读快照，
// 网关 client.overview 下发移动端展示。严格只读：不标记已读
// （MarkInboxRead 不调用）、不写记忆、不发起恢复；恢复只报
// 状态并明示桌面恢复——恢复续跑涉及已完成写入幂等跳过与跨端
// 一致，手机与桌面同时续同一断点会重复执行，先只读先行。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// overviewInboxCap 是下发收件箱条目上限（最新在前）。
const overviewInboxCap = 50

// BotOverview 折某机器人的只读总览。机器人不存在明示报错；
// 记忆块读取失败整份报错不给半份假总览。
func (a *App) BotOverview(botID int) (control.OverviewReply, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return control.OverviewReply{}, fmt.Errorf("机器人不存在")
	}
	out := control.OverviewReply{
		BotID: botID, BotName: bot.Name,
		Note: "只读总览：手机上不标记已读、不改记忆；断点恢复请在桌面会话内一键恢复" +
			"（已完成写入按幂等键跳过），手机不发起恢复，避免与桌面重复续跑。",
	}
	// 收件箱：本机器人归属条目最新在前；未读/待汇报按桌面同口径
	// （已汇报不计未读）只数本机器人。
	var entries []*InboxEntry
	for _, e := range a.Inbox {
		if e == nil || e.BotID != botID {
			continue
		}
		entries = append(entries, e)
		if !e.Read && !e.Reported {
			out.InboxUnread++
		}
		if !e.Reported {
			out.InboxPending++
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].At.After(entries[j].At) })
	if len(entries) > overviewInboxCap {
		entries = entries[:overviewInboxCap]
	}
	for _, e := range entries {
		item := control.OverviewInbox{
			ID: e.ID, Kind: e.Kind, KindLabel: InboxKindLabel(e.Kind),
			Title: e.Title, Detail: e.Detail, At: e.At,
			Reported: e.Reported, Read: e.Read,
		}
		if e.SessionID > 0 && a.SessionByID(e.SessionID) != nil {
			item.SessionID = control.JoinClientSessionID(botID, strconv.Itoa(e.SessionID))
		}
		out.Inbox = append(out.Inbox, item)
	}
	// 断点恢复：本机器人会话里挂着恢复提示的最新一条/会话。
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID {
			continue
		}
		var rec *RunRecovery
		for _, m := range s.Messages {
			if m != nil && m.Recovery != nil {
				rec = m.Recovery
			}
		}
		if rec == nil {
			continue
		}
		action := "在桌面打开该会话一键恢复（已完成写入跳过不重复）"
		if rec.State != "recoverable" {
			action = "不可一键恢复，原因见上；会话与记录保留，可在桌面手动重新发一轮"
		}
		out.Recovery = append(out.Recovery, control.OverviewRecovery{
			SessionID:    control.JoinClientSessionID(botID, strconv.Itoa(s.ID)),
			SessionTitle: s.Title, State: rec.State, Reason: rec.Reason,
			LastStep: rec.LastStep, PlanDone: rec.PlanDone, PlanTotal: rec.PlanTotal,
			ToolsDone: rec.ToolsDone, WritesDone: rec.WritesDone,
			UnknownWrite: rec.UnknownWrite, CheckpointAt: rec.CheckpointAt,
			Action: action,
		})
	}
	// 四块记忆：不带桌面文件路径，persona 正文截断下发。
	blocks, err := a.MemoryBlocks(botID)
	if err != nil {
		return control.OverviewReply{}, err
	}
	for _, b := range blocks {
		item := control.OverviewMemory{
			Kind: string(b.Kind), Title: b.Title, Used: b.Used, Cap: b.Cap,
			Evicted: b.Evicted, Updated: b.Updated,
		}
		if b.Kind == BlockPersona {
			item.Text = Clip(strings.TrimSpace(b.Text), 2000)
		}
		for _, e := range b.Entries {
			item.Entries = append(item.Entries, control.OverviewMemoryItem{
				Text: e.Text, Source: e.Source, At: e.At, Importance: e.Importance,
			})
		}
		out.Memory = append(out.Memory, item)
	}
	return out, nil
}
