package adaindex

import (
	"context"
	"sort"
	"time"
)

// 实时增量：stat 轮询 400ms + 150ms 防抖 + hash 确认（不用
// fsnotify）；delta 压实：超基线约 5% 或空闲后台合并成新基线。

// ---- 轮询增量 ----

// diffScan 对照扫描与合并视图，算出待处理路径（新增/stat 变化/删除）。
func (ws *workspace) diffScan(scan map[string]scannedFile) []buildItem {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	merged := map[string]fileState{}
	for p, st := range ws.base.Files {
		if _, overridden := ws.delta[p]; !overridden {
			merged[p] = st
		}
	}
	for p, e := range ws.delta {
		if !e.Deleted {
			merged[p] = e.State
		}
	}
	var items []buildItem
	for rel, sf := range scan {
		if mark, ok := ws.skipped[rel]; ok && mark == sf {
			continue
		}
		if mark, ok := ws.failed[rel]; ok && mark == sf && mark.modTime != 0 {
			continue
		}
		st, exists := merged[rel]
		if !exists || st.Size != sf.size || st.ModTime != sf.modTime {
			items = append(items, buildItem{rel: rel, checkExclude: true})
		}
	}
	for rel := range merged {
		if _, ok := scan[rel]; !ok {
			items = append(items, buildItem{rel: rel, checkExclude: true})
		}
	}
	// 清理已不存在的跳过/失败标记。
	for rel := range ws.skipped {
		if _, ok := scan[rel]; !ok {
			if _, indexed := merged[rel]; !indexed {
				delete(ws.skipped, rel)
			}
		}
	}
	for rel := range ws.failed {
		if _, ok := scan[rel]; !ok {
			if _, indexed := merged[rel]; !indexed {
				delete(ws.failed, rel)
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	return items
}

// runWatch stat 轮询 + 防抖 + hash 确认的实时增量。
func (ws *workspace) runWatch() {
	defer ws.wg.Done()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ws.stop:
			return
		case <-ws.stopWatch:
			return
		case <-ticker.C:
		}
		ws.mu.RLock()
		building := ws.building
		ws.mu.RUnlock()
		if building {
			continue // 构建期变更由构建后首轮轮询兜底捕获
		}
		items := ws.diffScan(scanRoot(ws.root))
		if len(items) == 0 {
			ws.maybeCompact(true)
			continue
		}
		ws.mu.Lock()
		ws.watchPending = len(items)
		ws.mu.Unlock()
		// 防抖：等写入稳定后重新扫描再处理。
		select {
		case <-ws.stop:
			return
		case <-ws.stopWatch:
			return
		case <-time.After(debounceDelay):
		}
		items = ws.diffScan(scanRoot(ws.root))
		if len(items) > 0 {
			changed := ws.applyOutcomes(ws.processMany(context.Background(), items))
			ws.mu.Lock()
			ws.watchPending = 0
			ws.mu.Unlock()
			if changed > 0 {
				ws.emitChanged()
			}
		} else {
			ws.mu.Lock()
			ws.watchPending = 0
			ws.mu.Unlock()
		}
		ws.maybeCompact(false)
	}
}

// ---- 压实 ----

// maybeCompact 按阈值触发后台压实：delta 超基线约 5%（至少 16 条），
// 或空闲超过 idleCompactWait 且 delta 非空。
func (ws *workspace) maybeCompact(idleCheck bool) {
	ws.mu.RLock()
	deltaLen := len(ws.delta)
	threshold := len(ws.base.Files) / 20
	if threshold < 16 {
		threshold = 16
	}
	should := deltaLen > 0 && !ws.compacting && !ws.building &&
		(deltaLen > threshold || (idleCheck && time.Since(ws.lastChange) > idleCompactWait))
	ws.mu.RUnlock()
	if !should {
		return
	}
	select {
	case <-ws.stop:
		return
	default:
	}
	ws.wg.Add(1)
	go func() {
		defer ws.wg.Done()
		ws.compact()
	}()
}

// compact 把 base+delta 合并写成新基线，日志重写为剩余 delta。
// 全程持 maintMu：与日志追加、重建清缓存串行化，避免压实把已清
// 的旧缓存写回，或日志追加被压实重写覆盖。
func (ws *workspace) compact() {
	ws.maintMu.Lock()
	defer ws.maintMu.Unlock()
	ws.mu.Lock()
	if ws.compacting || len(ws.delta) == 0 {
		ws.mu.Unlock()
		return
	}
	ws.compacting = true
	captured := make(map[string]*deltaEntry, len(ws.delta))
	for p, e := range ws.delta {
		captured[p] = e
	}
	base, generation, modelID := ws.base, ws.generation, ws.modelID
	ws.mu.Unlock()

	merged := mergeLayer(base, captured)
	err := writeBase(ws.storeDir, baseData{
		Version: storeVersion, Root: ws.root,
		Generation: generation, ModelID: modelID,
		Files: merged.Files, Chunks: merged.Chunks,
	})

	ws.mu.Lock()
	defer ws.mu.Unlock()
	ws.compacting = false
	if err != nil {
		ws.engine.logf("%s 压实写基线失败（delta 日志仍在）: %v", ws.root, err)
		return
	}
	ws.base = merged
	for p, e := range captured {
		if ws.delta[p] == e {
			delete(ws.delta, p)
		}
	}
	ws.version++
	remaining := make([]*deltaEntry, 0, len(ws.delta))
	for _, e := range ws.delta {
		remaining = append(remaining, e)
	}
	if err := rewriteJournal(ws.storeDir, ws.generation, ws.modelID, remaining); err != nil {
		ws.engine.logf("%s 压实重写日志失败: %v", ws.root, err)
	}
}

func mergeLayer(base *layer, delta map[string]*deltaEntry) *layer {
	merged := newLayer()
	for p, st := range base.Files {
		if _, overridden := delta[p]; !overridden {
			merged.Files[p] = st
			merged.Chunks[p] = base.Chunks[p]
		}
	}
	for p, e := range delta {
		if !e.Deleted {
			merged.Files[p] = e.State
			merged.Chunks[p] = e.Chunks
		}
	}
	return merged
}
