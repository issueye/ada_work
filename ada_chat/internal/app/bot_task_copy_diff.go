package app

// 副本应用前的 diff.patch 生成：源当前内容 -> 副本内容的 unified diff。
//
// 已应用文件在写回前源==基线，所以 diff 就是本次改动；冲突文件是源 vs
// 副本两方对比（基线只有哈希没有原文，做不了三方）。文件头标注判定状态
// applied/conflict/out-of-scope。文本才生成行级 diff；二进制只记大小
// 变化；单文件与总大小都有上限，超限写省略说明，不截断冒充完整。

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	copyDiffStatusApplied    = "applied"
	copyDiffStatusConflict   = "conflict"
	copyDiffStatusOutOfScope = "out-of-scope"

	// 单文件任一侧超过这个大小就不读内容生成 diff。
	maxCopyDiffFileBytes = 1 << 20
	// diff.patch 总大小上限；超出的文件整段省略并在末尾注明。
	maxCopyDiffTotalBytes = 2 << 20
	// 单文件任一侧行数上限。
	maxCopyDiffLines = 10000
	// LCS DP 的格子预算；超预算退回整段替换（删光+加光），不做无界 DP。
	copyDiffDPBudget = 1000000
	copyDiffContext  = 3
)

// buildBotTaskCopyDiff 为全部待呈现的改动生成 diff 文本、每文件统计行与
// 总统计（"+120 -30"）。已应用（源与副本已一致）与未改的路径不进 diff；
// 全部路径都不需要呈现时返回空文本。
func buildBotTaskCopyDiff(srcRoot, copyRoot string, items []*copyApplyItem) (string, []string, string) {
	var sections []*copyApplyItem
	for _, item := range items {
		if !item.changed || item.mergedIntoRename || item.status == "" {
			continue
		}
		sections = append(sections, item)
	}
	if len(sections) == 0 {
		return "", nil, ""
	}
	// items 已按路径排序；重命名条目按旧路径排，和 ChangedFiles 一致。
	sort.SliceStable(sections, func(i, j int) bool {
		return copyDiffSortKey(sections[i]) < copyDiffSortKey(sections[j])
	})
	var b strings.Builder
	var stats []string
	totalAdded, totalRemoved, omitted := 0, 0, 0
	for _, item := range sections {
		section, stat, added, removed := copyDiffSection(srcRoot, copyRoot, item)
		if len(section) > maxCopyDiffTotalBytes {
			// 单段就超过总上限（两侧各近 1MiB 且整篇改动）：整段省略并
			// 明示，不截断冒充完整 diff。
			section = copyDiffOmittedSection(item)
			stat = copyDiffStatName(item) + "（diff 省略）"
			added, removed = 0, 0
			omitted++
			stats = append(stats, stat)
			b.WriteString(section)
			continue
		}
		stats = append(stats, stat)
		if b.Len() > 0 && b.Len()+len(section) > maxCopyDiffTotalBytes {
			omitted++
			continue
		}
		b.WriteString(section)
		totalAdded += added
		totalRemoved += removed
	}
	if omitted > 0 {
		fmt.Fprintf(&b, "# 省略 %d 个文件的 diff（总大小上限 %d MiB）\n",
			omitted, maxCopyDiffTotalBytes>>20)
	}
	diffStat := fmt.Sprintf("+%d -%d", totalAdded, totalRemoved)
	if omitted > 0 {
		diffStat += "（部分）"
	}
	return b.String(), stats, diffStat
}

func copyDiffStatName(item *copyApplyItem) string {
	if item.renameFrom != "" {
		return item.renameFrom + " -> " + item.rel
	}
	return item.rel
}

// copyDiffOmittedSection 是单段 diff 超过总上限时的省略段：保留文件头与
// 状态，正文整段省略并明示。
func copyDiffOmittedSection(item *copyApplyItem) string {
	oldRel := item.rel
	if item.renameFrom != "" {
		oldRel = item.renameFrom
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", oldRel, item.rel)
	fmt.Fprintf(&b, "# status: %s\n", item.status)
	if item.renameFrom != "" {
		fmt.Fprintf(&b, "# rename: %s -> %s\n", item.renameFrom, item.rel)
	}
	b.WriteString("# diff 过大，整段省略\n")
	return b.String()
}

func copyDiffSortKey(item *copyApplyItem) string {
	if item.renameFrom != "" {
		return item.renameFrom
	}
	return item.rel
}

// copyDiffSection 生成一个文件的 diff 段与统计行。
func copyDiffSection(srcRoot, copyRoot string, item *copyApplyItem) (string, string, int, int) {
	oldRel := item.rel
	if item.renameFrom != "" {
		oldRel = item.renameFrom
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", oldRel, item.rel)
	fmt.Fprintf(&b, "# status: %s\n", item.status)
	statName := copyDiffStatName(item)
	if item.renameFrom != "" {
		fmt.Fprintf(&b, "# rename: %s -> %s\n", item.renameFrom, item.rel)
	}
	if item.renameNote != "" {
		fmt.Fprintf(&b, "# %s\n", item.renameNote)
	}
	if item.copyProbe.state == fileUnreadable {
		b.WriteString("# 副本文件读不出来，无法生成 diff\n")
		return b.String(), statName + "（读不出来）", 0, 0
	}

	oldContent, oldSize, oldNote := readCopyDiffSide(filepath.Join(srcRoot, filepath.FromSlash(oldRel)))
	newContent, newSize, newNote := readCopyDiffSide(filepath.Join(copyRoot, filepath.FromSlash(item.rel)))
	if oldNote != "" || newNote != "" {
		note := oldNote
		if note == "" {
			note = newNote
		}
		fmt.Fprintf(&b, "# %s，diff 省略（%d -> %d bytes）\n", note, oldSize, newSize)
		return b.String(), fmt.Sprintf("%s（diff 省略，%d -> %d bytes）", statName, oldSize, newSize), 0, 0
	}
	if isBinaryContent(oldContent) || isBinaryContent(newContent) {
		fmt.Fprintf(&b, "Binary files a/%s and b/%s differ (%d -> %d bytes)\n",
			oldRel, item.rel, oldSize, newSize)
		return b.String(), fmt.Sprintf("%s (binary, %d -> %d bytes)", statName, oldSize, newSize), 0, 0
	}
	if item.renameFrom != "" && bytes.Equal(oldContent, newContent) {
		b.WriteString("similarity index 100%\n")
		fmt.Fprintf(&b, "rename from %s\nrename to %s\n", item.renameFrom, item.rel)
		return b.String(), statName + "（rename）", 0, 0
	}

	oldLines, oldNoNL := splitDiffLines(oldContent)
	newLines, newNoNL := splitDiffLines(newContent)
	if len(oldLines) > maxCopyDiffLines || len(newLines) > maxCopyDiffLines {
		fmt.Fprintf(&b, "# 行数过多，diff 省略（%d -> %d 行）\n", len(oldLines), len(newLines))
		return b.String(), fmt.Sprintf("%s（diff 省略，%d -> %d 行）", statName, len(oldLines), len(newLines)), 0, 0
	}
	ops := diffLineOps(oldLines, newLines)
	added, removed := 0, 0
	for _, op := range ops {
		switch op.kind {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	if item.renameFrom != "" {
		fmt.Fprintf(&b, "rename from %s\nrename to %s\n", item.renameFrom, item.rel)
	}
	oldLabel, newLabel := "a/"+oldRel, "b/"+item.rel
	if oldContent == nil {
		oldLabel = "/dev/null"
	}
	if newContent == nil {
		newLabel = "/dev/null"
	}
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldLabel, newLabel)
	b.WriteString(renderDiffHunks(ops, len(oldLines), len(newLines), oldNoNL, newNoNL))
	return b.String(), fmt.Sprintf("%s (+%d -%d)", statName, added, removed), added, removed
}

// readCopyDiffSide 读 diff 一侧的内容。文件不存在返回 nil 内容（新增/删除
// 的空侧）；过大或读不出来返回说明，调用方整段省略。size 始终是真实大小
// （不存在为 0）。
func readCopyDiffSide(path string) (content []byte, size int64, note string) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, ""
		}
		return nil, 0, "文件读不出来"
	}
	if !info.Mode().IsRegular() {
		return nil, info.Size(), "不是普通文件"
	}
	size = info.Size()
	if size > maxCopyDiffFileBytes {
		return nil, size, "文件过大"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, size, "文件读不出来"
	}
	return data, size, ""
}

func isBinaryContent(content []byte) bool {
	if len(content) > 8000 {
		content = content[:8000]
	}
	return bytes.IndexByte(content, 0) >= 0
}

// splitDiffLines 按 \n 切行；结尾换行不产生额外空行。noNL 表示文件非空
// 且不以换行结尾（diff 里要标 "\ No newline at end of file"）。
func splitDiffLines(content []byte) (lines []string, noNL bool) {
	if len(content) == 0 {
		return nil, false
	}
	text := string(content)
	noNL = !strings.HasSuffix(text, "\n")
	lines = strings.Split(text, "\n")
	if !noNL {
		lines = lines[:len(lines)-1]
	}
	return lines, noNL
}

type copyDiffOp struct {
	kind  byte // ' ' 上下文、'+' 新增、'-' 删除
	text  string
	oldNo int // 1 起；'+' 时为 0
	newNo int // 1 起；'-' 时为 0
}

// diffLineOps 计算行级 diff：先剥公共前后缀缩小规模，中间做 LCS DP；
// DP 超预算时整段替换。结果顺序即文件顺序。
func diffLineOps(oldLines, newLines []string) []copyDiffOp {
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) &&
		oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	var ops []copyDiffOp
	for i := 0; i < prefix; i++ {
		ops = append(ops, copyDiffOp{kind: ' ', text: oldLines[i], oldNo: i + 1, newNo: i + 1})
	}
	oldMid := oldLines[prefix : len(oldLines)-suffix]
	newMid := newLines[prefix : len(newLines)-suffix]
	ops = append(ops, diffMiddleOps(oldMid, newMid, prefix)...)
	for i := 0; i < suffix; i++ {
		oldIdx := len(oldLines) - suffix + i
		newIdx := len(newLines) - suffix + i
		ops = append(ops, copyDiffOp{kind: ' ', text: oldLines[oldIdx], oldNo: oldIdx + 1, newNo: newIdx + 1})
	}
	return ops
}

func diffMiddleOps(oldMid, newMid []string, offset int) []copyDiffOp {
	var ops []copyDiffOp
	if len(oldMid) == 0 || len(newMid) == 0 || len(oldMid)*len(newMid) > copyDiffDPBudget {
		for i, line := range oldMid {
			ops = append(ops, copyDiffOp{kind: '-', text: line, oldNo: offset + i + 1})
		}
		for j, line := range newMid {
			ops = append(ops, copyDiffOp{kind: '+', text: line, newNo: offset + j + 1})
		}
		return ops
	}
	// lcs[i][j] = oldMid[i:] 与 newMid[j:] 的最长公共子序列长度。
	m, n := len(oldMid), len(newMid)
	lcs := make([][]int32, m+1)
	for i := range lcs {
		lcs[i] = make([]int32, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldMid[i] == newMid[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < m && j < n {
		switch {
		case oldMid[i] == newMid[j]:
			ops = append(ops, copyDiffOp{kind: ' ', text: oldMid[i], oldNo: offset + i + 1, newNo: offset + j + 1})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, copyDiffOp{kind: '-', text: oldMid[i], oldNo: offset + i + 1})
			i++
		default:
			ops = append(ops, copyDiffOp{kind: '+', text: newMid[j], newNo: offset + j + 1})
			j++
		}
	}
	for ; i < m; i++ {
		ops = append(ops, copyDiffOp{kind: '-', text: oldMid[i], oldNo: offset + i + 1})
	}
	for ; j < n; j++ {
		ops = append(ops, copyDiffOp{kind: '+', text: newMid[j], newNo: offset + j + 1})
	}
	return ops
}

// renderDiffHunks 把 ops 按上下文行数切成 hunks 输出。没有增删时返回空。
func renderDiffHunks(ops []copyDiffOp, oldTotal, newTotal int, oldNoNL, newNoNL bool) string {
	// 找每个 hunk 的 [start,end) 区间：改动行前后各带 copyDiffContext 行
	// 上下文，相邻区间重叠或相接时合并。
	type span struct{ start, end int }
	var spans []span
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		start := i - copyDiffContext
		if start < 0 {
			start = 0
		}
		end := i + copyDiffContext + 1
		if end > len(ops) {
			end = len(ops)
		}
		if len(spans) > 0 && start <= spans[len(spans)-1].end {
			if end > spans[len(spans)-1].end {
				spans[len(spans)-1].end = end
			}
			continue
		}
		spans = append(spans, span{start: start, end: end})
	}
	var b strings.Builder
	for _, sp := range spans {
		oldStart, oldCount, newStart, newCount := 0, 0, 0, 0
		for _, op := range ops[sp.start:sp.end] {
			if op.kind != '+' {
				if oldStart == 0 {
					oldStart = op.oldNo
				}
				oldCount++
			}
			if op.kind != '-' {
				if newStart == 0 {
					newStart = op.newNo
				}
				newCount++
			}
		}
		// 纯新增/纯删除的 hunk 起始行按 git 惯例指向前一行。
		if oldCount == 0 {
			oldStart = newStart - 1
			if oldStart < 0 {
				oldStart = 0
			}
		}
		if newCount == 0 {
			newStart = oldStart - 1
			if newStart < 0 {
				newStart = 0
			}
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, op := range ops[sp.start:sp.end] {
			b.WriteByte(op.kind)
			b.WriteString(op.text)
			b.WriteByte('\n')
			if (op.kind == '-' || op.kind == ' ') && op.oldNo == oldTotal && oldNoNL {
				b.WriteString("\\ No newline at end of file\n")
			} else if (op.kind == '+' || op.kind == ' ') && op.newNo == newTotal && newNoNL {
				b.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	return b.String()
}
