package ui

// 消息行快照缓存(卡顿修复批2):已完成消息行按消息指针+
// 输入指纹缓存,帧内只折算变化行——汇报行对全文的多趟
// 归一化扫描、过程汇总、核对/继续判定都不再每帧对历史
// 轮次重算。命中返回同一 *messageSnap 指针,桥等值判定与
// ui.For 行复用都退化为指针比较,不再 reflect.DeepEqual
// 深扫长文(行类型廉价 Equal 见本文件后半)。
//
// 指纹口径:行折算读到的全部输入——消息各字段(工具/段/
// 汇报/摘要原文逐项)、会话坐标与模式、机器人图标色与工作
// 区、名字、插件槽位签名、superseded 预计算、过程/摘要
// 展开态、todo 指纹与时间窗上界。易变展示量(相对时间、
// 内联确认、A2UI 签名、冒泡行、继续忙碌、汇报/核对展开)
// 不进指纹,每帧在缓存行副本上覆写,变了才换指针。
//
// 不缓存(每帧折算、靠 Equal 复用旧指针保等值帧零重跑):
// 流式/重试尾行、带图片行(位图可用性随文件出现变化)、
// 汇报产出非空行(产出 Exists/Size 随磁盘变化)。子代理卡
// 时间标签随时间走:折算后按活跃秒级/已结束分钟级给缓存
// 条目打时间桶,桶变才重折。

import (
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// rowFoldCtx 是一帧消息流折算的预计算上下文:整帧只算一次
// 的量(名字/机器人/工作区/槽位签名/A2UI 签名表/冒泡行表/
// superseded 标记/todo 指纹/展开集合)在此汇总,行折算只
// 查表,不再每行扫全表(二次项消除)。
type rowFoldCtx struct {
	c    *hostui.Context
	now  time.Time
	sess *app.Session
	view messageView
	busy bool
	// 名字与机器人展示(整帧同值)。
	userName, assistantName string
	hasBot                  bool
	botIcon, botColor       string
	workspace, workbench    string
	effMode                 string
	// 插件消息渲染槽位签名(整帧同值)。
	hasSlot bool
	slotIDs string
	// slotOnlyReview 是槽位只有 review-row(批5 空 review
	// 不挂载判定,整帧同值)。
	slotOnlyReview bool
	// a2uiSigs 是 turn -> pending A2UI 签名(整表一趟扫)。
	a2uiSigs map[int]string
	// bubbleLines 是 turn -> 冒泡待处理行(提问/审批整表一趟)。
	bubbleLines map[int][]string
	// superseded 与 nextAt 与 sess.Messages 同序预计算。
	superseded []bool
	nextAt     []int64 // 每条消息之后首条非零 At(unixnano,0 无)
	// todoHash 是会话 todo 步指纹:任一步变化整表失效一帧,
	// 不逐行扫步判定时间窗归属。
	todoHash uint64
	// 汇报全文/核对展开的轮次集合(由 reportOpen 一趟解析)。
	fullOpen  map[int]bool
	checkOpen map[int]bool
}

func (u *UI) newRowFoldCtx(c *hostui.Context, sess *app.Session) *rowFoldCtx {
	ctx := &rowFoldCtx{
		c: c, now: c.Now(), sess: sess,
		view: messageView{UserName: u.App.UserName(),
			AssistantName: u.assistantName()},
		busy:      u.App.Busy(),
		effMode:   u.App.EffectiveExecMode(sess),
		workbench: u.App.TaskWorkbenchDir(sess.BotID, sess.ID),
	}
	ctx.userName = ctx.view.userName(u)
	ctx.assistantName = ctx.view.assistantName(u)
	if bot := u.botForSession(sess); bot != nil {
		ctx.hasBot = true
		ctx.botIcon, ctx.botColor = bot.Icon, bot.Color
		ctx.workspace = u.App.EffectiveWorkspace(bot)
	}
	if u.Plugins != nil {
		ctx.a2uiSigs = u.Plugins.A2UITurnSignatures(sess.BotID)
		if u.hasPluginSlot(plugin.SlotMessageRenderer) {
			ctx.hasSlot = true
			ctx.slotIDs = u.Plugins.SlotViewIDs(plugin.SlotMessageRenderer)
			ctx.slotOnlyReview = u.Plugins.MessageRendererOnlyReviewRow()
		}
	}
	if len(u.App.Questions) > 0 || len(u.App.Approvals) > 0 {
		ctx.bubbleLines = map[int][]string{}
		for _, q := range u.App.Questions {
			if len(q.Items) > 0 {
				ctx.bubbleLines[q.Turn] = append(ctx.bubbleLines[q.Turn],
					"需要你回答："+app.Clip(q.Items[0].Question, 80))
			}
		}
		for _, ap := range u.App.Approvals {
			ctx.bubbleLines[ap.Turn] = append(ctx.bubbleLines[ap.Turn],
				"等待审批："+app.Clip(ap.Op+" "+ap.Target, 80))
		}
	}
	ctx.superseded = app.ContinueSupersededFlags(sess)
	ctx.nextAt = make([]int64, len(sess.Messages))
	var next int64
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		ctx.nextAt[i] = next
		if m := sess.Messages[i]; m != nil && !m.At.IsZero() {
			next = m.At.UnixNano()
		}
	}
	if sess.Todo != nil && len(sess.Todo.Steps) > 0 {
		h := fnv.New64a()
		for _, st := range sess.Todo.Steps {
			h.Write([]byte(st.ID))
			h.Write([]byte{0})
			h.Write([]byte(st.Content))
			h.Write([]byte{0})
			h.Write([]byte(st.Status))
			h.Write([]byte{0})
			var buf [8]byte
			nano := st.UpdatedAt.UnixNano()
			for j := range buf {
				buf[j] = byte(nano >> (8 * j))
			}
			h.Write(buf[:])
		}
		ctx.todoHash = h.Sum64()
	}
	if len(u.reportOpen) > 0 {
		for key, open := range u.reportOpen {
			if !open {
				continue
			}
			idText, section, ok := strings.Cut(key, ":")
			if !ok {
				continue
			}
			id, err := strconv.Atoi(idText)
			if err != nil {
				continue
			}
			switch section {
			case "full-reply":
				if ctx.fullOpen == nil {
					ctx.fullOpen = map[int]bool{}
				}
				ctx.fullOpen[id] = true
			case "agent-check":
				if ctx.checkOpen == nil {
					ctx.checkOpen = map[int]bool{}
				}
				ctx.checkOpen[id] = true
			}
		}
	}
	return ctx
}

// rowCacheEntry 是一条消息的缓存行:fp 为 nil 表示不缓存
// (流式/图片/产出行),只留上一行指针供 Equal 复用。
type rowCacheEntry struct {
	fp  *rowFingerprint
	row *messageSnap
	// bucketKind/bucket 是子代理卡时间标签的时间桶:
	// 0 无、1 分钟级(已结束相对时间)、2 秒级(活跃用时)。
	bucketKind int
	bucket     int64
}

const rowCacheCap = 8192

// messageRowOf 取一条消息行:指纹命中返回缓存指针(易变
// 覆写无变化时指针不变),未命中折算并按可缓存性入缓存。
// 返回流式尾段正文与是否流式(同旧 messageSnapOf)。
func (u *UI) messageRowOf(ctx *rowFoldCtx, index int,
	m *app.Message) (*messageSnap, string, bool) {
	br := u.transcriptBridge()
	if br.rowCache == nil {
		br.rowCache = map[*app.Message]*rowCacheEntry{}
	}
	entry := br.rowCache[m]
	cacheable := !m.Streaming && m.Retry == nil
	if cacheable && entry != nil && entry.fp != nil &&
		entry.fp.matches(u, ctx, index, m) &&
		entry.bucket == ctx.timeBucket(entry.bucketKind) {
		return u.overlayRow(ctx, entry, m), "", false
	}
	var fp *rowFingerprint
	if cacheable {
		fp = u.rowFingerprintOf(ctx, index, m)
	}
	row, tail, streaming := u.foldMessageRow(ctx, index, m)
	// 折算后判定可缓存性:图片可用性/产出存在性随磁盘变,
	// 这类行不缓存指纹,只靠 Equal 复用指针。
	if cacheable && (len(row.Images) > 0 ||
		(row.Report != nil && len(row.Report.Outputs) > 0) ||
		rowHasToolImages(row)) {
		cacheable = false
	}
	if entry != nil && entry.row != nil && entry.row.Equal(row) {
		// 内容未变:复用旧指针,等值帧桥跳过、行零重跑。
		if cacheable {
			entry.fp = fp
			entry.bucketKind, entry.bucket = ctx.rowTimeBucket(row)
		} else {
			entry.fp = nil
		}
		return entry.row, tail, streaming
	}
	if entry == nil {
		if len(br.rowCache) >= rowCacheCap {
			clear(br.rowCache)
		}
		entry = &rowCacheEntry{}
		br.rowCache[m] = entry
	}
	entry.row = row
	if cacheable {
		entry.fp = fp
		entry.bucketKind, entry.bucket = ctx.rowTimeBucket(row)
	} else {
		entry.fp = nil
		entry.bucketKind, entry.bucket = 0, 0
	}
	return row, tail, streaming
}

func rowHasToolImages(row *messageSnap) bool {
	for _, t := range row.Tools {
		if len(t.Images) > 0 {
			return true
		}
	}
	return false
}

// timeBucket 按桶粒度取当前时间桶值。
func (ctx *rowFoldCtx) timeBucket(kind int) int64 {
	switch kind {
	case 1:
		return ctx.now.Unix() / 60
	case 2:
		return ctx.now.Unix()
	}
	return 0
}

// rowTimeBucket 按折算行内子代理卡状态定时间桶粒度。
func (ctx *rowFoldCtx) rowTimeBucket(row *messageSnap) (int, int64) {
	kind := 0
	for _, t := range row.Tools {
		if t.Sub == nil {
			continue
		}
		if t.Sub.Active() ||
			(!t.Sub.StartedAt.IsZero() && t.Sub.EndedAt.IsZero()) {
			kind = 2
			break
		}
		kind = 1
	}
	return kind, ctx.timeBucket(kind)
}

// overlayRow 把易变展示量覆写到缓存行:与缓存值全同返回
// 原指针;有变化浅拷贝一行覆写并更新缓存指针(下一帧起
// 指针重新稳定)。
func (u *UI) overlayRow(ctx *rowFoldCtx, entry *rowCacheEntry,
	m *app.Message) *messageSnap {
	row := entry.row
	timeLabel := app.RelativeTime(ctx.now, m.At)
	// 易变覆写与折算口径一致:用户行只有相对时间(确认/A2UI/
	// 冒泡只挂助手行),冒泡只挂机器人轮次。
	confirm, a2uiSig := "", ""
	var bubble []string
	if row.Mode != "user" {
		confirm = u.rowConfirm(ctx.sess.ID, m.ID)
		a2uiSig = ctx.a2uiSigs[m.ID]
	}
	if row.Mode == "robot" {
		bubble = ctx.bubbleLines[m.ID]
	}
	fullOpen := ctx.fullOpen[m.ID]
	checkOpen := ctx.checkOpen[m.ID]
	busy := ctx.busy
	if row.TimeLabel == timeLabel && row.Confirm == confirm &&
		row.A2UISig == a2uiSig && slices.Equal(row.BubbleLines, bubble) &&
		(row.Report == nil || row.Report.FullOpen == fullOpen ||
			row.Report.FullText == "") &&
		(row.AgentCheck == nil || row.AgentCheck.Open == checkOpen) &&
		(row.Continue == nil || row.Continue.Busy == busy) {
		return row
	}
	cp := *row
	cp.TimeLabel = timeLabel
	cp.Confirm = confirm
	cp.A2UISig = a2uiSig
	cp.BubbleLines = bubble
	if cp.Report != nil && cp.Report.FullText != "" &&
		cp.Report.FullOpen != fullOpen {
		rep := *cp.Report
		rep.FullOpen = fullOpen
		cp.Report = &rep
	}
	if cp.AgentCheck != nil && cp.AgentCheck.Open != checkOpen {
		chk := *cp.AgentCheck
		chk.Open = checkOpen
		cp.AgentCheck = &chk
	}
	if cp.Continue != nil && cp.Continue.Busy != busy {
		cont := *cp.Continue
		cont.Busy = busy
		cp.Continue = &cont
	}
	entry.row = &cp
	return entry.row
}

// rowConfirm 是行内联确认态:无武装时零分配短路(旧口径每行
// 拼两把确认键查表)。
func (u *UI) rowConfirm(sessID, msgID int) string {
	if u.inlineConfirmKey == "" {
		return ""
	}
	switch {
	case u.confirmArmed(regenConfirmKey(sessID, msgID)):
		return "regen"
	case u.confirmArmed(deleteMsgConfirmKey(sessID, msgID)):
		return "delete"
	}
	return ""
}

// sentCacheEntry 是 UserSent 投影行的缓存条目。
type sentCacheEntry struct {
	fp  sentFingerprint
	row *messageSnap
}

type sentKey struct{ sessID, recID int }

type sentFingerprint struct {
	text, route, userName, assistantName string
	at                                   int64
}

func (u *UI) userSentRowCached(ctx *rowFoldCtx,
	rec app.UserSentRecord) *messageSnap {
	br := u.transcriptBridge()
	if br.sentCache == nil {
		br.sentCache = map[sentKey]*sentCacheEntry{}
	}
	key := sentKey{ctx.sess.ID, rec.ID}
	fp := sentFingerprint{
		text: rec.Text, route: rec.Route,
		userName: ctx.userName, assistantName: ctx.assistantName,
		at: rec.At.UnixNano(),
	}
	timeLabel := app.RelativeTime(ctx.now, rec.At)
	if entry := br.sentCache[key]; entry != nil && entry.fp == fp {
		if entry.row.TimeLabel == timeLabel {
			return entry.row
		}
		cp := *entry.row
		cp.TimeLabel = timeLabel
		entry.row = &cp
		return entry.row
	}
	row := messageSnap{
		ID: -rec.ID, Mode: "user", Text: rec.Text,
		RouteNote: rec.Route,
		UserName:  ctx.userName, AssistantName: ctx.assistantName,
		TimeLabel: timeLabel,
	}
	row.Label = row.UserName + ": " + app.Clip(rec.Text, 80)
	if rec.Route != "" {
		row.Label += "（" + rec.Route + "）"
	}
	if len(br.sentCache) >= rowCacheCap {
		clear(br.sentCache)
	}
	br.sentCache[key] = &sentCacheEntry{fp: fp, row: &row}
	return &row
}
