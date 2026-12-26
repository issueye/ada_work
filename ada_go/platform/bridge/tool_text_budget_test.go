package bridge_test

// 工具结果的「模型侧预算」:读大文件按行分页、搜索命中只给片段。
//
// 两者守的是同一件事:单次工具调用不能把任意大的正文写进会话——它会跟着
// 之后每一轮请求一起重发,把前缀缓存的命中率拖下来(docs/prompt-cache.md)。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func invokeText(reg *tools.Registry, t *testing.T, name string, args map[string]any) string {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: name, Args: data})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	if res.Status != tools.StatusOK {
		t.Fatalf("%s 状态异常: %+v", name, res)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s 内容块数量异常: %+v", name, res.Content)
	}
	return res.Content[0].Text
}

// TestReadFilePaging 守住大文件默认有界、并且能用 startLine 按行读完。
func TestReadFilePaging(t *testing.T) {
	dir := t.TempDir()
	reg := mountTextHelper(t, dir, true)

	// 3000 行 × 约 25 字节 ≈ 75 KB:一次读完会超过单次封顶,必须靠分页。
	var b strings.Builder
	for i := 1; i <= 3000; i++ {
		b.WriteString("line-" + strconv.Itoa(i) + "-0123456789abcdef\n")
	}
	b.WriteString("END-MARKER")
	body := b.String()
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	first := invokeText(reg, t, "read_file", map[string]any{"path": "big.txt"})
	if len(first) > 64<<10 {
		t.Fatalf("默认读取过大: %d 字节", len(first))
	}
	if !strings.Contains(first, "共 3001 行") {
		t.Fatalf("缺少总行数提示: %q", first[len(first)-120:])
	}
	if regexp.MustCompile(`startLine=(\d+)`).FindStringSubmatch(first) == nil {
		t.Fatalf("缺少下一页 startLine: %q", first[len(first)-120:])
	}

	// 一直翻到末尾:拼起来必须覆盖结尾标记。
	var all strings.Builder
	startLine := 1
	for i := 0; i < 16; i++ {
		text := invokeText(reg, t, "read_file", map[string]any{"path": "big.txt", "startLine": startLine, "limit": 400})
		all.WriteString(text)
		if strings.Contains(text, "END-MARKER") {
			break
		}
		next := regexp.MustCompile(`startLine=(\d+)`).FindStringSubmatch(text)
		if next == nil {
			t.Fatalf("第 %d 页缺少下一页 startLine: %q", i+1, text[len(text)-120:])
		}
		startLine, _ = strconv.Atoi(next[1])
	}
	if !strings.Contains(all.String(), "END-MARKER") {
		t.Fatalf("分页没有读到文件末尾")
	}
}

// TestReadFileLineSemantics 守住 startLine/endLine/limit 都是行数:
// limit=60 是 60 行不是 60 字节;offset 是 startLine 旧别名(行号);
// 超出末尾明示总行数。
func TestReadFileLineSemantics(t *testing.T) {
	dir := t.TempDir()
	reg := mountTextHelper(t, dir, true)
	var b strings.Builder
	for i := 1; i <= 200; i++ {
		b.WriteString("row" + strconv.Itoa(i) + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "rows.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	text := invokeText(reg, t, "read_file", map[string]any{"path": "rows.txt", "startLine": 10, "limit": 60})
	if !strings.Contains(text, "row10\n") || !strings.Contains(text, "row69\n") || strings.Contains(text, "row70\n") {
		t.Fatalf("limit=60 应返回第 10–69 行: %q", text)
	}
	if !strings.Contains(text, "共 200 行") || !strings.Contains(text, "startLine=70") {
		t.Fatalf("缺少总行数/续读行号: %q", text)
	}
	text = invokeText(reg, t, "read_file", map[string]any{"path": "rows.txt", "startLine": 5, "endLine": 7})
	if !strings.Contains(text, "row5\nrow6\nrow7\n") || strings.Contains(text, "row8\n") {
		t.Fatalf("endLine 应含尾行: %q", text)
	}
	text = invokeText(reg, t, "read_file", map[string]any{"path": "rows.txt", "offset": 3, "limit": 2})
	if !strings.Contains(text, "row3\nrow4\n") {
		t.Fatalf("offset 应等同 startLine(行号): %q", text)
	}
	text = invokeText(reg, t, "read_file", map[string]any{"path": "rows.txt", "startLine": 9999})
	if !strings.Contains(text, "共 200 行") {
		t.Fatalf("超出末尾应明示总行数: %q", text)
	}
	// 整文件读完原样返回,不加提示行(edit 复制保真)。
	text = invokeText(reg, t, "read_file", map[string]any{"path": "rows.txt"})
	if text != b.String() {
		t.Fatalf("整文件应原样返回")
	}
}

// TestReadFileLongLineKeepsRunes 守住超长单行按字节封顶裁剪时
// 不切出半个汉字,返回的永远是合法 UTF-8 并明示续读行号。
func TestReadFileLongLineKeepsRunes(t *testing.T) {
	dir := t.TempDir()
	reg := mountTextHelper(t, dir, true)

	body := strings.Repeat("中文内容", 5000) + "\nTAIL"
	if err := os.WriteFile(filepath.Join(dir, "cn.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	text := invokeText(reg, t, "read_file", map[string]any{"path": "cn.txt"})
	if !utf8.ValidString(text) || strings.Contains(text, "\uFFFD") {
		t.Fatalf("裁剪把汉字切坏了")
	}
	if !strings.Contains(text, "startLine=2") {
		t.Fatalf("缺少下一页提示: %q", text[len(text)-120:])
	}
}

// TestSearchFilesClipsLongLines 守住「一行 100 KB 的日志」不会整行进上下文。
func TestSearchFilesClipsLongLines(t *testing.T) {
	dir := t.TempDir()
	reg := mountTextHelper(t, dir, true)

	line := strings.Repeat("noise-", 12<<10) + "NEEDLE" + strings.Repeat("-tail", 12<<10)
	if err := os.WriteFile(filepath.Join(dir, "big.log"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	out := invokeText(reg, t, "search_files", map[string]any{"query": "NEEDLE"})
	if len(out) > 2048 {
		t.Fatalf("单条命中仍过大: %d 字节", len(out))
	}
	if !strings.Contains(out, "NEEDLE") {
		t.Fatalf("命中片段丢失关键词: %q", out)
	}
	if !strings.Contains(out, "…") {
		t.Fatalf("长行应带省略号: %q", out)
	}
}
