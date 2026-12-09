package app

// 运行日志:落点、滚动、尾部读取与「谁在写」的对齐。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// logTestDir 把配置目录指到临时路径,返回日志目录。
func logTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	restore := SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restore)
	return filepath.Join(dir, "logs")
}

// TestLogPaths 守住日志文件的落点与命名。
func TestLogPaths(t *testing.T) {
	logDir := logTestDir(t)
	dir, err := LogDir()
	if err != nil {
		t.Fatalf("日志目录不可用: %v", err)
	}
	if dir != logDir {
		t.Fatalf("日志目录应在配置目录旁 %q,得到 %q", logDir, dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("日志目录应被创建: %v", err)
	}
	host, err := HostLogPath()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(host) != LogHostName {
		t.Fatalf("宿主日志名应为 %q,得到 %q", LogHostName, filepath.Base(host))
	}
	// 机器人日志按 id 命名:改名不会让旧日志失联。
	bot, err := BotLogPath(21)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(bot) != "bot-21.log" {
		t.Fatalf("机器人日志名应为 bot-21.log,得到 %q", filepath.Base(bot))
	}
}

// TestOpenBotLogAppendsHeader 守住「同一个文件里能分清哪次启动」。
func TestOpenBotLogAppendsHeader(t *testing.T) {
	logTestDir(t)
	f, path, err := OpenBotLog(7, "启动 agent(开发助手)")
	if err != nil {
		t.Fatalf("打开机器人日志失败: %v", err)
	}
	if _, err := f.WriteString("第一行 stderr\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	f2, path2, err := OpenBotLog(7, "启动 agent(开发助手)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f2.WriteString("第二段 stderr\n"); err != nil {
		t.Fatal(err)
	}
	_ = f2.Close()
	if path != path2 {
		t.Fatalf("同一个机器人应写同一个文件: %q != %q", path, path2)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if c := strings.Count(got, "启动 agent(开发助手)"); c != 2 {
		t.Fatalf("每次启动应写一行标记(共 2 次),实际 %d: %q", c, got)
	}
	if !strings.Contains(got, "第一行 stderr") || !strings.Contains(got, "第二段 stderr") {
		t.Fatalf("两次写入的内容应都在: %q", got)
	}
}

// TestRotateLog 守住按大小滚动,最旧的丢弃。
func TestRotateLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.log")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 上限设 0 字节:一定触发滚动。
	if err := RotateLog(path, 1, 2); err != nil {
		t.Fatalf("滚动失败: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("滚动后原文件应被挪走")
	}
	if got, err := os.ReadFile(path + ".1"); err != nil || string(got) != "old" {
		t.Fatalf("应滚动到 .1: %v %q", err, got)
	}

	// 再滚一次:.1 变 .2,新的 path 变 .1;超过 keep 的丢弃。
	if err := os.WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RotateLog(path, 1, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path + ".2"); err != nil || string(got) != "old" {
		t.Fatalf(".2 应是上一轮的内容: %v %q", err, got)
	}
	if got, err := os.ReadFile(path + ".1"); err != nil || string(got) != "new" {
		t.Fatalf(".1 应是最新一轮: %v %q", err, got)
	}

	// 没超上限时不滚动。
	if err := os.WriteFile(path, []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RotateLog(path, 1024, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "small" {
		t.Fatalf("未超上限不该滚动: %v %q", err, got)
	}
}

// TestReadLogTail 守住「只看最近几十行」:长日志不能整个读进来。
func TestReadLogTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.log")
	var b strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadLogTail(path, 10)
	if err != nil {
		t.Fatalf("读日志失败: %v", err)
	}
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 10 {
		t.Fatalf("应只返回 10 行,实际 %d: %q", len(lines), got)
	}
	if lines[0] != "line 111" || lines[9] != "line 120" {
		t.Fatalf("应是最末尾的 10 行,实际首尾 %q / %q", lines[0], lines[9])
	}
	// 行数不够时按原样返回。
	short := filepath.Join(t.TempDir(), "b.log")
	if err := os.WriteFile(short, []byte("只有一行\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadLogTail(short, 20); err != nil || got != "只有一行" {
		t.Fatalf("短日志应原样返回: %v %q", err, got)
	}
}

// TestListLogsAndClear 守住面板的数据来源:宿主 + 机器人,只列存在的文件。
func TestListLogsAndClear(t *testing.T) {
	logTestDir(t)
	host, err := HostLogPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(host, []byte("宿主日志\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	botPath, err := BotLogPath(3)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(botPath, []byte("机器人日志\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// #5 没有日志文件:不该出现在列表里。
	bots := []*Bot{{ID: 3, Name: "开发助手"}, {ID: 5, Name: "没跑过"}}
	list := ListLogs(bots)
	if len(list) != 2 {
		t.Fatalf("应只列宿主与 #3 两份,实际 %d: %+v", len(list), list)
	}
	var sawHost, sawBot bool
	for _, f := range list {
		switch f.BotID {
		case 0:
			sawHost = f.Path == host
		case 3:
			sawBot = f.Path == botPath && f.Size > 0
		}
	}
	if !sawHost || !sawBot {
		t.Fatalf("列表应有宿主与 #3: %+v", list)
	}
	if list[0].BotID != 0 {
		t.Fatalf("宿主日志应排在最前: %+v", list)
	}
	if got := list[1].ModTime; got.IsZero() || got.After(time.Now()) {
		t.Fatalf("应带修改时间: %v", got)
	}

	// 清空:文件还在,内容没了。
	if err := ClearLog(botPath); err != nil {
		t.Fatalf("清空失败: %v", err)
	}
	if info, err := os.Stat(botPath); err != nil || info.Size() != 0 {
		t.Fatalf("清空后应保留 0 字节文件: %v", err)
	}
	if err := ClearLog(""); err == nil {
		t.Fatal("空路径应报错")
	}
}
