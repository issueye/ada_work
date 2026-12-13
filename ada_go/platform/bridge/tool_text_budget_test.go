package bridge_test

// 工具结果的「模型侧预算」:读大文件用 offset 分页、搜索命中只给片段。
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

// TestReadFilePaging 守住大文件默认有界、并且能用 offset 读完。
func TestReadFilePaging(t *testing.T) {
	dir := t.TempDir()
	reg := mountTextHelper(t, dir, true)

	// 70 KB 正文 + 结尾标记:一次读完会超过默认上限,必须靠分页。
	body := strings.Repeat("0123456789abcdef", 70<<10/16) + "\nEND-MARKER"
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	first := invokeText(reg, t, "read_file", map[string]any{"path": "big.txt"})
	if len(first) > 64<<10 {
		t.Fatalf("默认读取过大: %d 字节", len(first))
	}
	if !strings.Contains(first, "共 "+strconv.Itoa(len(body))+" 字节") {
		t.Fatalf("缺少总字节数提示: %q", first[len(first)-120:])
	}
	m := regexp.MustCompile(`offset=(\d+)`).FindStringSubmatch(first)
	if m == nil {
		t.Fatalf("缺少下一页 offset: %q", first[len(first)-120:])
	}

	// 一直翻到末尾:拼起来必须覆盖结尾标记。
	var all strings.Builder
	offset := 0
	for i := 0; i < 16; i++ {
		text := invokeText(reg, t, "read_file", map[string]any{"path": "big.txt", "offset": offset, "limit": 16384})
		all.WriteString(text)
		if strings.Contains(text, "END-MARKER") {
			break
		}
		next := regexp.MustCompile(`offset=(\d+)`).FindStringSubmatch(text)
		if next == nil {
			t.Fatalf("第 %d 页缺少下一页 offset: %q", i+1, text[len(text)-120:])
		}
		offset, _ = strconv.Atoi(next[1])
	}
	if !strings.Contains(all.String(), "END-MARKER") {
		t.Fatalf("分页没有读到文件末尾")
	}
}

// TestReadFilePagingKeepsRunes 守住按字节分页不会切出半个汉字:
// offset 落在字符中间时向后取整,返回的永远是合法 UTF-8。
func TestReadFilePagingKeepsRunes(t *testing.T) {
	dir := t.TempDir()
	reg := mountTextHelper(t, dir, true)

	body := strings.Repeat("中文内容", 5000) // 约 60 KB
	if err := os.WriteFile(filepath.Join(dir, "cn.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	text := invokeText(reg, t, "read_file", map[string]any{"path": "cn.txt", "offset": 1, "limit": 1000})
	if !utf8.ValidString(text) {
		t.Fatalf("分页结果不是合法 UTF-8")
	}
	if strings.Contains(text, "\uFFFD") {
		t.Fatalf("分页把汉字切坏了: %q", text)
	}
	if !strings.Contains(text, "继续读用 offset=") {
		t.Fatalf("缺少下一页提示: %q", text)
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
