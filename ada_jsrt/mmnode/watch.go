// 本文件是 `mmnode --watch` 的实现(ADR 0029):ticker 驱动的 mtime 采样,变更后整进程重跑。
//
// 为什么不用原生 watcher 或 fsnotify:三套平台代码/一条新依赖,换来的只是「少等 200 ms」;
// 而 `--watch` 只是本地开发体验项(ADR 0029 §2)。采样等待的对象是文件系统的外部事件,
// 没有事件源时定时采样是唯一实现 —— 该 ADR 记录了这个例外,复议 2027-03-31。
package mmnode

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/issueye/ada_jsrt/compile"
)

// 采样间隔的默认值与上下限。
const (
	// DefaultWatchInterval 是默认采样间隔。
	DefaultWatchInterval = 200 * time.Millisecond
	// minWatchInterval/maxWatchInterval 是 `--watch-interval` 的合法范围。
	minWatchInterval = 50 * time.Millisecond
	maxWatchInterval = 5 * time.Second
)

// fileStamp 是一个文件的采样快照:只看 (大小, 修改时间),不做内容哈希。
type fileStamp struct {
	exists bool
	size   int64
	modNs  int64
}

// WaitForSourceChange 等到 rels 里任一文件变化,或 ctx 结束。
//
// rels 是相对 Root 的路径(`/` 分隔);不存在的文件也算一种状态 —— 它出现就是一次变更
// (生成文件 `__mmnode_*` 不在 rels 里,所以不会自己触发)。
func WaitForSourceChange(ctx context.Context, opts Options, rels []string, interval time.Duration) error {
	root, err := absRoot(opts.Root)
	if err != nil {
		return err
	}
	interval = clampWatchInterval(interval)
	base := statFiles(root, rels)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if stampsChanged(base, statFiles(root, rels)) {
				return nil
			}
		}
	}
}

// WatchRun 跑一次或多次:opts.Watch 为真时,每次跑完等依赖图变化再跑,直到 ctx 结束。
//
// 返回最后一次运行的结果;ctx 取消(例如 Ctrl-C)时返回 ctx 的错误,由 CLI 映射成 130/143。
// 编译失败不退出(ADR 0029 §2 第 5 条):开发者改到能编译为止 —— 此时沿用上一次的文件清单,
// 首次就失败则只盯入口文件。
func WatchRun(ctx context.Context, opts Options) (Result, error) {
	rels := entryRels(opts)
	for {
		res, err := Run(ctx, opts)
		if res.Artifact != nil && len(res.Artifact.Files) > 0 {
			rels = artifactRels(res.Artifact)
		}
		if !opts.Watch {
			return res, err
		}
		if cerr := ctx.Err(); cerr != nil {
			return res, cerr
		}
		if werr := WaitForSourceChange(ctx, opts, rels, opts.WatchInterval); werr != nil {
			// ctx 结束:返回最后一次结果,并让调用方看到取消原因。
			return res, werr
		}
		if opts.OnRerun != nil {
			opts.OnRerun()
		}
	}
}

// clampWatchInterval 把间隔收进 [50ms, 5s];<=0 用默认值(ADR 0029 的上下限)。
func clampWatchInterval(interval time.Duration) time.Duration {
	if interval <= 0 {
		return DefaultWatchInterval
	}
	if interval < minWatchInterval {
		return minWatchInterval
	}
	if interval > maxWatchInterval {
		return maxWatchInterval
	}
	return interval
}

// statFiles 采样 rels 对应的宿主文件。
func statFiles(root string, rels []string) map[string]fileStamp {
	out := make(map[string]fileStamp, len(rels))
	for _, rel := range rels {
		stamp := fileStamp{}
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			stamp = fileStamp{exists: true, size: info.Size(), modNs: info.ModTime().UnixNano()}
		}
		out[rel] = stamp
	}
	return out
}

// stampsChanged 比较两份采样;新增/删除/大小或时间变化都算变更。
func stampsChanged(before, after map[string]fileStamp) bool {
	if len(before) != len(after) {
		return true
	}
	for name, b := range before {
		a, ok := after[name]
		if !ok || a != b {
			return true
		}
	}
	return false
}

// entryRels 返回「只盯入口」时的监听清单(首次编译就失败时的兜底)。
func entryRels(opts Options) []string {
	entry := strings.TrimSpace(opts.Entry)
	if entry == "" {
		return nil
	}
	if !filepath.IsAbs(entry) {
		return []string{filepath.ToSlash(filepath.Clean(entry))}
	}
	root, err := absRoot(opts.Root)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(root, entry)
	if err != nil {
		return nil
	}
	return []string{filepath.ToSlash(rel)}
}

// artifactRels 返回产物里**用户源码**的文件名单:生成文件(`__mmnode_*`,
// 含依赖 bundle 目录)不在磁盘上,盯它们只会白跑采样。有依赖时把
// package.json 一并盯住:声明变了产物就该重打(node_modules 本身不盯——
// 那是整棵树,采样成本与误报都不划算;装完依赖改一次源码或 package.json
// 即可触发)。
func artifactRels(art *compile.Artifact) []string {
	if art == nil {
		return nil
	}
	names := make([]string, 0, len(art.Files))
	for name := range art.Files {
		if name == globalsFile || name == entryFile || strings.HasPrefix(name, depsDir) {
			continue
		}
		names = append(names, name)
	}
	if len(art.Deps) > 0 {
		names = append(names, "package.json")
	}
	sort.Strings(names)
	return names
}
