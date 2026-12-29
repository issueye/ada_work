package app

// bot_discipline_sync.go 是批 R 旧机器人设定一键同步:批 L 之前建的
// 机器人 Instruction 里没有工具纪律段(或只有旧版),模板升级不会
// 自动进已建机器人。同步把当前 toolDiscipline 段拼进/替换进已有
// Instruction:幂等(已是最新不重复)、只动纪律段不动用户自写
// 内容、差异要点可预览(机器人编辑页行内确认,弹窗深度不增加)。

import (
	"fmt"
	"regexp"
	"strings"
)

// disciplineMarkers 是纪律段标题行:当前版与旧版(带监听表述)都认,
// 旧机器人同步时整段替换为当前版,不叠段。
var disciplineMarkers = []string{"工具纪律(行为契约):", "工具纪律(行为契约,监听会按此核对):"}

// DisciplineSyncPreview 是一次同步的预览:是否需要同步、差异要点。
type DisciplineSyncPreview struct {
	// Needed 为 false 表示已含当前纪律段,同步是幂等空操作。
	Needed bool
	// Points 是差异要点(新增/更新/移除哪几条),供行内预览。
	Points []string
}

// disciplineBlockSpan 定位 Instruction 里现有纪律段的字节区间
// [start,end):从标题行起到段后第一个空行(不含)或文末。纪律段
// 内部无空行(标题+编号条目连续),用户在段后另写的内容以空行
// 分隔时不会被吞;找不到返回 -1。
func disciplineBlockSpan(instruction string) (int, int) {
	idx := -1
	for _, marker := range disciplineMarkers {
		if at := strings.Index(instruction, marker); at >= 0 && (idx < 0 || at < idx) {
			idx = at
		}
	}
	if idx < 0 {
		return -1, -1
	}
	// 段首含标题行前的换行不重要,替换时保留段外原文。
	end := len(instruction)
	if blank := strings.Index(instruction[idx:], "\n\n"); blank >= 0 {
		end = idx + blank
	}
	return idx, end
}

// disciplineItemRe 认编号条目行:「1. 标题:」与子编号
// 「4.1 标题:」都认,序号保留 4.1/4.2 不与第 4 条互相覆盖
// ——否则只改 4.1 时预览差异要点点不出是哪条变了。
var disciplineItemRe = regexp.MustCompile(`(?m)^(\d+(?:\.\d+)?)(?:\.\s*|\s+)([^:：\n]+)[:：]`)

// disciplineItems 解析纪律段编号条目:序号 -> 「标题:全文」。
func disciplineItems(block string) map[string]string {
	locs := disciplineItemRe.FindAllStringSubmatchIndex(block, -1)
	out := map[string]string{}
	for i, loc := range locs {
		num := block[loc[2]:loc[3]]
		end := len(block)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		out[num] = strings.TrimSpace(block[loc[0]:end])
	}
	return out
}

func disciplineItemTitle(item string) string {
	if m := disciplineItemRe.FindStringSubmatch(item); m != nil {
		return strings.TrimSpace(m[2])
	}
	return item
}

// PreviewToolDisciplineSync 计算把当前纪律段同步进 instruction 的
// 差异要点,不改原文。
func PreviewToolDisciplineSync(instruction string) DisciplineSyncPreview {
	current := strings.TrimSpace(toolDiscipline)
	start, end := disciplineBlockSpan(instruction)
	if start < 0 {
		var points []string
		for num, item := range disciplineItems(current) {
			points = append(points, fmt.Sprintf("新增第 %s 条:%s", num, disciplineItemTitle(item)))
		}
		sortDisciplinePoints(points)
		return DisciplineSyncPreview{Needed: true, Points: append([]string{"当前设定没有工具纪律段,将整段追加到末尾"}, points...)}
	}
	existing := strings.TrimSpace(instruction[start:end])
	if existing == current {
		return DisciplineSyncPreview{Needed: false, Points: []string{"已是当前工具纪律,无需同步"}}
	}
	oldItems, newItems := disciplineItems(existing), disciplineItems(current)
	var points []string
	for num, item := range newItems {
		old, ok := oldItems[num]
		switch {
		case !ok:
			points = append(points, fmt.Sprintf("新增第 %s 条:%s", num, disciplineItemTitle(item)))
		case old != item:
			points = append(points, fmt.Sprintf("更新第 %s 条:%s", num, disciplineItemTitle(item)))
		}
	}
	for num, item := range oldItems {
		if _, ok := newItems[num]; !ok {
			points = append(points, fmt.Sprintf("移除旧第 %s 条:%s", num, disciplineItemTitle(item)))
		}
	}
	if len(points) == 0 {
		points = append(points, "纪律段文字有差异,将整段替换为当前版")
	}
	sortDisciplinePoints(points)
	return DisciplineSyncPreview{Needed: true, Points: points}
}

func sortDisciplinePoints(points []string) {
	// 按条目序号排序(要点形如「新增第 4 条:…」),无序号的排最前。
	num := func(s string) float64 {
		var n float64
		if _, err := fmt.Sscanf(s[strings.Index(s, "第")+len("第"):], "%g", &n); err == nil {
			return n
		}
		return 0
	}
	for i := 1; i < len(points); i++ {
		for j := i; j > 0 && num(points[j]) < num(points[j-1]); j-- {
			points[j], points[j-1] = points[j-1], points[j]
		}
	}
}

// SyncToolDiscipline 把当前工具纪律段同步进 instruction 并返回新
// 文本;已是最新时原样返回(幂等,重复同步不叠段)。只替换/追加
// 纪律段,段外用户自写内容原样保留。
func SyncToolDiscipline(instruction string) string {
	current := strings.TrimSpace(toolDiscipline)
	start, end := disciplineBlockSpan(instruction)
	if start < 0 {
		base := strings.TrimRight(instruction, " \t\r\n")
		if base == "" {
			return current
		}
		return base + "\n\n" + current
	}
	if strings.TrimSpace(instruction[start:end]) == current {
		return instruction
	}
	return instruction[:start] + current + instruction[end:]
}
