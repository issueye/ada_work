package app

// 卡顿修复批 4(帧节奏):流式 delta 攒批合并。
//
// 批 4 前每个 chunk 直接 a.apply 进 UI 线程:线性扫全部
// 会话/消息找轮次 + m.Text/Parts 全文复制拼接,长回复
// 累计 O(n²) 复制(基准:2000 chunk/150KB 约 108ms、
// 314MB 分配、2000 次 apply 排帧),正文显示还靠 1 秒
// tick 拾取跳变。现 chunk 只进攒批缓冲(RPC goroutine
// 上 strings.Builder 追加,总 O(n)),75ms 合并成一段
// 一次 apply:线性查找与全文拼接只按 flush 次数发生,
// 显示以约 13fps 平滑推进,不再等 tick。
//
// 顺序与不丢字:
//   - 同轮次按到达序分段(正文/思考交替不合并跨段),
//     flush 按段序落账,Parts 顺序与逐 chunk 一致;
//   - 工具事件/重试标记/收尾(TurnFinalizer 含用户停止)
//     在 UI 线程先 flush 本轮缓冲再处理,文本→工具→文本
//     顺序、ack 捕获、收尾正文完整性与逐 chunk 一致;
//   - 缓冲超 64KB 立即 flush,长 chunk 不攒大包;
//   - 已 flush 但 apply 还在 dispatch 队列里的段落登记在
//     pending 表:收尾/停止/工具先到 UI 线程时认领内联
//     落账,队列里的 apply 随后空转,不丢尾巴不重复;
//   - SaveState 前 flush 全部,落盘不缺尾巴;
//   - 无 dispatch(测试/无头)保持逐 chunk 同步,行为确定。
//
// 取舍:思考耗时 ReasoningElapsed 按 flush 间隔累加
// (原按 chunk 间隔),总量近似不变;clearRetry/
// confirmPendingContinue 最多晚 75ms 生效。

import (
	"strings"
	"sync"
	"time"
)

// streamFlushInterval 是攒批窗口(50-100ms 档取 75ms:
// 显示平滑与 apply 次数的折中)。
var streamFlushInterval = 75 * time.Millisecond

// streamFlushBytes 是单轮缓冲上限:超限立即 flush。
const streamFlushBytes = 64 << 10

type streamKey struct {
	botID int
	turn  int
}

type streamSeg struct {
	reasoning bool
	buf       strings.Builder
}

type streamEntry struct {
	segs  []streamSeg
	bytes int
}

// streamBatch 是 App 的流式攒批状态(mu 护)。
type streamBatch struct {
	mu    sync.Mutex
	byKey map[streamKey]*streamEntry
	// pending 是已 flush、apply 尚在 dispatch 队列的段落:
	// UI 线程的收尾/工具可认领内联落账(claimPendingLocked
	// 摘走),队列 apply 认领不到即空转。
	pending map[streamKey][]*streamEntry
	timer   *time.Timer
}

// claimPendingLocked 摘走某轮(turn<0 为全部)pending 段落。
// 调用方持 mu。
func (b *streamBatch) claimPendingLocked(botID, turn int) []streamPending {
	var out []streamPending
	for key, entries := range b.pending {
		if turn >= 0 && (key.botID != botID || key.turn != turn) {
			continue
		}
		for _, e := range entries {
			out = append(out, streamPending{key: key, entry: e})
		}
		delete(b.pending, key)
	}
	return out
}

type streamPending struct {
	key   streamKey
	entry *streamEntry
}

// queueStreamApply 把段落登记 pending 并排一次 apply:
// apply 执行时先认领(可能已被收尾/工具内联认领)。
func (a *App) queueStreamApply(items []streamPending) {
	if len(items) == 0 {
		return
	}
	b := &a.streamBatch
	b.mu.Lock()
	if b.pending == nil {
		b.pending = map[streamKey][]*streamEntry{}
	}
	for _, it := range items {
		b.pending[it.key] = append(b.pending[it.key], it.entry)
	}
	b.mu.Unlock()
	a.apply(func() {
		b.mu.Lock()
		var claimed []streamPending
		for _, it := range items {
			entries := b.pending[it.key]
			for i, e := range entries {
				if e == it.entry {
					b.pending[it.key] = append(entries[:i], entries[i+1:]...)
					claimed = append(claimed, it)
					break
				}
			}
		}
		b.mu.Unlock()
		for _, it := range claimed {
			a.applyStreamEntry(it.key.botID, it.key.turn, it.entry)
		}
	})
}

// enqueueStreamChunk 把一个 chunk 攒进缓冲;到窗口/超限
// 时合并 flush。只在有 dispatch(真窗口)时走这里。
func (a *App) enqueueStreamChunk(botID, turn int, reasoning bool, chunk string) {
	if chunk == "" {
		return
	}
	b := &a.streamBatch
	b.mu.Lock()
	if b.byKey == nil {
		b.byKey = map[streamKey]*streamEntry{}
	}
	key := streamKey{botID: botID, turn: turn}
	e := b.byKey[key]
	if e == nil {
		e = &streamEntry{}
		b.byKey[key] = e
	}
	if n := len(e.segs); n == 0 || e.segs[n-1].reasoning != reasoning {
		e.segs = append(e.segs, streamSeg{reasoning: reasoning})
	}
	e.segs[len(e.segs)-1].buf.WriteString(chunk)
	e.bytes += len(chunk)
	if e.bytes >= streamFlushBytes {
		delete(b.byKey, key)
		b.mu.Unlock()
		a.queueStreamApply([]streamPending{{key: key, entry: e}})
		return
	}
	if b.timer == nil {
		b.timer = time.AfterFunc(streamFlushInterval, a.flushStreamBatch)
	}
	b.mu.Unlock()
}

// flushStreamBatch 是窗口到期 flush:全部轮次缓冲合并成
// 一次 apply 进 UI 线程(多轮同窗只排一帧)。
func (a *App) flushStreamBatch() {
	b := &a.streamBatch
	b.mu.Lock()
	entries := b.byKey
	b.byKey = nil
	b.timer = nil
	b.mu.Unlock()
	if len(entries) == 0 {
		return
	}
	items := make([]streamPending, 0, len(entries))
	for key, e := range entries {
		items = append(items, streamPending{key: key, entry: e})
	}
	a.queueStreamApply(items)
}

// flushStreamTurnUI 在 UI 线程同步落账某轮缓冲(工具事件/
// 重试/收尾前调用,保顺序与正文完整)。无缓冲零成本。
func (a *App) flushStreamTurnUI(botID, turn int) {
	b := &a.streamBatch
	b.mu.Lock()
	key := streamKey{botID: botID, turn: turn}
	// pending(已 flush 待 apply)在前、缓冲在后,序不乱。
	items := b.claimPendingLocked(botID, turn)
	if e := b.byKey[key]; e != nil {
		delete(b.byKey, key)
		items = append(items, streamPending{key: key, entry: e})
	}
	b.mu.Unlock()
	for _, it := range items {
		a.applyStreamEntry(it.key.botID, it.key.turn, it.entry)
	}
}

// flushAllStreamUI 在 UI 线程同步落账全部缓冲(SaveState
// 前调用,落盘快照不缺流式尾巴)。
func (a *App) flushAllStreamUI() {
	b := &a.streamBatch
	b.mu.Lock()
	items := b.claimPendingLocked(0, -1)
	for key, e := range b.byKey {
		items = append(items, streamPending{key: key, entry: e})
	}
	b.byKey = nil
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	b.mu.Unlock()
	for _, it := range items {
		a.applyStreamEntry(it.key.botID, it.key.turn, it.entry)
	}
}

// applyStreamEntry 按段序把合并文本落到消息(UI 线程)。
func (a *App) applyStreamEntry(botID, turn int, e *streamEntry) {
	for i := range e.segs {
		text := e.segs[i].buf.String()
		if text == "" {
			continue
		}
		if e.segs[i].reasoning {
			a.botReasoningNow(botID, turn, text)
		} else {
			a.botDeltaNow(botID, turn, text)
		}
	}
}
