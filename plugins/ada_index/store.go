package adaindex

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

// 缓存持久化：data-dir 下按 root 路径 hash 分目录。
//   - base.gob：基线层整体 gob，原子写（临时文件 + fsync + rename）；
//   - delta.log：delta 日志，长度前缀 gob 帧追加写，每批 fsync，
//     进程被 Kill 后重放即可恢复到最后一批完整记录，尾部半帧丢弃；
//   - meta.json：root 原文等调试信息。
//
// 压实顺序：先原子写新基线，再原子重写日志为剩余 delta。中间崩溃
// 时旧日志重放到新基线上是幂等的（同内容覆盖/墓碑），不丢不重。

const storeVersion = 1

type baseData struct {
	Version    int
	Root       string
	Generation uint64
	ModelID    string
	Files      map[string]fileState
	Chunks     map[string][]*chunk
}

type journalRecord struct {
	Generation uint64
	ModelID    string
	Entries    []*deltaEntry
}

// storeDirFor 返回某 root 的缓存目录（dataDir/<root hash 前 16 位>）。
func storeDirFor(dataDir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(dataDir, hex.EncodeToString(sum[:])[:16])
}

// loadCache 读基线 + 重放日志。任何损坏都降级为空缓存（全量重建），
// 只返回日志说明，不让索引进程因缓存损坏起不来。
func loadCache(dir, root string) (base *layer, delta map[string]*deltaEntry, generation uint64, modelID string, note string) {
	base = newLayer()
	delta = map[string]*deltaEntry{}
	raw, err := os.ReadFile(filepath.Join(dir, "base.gob"))
	if err == nil {
		var bd baseData
		if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&bd); err != nil {
			note = "基线缓存损坏，已丢弃重建: " + err.Error()
		} else if bd.Version != storeVersion || bd.Root != root {
			note = "基线缓存版本/root 不符，已丢弃重建"
		} else {
			if bd.Files != nil {
				base.Files = bd.Files
			}
			if bd.Chunks != nil {
				base.Chunks = bd.Chunks
			}
			generation = bd.Generation
			modelID = bd.ModelID
		}
	}
	jf, err := os.Open(filepath.Join(dir, "delta.log"))
	if err != nil {
		return base, delta, generation, modelID, note
	}
	defer jf.Close()
	for {
		var lenBuf [4]byte
		if _, err := io.ReadFull(jf, lenBuf[:]); err != nil {
			break // 正常 EOF 或尾部半帧
		}
		n := binary.LittleEndian.Uint32(lenBuf[:])
		if n == 0 || n > 256<<20 {
			break // 损坏帧，之后不可信
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(jf, buf); err != nil {
			break // Kill 写一半的帧丢弃
		}
		var rec journalRecord
		if err := gob.NewDecoder(bytes.NewReader(buf)).Decode(&rec); err != nil {
			break
		}
		for _, e := range rec.Entries {
			delta[e.Path] = e
		}
		if rec.Generation > generation {
			generation = rec.Generation
		}
		if rec.ModelID != "" {
			modelID = rec.ModelID
		}
	}
	return base, delta, generation, modelID, note
}

// appendJournal 追加一批 delta 记录并 fsync。Entries 可空（仅落
// 模型指纹标记）。调用方须持有工作区锁，保证与压实日志重写互斥。
func appendJournal(dir string, rec journalRecord) error {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(rec); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "delta.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(buf.Len()))
	if _, err := f.Write(lenBuf[:]); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeBase 原子写基线文件。
func writeBase(dir string, bd baseData) error {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(bd); err != nil {
		return err
	}
	return atomicWrite(filepath.Join(dir, "base.gob"), buf.Bytes())
}

// rewriteJournal 原子重写日志为给定剩余 delta（压实后调用）。
func rewriteJournal(dir string, generation uint64, modelID string, entries []*deltaEntry) error {
	path := filepath.Join(dir, "delta.log")
	if len(entries) == 0 {
		return atomicWrite(path, nil)
	}
	var buf bytes.Buffer
	rec := journalRecord{Generation: generation, ModelID: modelID, Entries: entries}
	var frame bytes.Buffer
	if err := gob.NewEncoder(&frame).Encode(rec); err != nil {
		return err
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(frame.Len()))
	buf.Write(lenBuf[:])
	buf.Write(frame.Bytes())
	return atomicWrite(path, buf.Bytes())
}

// atomicWrite 写临时文件、fsync、rename 覆盖，目录 fsync 尽力而为
// （Windows 不支持目录 fsync，忽略错误）。
func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// cacheDirBytes 统计缓存目录内普通文件总字节数。目录内只有基线、
// 日志、meta 与原子写临时文件等固定少数文件，status 轮询时现算
// 一次 ReadDir 的成本远低于一轮目录扫描，且不引入节流缓存的
// 过期窗口；目录不存在或读失败返回 0（重建清缓存的瞬间即如此）。
func cacheDirBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

// cacheUpdatedAt 以基线/日志文件 mtime 的较新者近似缓存最近更新
// 时刻，温启动时填充 updatedAt；两者都不存在返回零值。meta.json
// 每次打开都会重写，不计入，否则 updatedAt 恒为打开时刻。
func cacheUpdatedAt(dir string) time.Time {
	var latest time.Time
	for _, name := range []string{"base.gob", "delta.log"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		}
	}
	return latest
}

// writeMeta 写调试元信息，失败忽略。
func writeMeta(dir, root string) {
	raw, _ := json.MarshalIndent(map[string]string{"root": root}, "", "  ")
	_ = atomicWrite(filepath.Join(dir, "meta.json"), raw)
}
