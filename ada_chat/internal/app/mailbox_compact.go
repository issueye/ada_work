package app

// 信箱日志压实与内存淘汰（卡顿修复批 3，落实
// mailbox-compaction 提案）。
//
// 问题：mailbox.jsonl append-only 无压实，启动全量重放，
// acked/dead 历史永久驻留内存，帧成本与启动成本随历史
// 线性增长。
//
// 口径：
//   - 保留：pending/claimed 全留（未决信封与崩溃恢复语
//     义不变）；acked/dead 只留近 mailboxRetention（7
//     天）墓碑保 dedupeKey 与对账，过期整封丢弃——dedupe
//     窗口即保留窗，窗外同键重投按新消息受理（提案口
//     径）；dead 且未 retire 的用户发送（队列条可重试/
//     改道）不论年龄保留，用户可见的未送达不被压实吞掉。
//   - 触发：启动重放后日志超阈值（8MB 或 2 万行）压实；
//     运行期内存淘汰后日志仍超行数阈值顺带压实，文件与
//     下次启动重放有界。压实失败只记日志退化为不压实，
//     不阻断启动与发送（不硬闸不停轮）。
//   - 原子性：保留集写 mailbox.jsonl.tmp + fsync → 主日
//     志改名 mailbox.jsonl.bak（留一份旧日志，下次压实
//     覆盖）→ tmp 改名主日志 → fsync 目录。崩溃在任一
//     点：主日志在则认主日志（tmp 残留清掉）；主日志缺
//     失认 .bak/.tmp 重放并强制重写主日志。pending 不
//     丢、dead 不复活、claimed 原样保留待对账回收。
//   - seq 高水位：新日志首行 compact meta 事件带原 seq，
//     信封 id（mb<bot>-<seq>）永不复用；保留信封以带完
//     整当前状态的 enqueue 行重写（状态/attempts/去向/
//     dead 原因/retired 原样），重放口径与旧日志一致，
//     旧版本读 compact meta 未知事件忽略不崩。
//   - 内存淘汰：运行期终态积累到阈值时按同一保留谓词
//     裁剪 byID/order/byDedupe/索引，进程活多久内存有
//     界；日志行留待压实清，重启重放后同样裁剪。

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 压实阈值与保留窗。变量供测试缩短。
var (
	mailboxCompactBytes = int64(8 << 20) // 8MB
	mailboxCompactLines = int64(20000)
	mailboxRetention    = 7 * 24 * time.Hour
	// mailboxPruneTerminal 是内存淘汰检查间隔：每新增这
	// 么多终态信封检查一次，且终态存量超此数才扫。
	mailboxPruneTerminal = 1024
)

// mailboxRetainEnv 判定信封是否保留（压实/内存淘汰共用
// 谓词，两处口径不漂移）。
func mailboxRetainEnv(env *MailboxEnvelope, now time.Time) bool {
	switch env.State {
	case MailboxPending, MailboxClaimed:
		return true // 未决信封永不裁剪
	case MailboxDead:
		// 未送达用户发送仍可重试/改道（队列条口径同
		// mailboxQueueViewUncached）：不论年龄保留。
		if env.Payload.Proj == "usersent" && !env.Retired &&
			!strings.HasPrefix(env.DeadReason, "withdrawn") &&
			!strings.HasPrefix(env.DeadReason, "stopped") &&
			!strings.HasPrefix(env.DeadReason, "session-deleted") &&
			!strings.HasPrefix(env.DeadReason, "bot-deleted") {
			return true
		}
	}
	if env.UpdatedAt.IsZero() {
		return true // 无时间戳不猜年龄，保留
	}
	return now.Sub(env.UpdatedAt) <= mailboxRetention
}

// compactMailboxLocked 把保留集重写为新日志并同步裁剪内
// 存。force=true 时即使无可丢弃也重写（崩溃恢复后主日
// 志缺失必须落回）。返回是否真压实。调用方持 mailboxMu；
// 内存信箱不落盘直接返回。
func (a *App) compactMailboxLocked(botID int, box *mailboxBox, force bool) (bool, error) {
	if !a.mailboxLive {
		return false, nil
	}
	path := a.MailboxPath(botID)
	if path == "" {
		return false, fmt.Errorf("信箱家目录不可用")
	}
	now := a.now()
	retained := make([]*MailboxEnvelope, 0, len(box.order))
	for _, id := range box.order {
		if env := box.byID[id]; env != nil && mailboxRetainEnv(env, now) {
			retained = append(retained, env)
		}
	}
	dropped := len(box.order) - len(retained)
	if dropped == 0 && !force {
		box.eventsSinceCompact = 0 // 全在保留窗：不反复重写同量级日志
		return false, nil
	}
	var buf []byte
	meta, err := json.Marshal(mailboxEvent{
		Seq: box.seq, TS: now, Type: "compact",
		Note: fmt.Sprintf("压实：保留 %d 封，丢弃过期终态 %d 封（保留窗 %s）",
			len(retained), dropped, mailboxRetention),
	})
	if err != nil {
		return false, err
	}
	buf = append(buf, meta...)
	buf = append(buf, '\n')
	for _, env := range retained {
		cp := *env
		data, err := json.Marshal(mailboxEvent{
			Seq: env.Seq, TS: env.UpdatedAt, Type: "enqueue",
			ID: env.ID, Env: &cp,
		})
		if err != nil {
			return false, err
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	if _, err := f.Write(buf); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return false, err
	}
	if err := syncFile(f); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return false, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	// rename 序：主日志→.bak（旧日志留一份，下次压实覆
	// 盖），tmp→主日志。句柄先关（Windows 下打开的文件
	// 不能改名覆盖）。
	box.closeFileLocked()
	bak := path + ".bak"
	hadMain := fileExists(path)
	if hadMain {
		if err := os.Rename(path, bak); err != nil {
			_ = os.Remove(tmp)
			return false, err
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		if hadMain {
			_ = os.Rename(bak, path) // 尽力恢复主日志
		}
		return false, err
	}
	syncDirBestEffort(filepath.Dir(path))
	// 内存与新日志一致：裁剪 order/byID/byDedupe 并重建索引。
	box.order = box.order[:0]
	box.byID = make(map[string]*MailboxEnvelope, len(retained))
	box.byDedupe = map[string]string{}
	for _, env := range retained {
		box.order = append(box.order, env.ID)
		box.byID[env.ID] = env
		if env.DedupeKey != "" {
			if _, ok := box.byDedupe[env.DedupeKey]; !ok {
				box.byDedupe[env.DedupeKey] = env.ID
			}
		}
	}
	box.boxRebuildIndex()
	box.logLines = int64(len(retained) + 1)
	box.logBytes = int64(len(buf))
	box.eventsSinceCompact = 0
	box.terminalSincePrune = 0
	// corrupt 计数保留到重启：启动压实发生在对账读计数
	// 之前，清零会吞掉损坏行明示（对账报告口径不变）。
	log.Printf("信箱压实完成 bot=%d 保留 %d 封丢弃 %d 封，旧日志留 %s",
		botID, len(retained), dropped, bak)
	return true, nil
}

// maybePruneMailboxLocked 运行期内存淘汰：终态积累到阈
// 值时按保留谓词裁剪内存；淘汰后日志仍超行数阈值顺带
// 压实（保留集已算过，重写量级小）。调用方持 mailboxMu，
// 在事件折进内存后调用——被裁的只有过期终态，不影响
// 在途 claim/ack（claimed/pending 永不裁）。
func (a *App) maybePruneMailboxLocked(botID int, box *mailboxBox) {
	if box.terminalSincePrune < mailboxPruneTerminal ||
		box.nAcked+box.nDead <= mailboxPruneTerminal {
		return
	}
	box.terminalSincePrune = 0
	now := a.now()
	kept := box.order[:0]
	dropped := 0
	for _, id := range box.order {
		env := box.byID[id]
		if env == nil || mailboxRetainEnv(env, now) {
			kept = append(kept, id)
			continue
		}
		dropped++
		delete(box.byID, id)
		if env.DedupeKey != "" && box.byDedupe[env.DedupeKey] == id {
			delete(box.byDedupe, env.DedupeKey)
		}
	}
	if dropped == 0 {
		return
	}
	box.order = kept
	// dedupe 映射按保留集重建（被裁首封同键后封仍可去重）。
	box.byDedupe = map[string]string{}
	for _, id := range box.order {
		if env := box.byID[id]; env != nil && env.DedupeKey != "" {
			if _, ok := box.byDedupe[env.DedupeKey]; !ok {
				box.byDedupe[env.DedupeKey] = id
			}
		}
	}
	box.boxRebuildIndex()
	if a.mailboxLive && box.logLines > mailboxCompactLines {
		if _, err := a.compactMailboxLocked(botID, box, false); err != nil {
			log.Printf("信箱运行期压实失败，退化为不压实（不影响执行）: %v", err)
		}
	}
}
