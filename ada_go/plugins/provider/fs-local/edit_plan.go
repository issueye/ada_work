package fslocal

import (
	"fmt"
	"strings"
)

// editPlan 决定实际匹配用的 old/new:先原样命中;未命中时自动做
// 换行归一——文件 CRLF 而 old 是 LF(或反之)时转换 old/new 匹配,
// 写回保持文件原换行,不要求模型发 \r\n;old 含字面转义
// (\r\n/\t 写成了两个字符)时还原后匹配。混合换行文件按命中
// 的那一种转换并在 note 明示。返回命中数 0 表示仍未命中。
func editPlan(text, old, newText string) (oldUse, newUse, note string, count int) {
	toLF := func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
	toCRLF := func(s string) string { return strings.ReplaceAll(toLF(s), "\n", "\r\n") }
	crlf := strings.Count(text, "\r\n")
	loneLF := strings.Count(toLF(text), "\n") - crlf
	mixed := crlf > 0 && loneLF > 0
	if n := strings.Count(text, old); n > 0 {
		if mixed {
			return old, newText, "文件是混合换行(CRLF+LF),本次原样命中该处,写回保持该处换行;其余行不动", n
		}
		return old, newText, "", n
	}
	type attempt struct{ old, new, note string }
	var attempts []attempt
	if crlf > 0 {
		n := "文件是 CRLF,已自动把 old/new 的 LF 换行转换为 CRLF 匹配,写回保持 CRLF"
		if mixed {
			n = "文件是混合换行(CRLF+LF),已按 CRLF 转换 old/new 命中该处,写回保持该处换行;其余行不动"
		}
		attempts = append(attempts, attempt{toCRLF(old), toCRLF(newText), n})
	}
	if loneLF > 0 || crlf == 0 {
		n := "文件是 LF,已自动去掉 old/new 里的 \\r 匹配,写回保持 LF"
		if mixed {
			n = "文件是混合换行(CRLF+LF),已按 LF 转换 old/new 命中该处,写回保持该处换行;其余行不动"
		}
		attempts = append(attempts, attempt{toLF(old), toLF(newText), n})
	}
	// 字面转义:模型把换行/制表写成 \r\n、\t 两个字符。
	if strings.Contains(old, `\r`) || strings.Contains(old, `\n`) || strings.Contains(old, `\t`) {
		unescape := func(s string) string {
			r := strings.NewReplacer(`\r\n`, "\r\n", `\n`, "\n", `\r`, "\r", `\t`, "\t")
			return r.Replace(s)
		}
		uo, un := unescape(old), unescape(newText)
		attempts = append(attempts, attempt{uo, un, "old 含字面转义(\\r\\n/\\t),已还原为真实换行/制表匹配"})
		if crlf > 0 {
			attempts = append(attempts, attempt{toCRLF(uo), toCRLF(un), "old 含字面转义且文件是 CRLF,已还原转义并转换换行匹配,写回保持 CRLF"})
		}
	}
	for _, a := range attempts {
		if a.old == old {
			continue
		}
		if n := strings.Count(text, a.old); n > 0 {
			return a.old, a.new, a.note, n
		}
	}
	return old, newText, "", 0
}

// editMissHint 给未命中一个可操作的原因:相近行位置与原文片段,
// 模型可直接按片段重发,不必整文件重读。换行差异已由 editPlan
// 自动归一,走到这里说明内容本身对不上。
func editMissHint(text, old string) string {
	base := "fs-local: 未命中待替换内容(换行 CRLF/LF 已自动归一,不是换行问题)"
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, probeLine := range strings.Split(old, "\n") {
		probe := strings.TrimSpace(probeLine)
		if probe == "" {
			continue
		}
		for i, line := range lines {
			t := strings.TrimSpace(line)
			if t == "" {
				continue
			}
			if strings.Contains(t, probe) || strings.Contains(probe, t) || commonPrefixRunes(t, probe) >= 8 {
				lo := max(0, i-1)
				hi := min(len(lines), i+3)
				var sb strings.Builder
				for j := lo; j < hi; j++ {
					fmt.Fprintf(&sb, "\n%d: %s", j+1, clipRunes(lines[j], 200))
				}
				return fmt.Sprintf("%s:第 %d 行附近原文如下(行号: 原文),请按原文逐字重发 old:%s", base, i+1, sb.String())
			}
		}
	}
	return base + ":old 的各行在文件中都找不到相近内容;请先 read_file 核对路径与原文,不要原样重试"
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
