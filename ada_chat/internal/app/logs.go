package app

// 运行日志:宿主自己的日志与每个机器人进程的 stderr 都落到同一个目录,
// 用户排查问题时不必再去 %TEMP% 里翻那一堆 ada-rpc-*.log。
//
// 目录布局(与 config.json 同级):
//
//	<配置目录>/logs/ada_chat.log   宿主日志:启动、插件装载、错误
//	<配置目录>/logs/bot-<id>.log   每个机器人一个文件,agent 的 stderr(装配日志、警告、JS 异常栈)
//
// 文件名用机器人 **id** 而不是名字:机器人可以改名,id 不变;改名后旧日志仍能对上。
// 一个机器人重启多次只追加到同一个文件,中间用「===== 启动 =====」分隔。

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// LogMaxBytes 是单个日志文件的上限,超过就滚动到 .1。
	LogMaxBytes int64 = 8 << 20
	// LogKeepFiles 是滚动后保留的旧文件数量(.1 … .N)。
	LogKeepFiles = 3
	// logTailBytes 是读日志尾部时最多读多少字节:文件可能很大,面板只要最近一段。
	logTailBytes int64 = 256 << 10
	// logDirName 是日志目录名。
	logDirName = "logs"
	// LogHostName 是宿主日志的文件名。
	LogHostName = "ada_chat.log"
)

// LogDir 返回日志目录的绝对路径,不存在时创建。
func LogDir() (string, error) {
	cfg, err := configFile()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(cfg), logDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建日志目录失败: %w", err)
	}
	return dir, nil
}

// HostLogPath 返回宿主日志文件的绝对路径。
func HostLogPath() (string, error) {
	dir, err := LogDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, LogHostName), nil
}

// BotLogPath 返回某个机器人日志文件的绝对路径。
func BotLogPath(botID int) (string, error) {
	dir, err := LogDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("bot-%d.log", botID)), nil
}

// RotateLog 在文件超过上限时滚动:path → path.1 → … → path.N;
// 最旧的一份丢弃。文件不存在或还没超限时什么都不做。
//
// 不做滚动会让一个长期运行的宿主把日志写成一个几百 MB 的文件,
// 面板读它、用户打开它都会很难受。
func RotateLog(path string, maxBytes int64, keep int) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if maxBytes <= 0 || info.Size() <= maxBytes {
		return nil
	}
	if keep < 1 {
		keep = 1
	}
	// 从最旧的开始往后退:先把 .N-1 挪成 .N,最后把 path 挪成 .1。
	for i := keep - 1; i >= 1; i-- {
		from := fmt.Sprintf("%s.%d", path, i)
		to := fmt.Sprintf("%s.%d", path, i+1)
		if _, err := os.Stat(from); err != nil {
			continue
		}
		_ = os.Remove(to)
		if err := os.Rename(from, to); err != nil {
			return fmt.Errorf("滚动日志失败: %w", err)
		}
	}
	if err := os.Rename(path, path+".1"); err != nil {
		return fmt.Errorf("滚动日志失败: %w", err)
	}
	return nil
}

// OpenBotLog 打开机器人的日志文件供追加,必要时先滚动,并写一行启动标记。
//
// 标记是必须的:同一个文件里会有多次启动的内容,没有分隔线就看不出
// 「这段错误是哪一次运行留下的」。header 为空时只开文件、不写标记。
func OpenBotLog(botID int, header string) (*os.File, string, error) {
	path, err := BotLogPath(botID)
	if err != nil {
		return nil, "", err
	}
	if err := RotateLog(path, LogMaxBytes, LogKeepFiles); err != nil {
		return nil, "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, "", fmt.Errorf("创建机器人日志失败: %w", err)
	}
	if strings.TrimSpace(header) != "" {
		fmt.Fprintf(f, "\n===== %s %s =====\n", time.Now().Format("2006-01-02 15:04:05"), header)
	}
	return f, path, nil
}

// LogFile 是日志面板里的一项。
type LogFile struct {
	// Name 是文件名(面板上显示的名字)。
	Name string `json:"name"`
	// Path 是绝对路径。
	Path string `json:"path"`
	// BotID 非零表示这是某个机器人的日志;0 是宿主自己的。
	BotID int `json:"botId,omitempty"`
	// Size 与 ModTime 给面板显示「多大、多久前写过」。
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// ListLogs 列出当前存在的日志:宿主日志在前,然后按机器人 id 排序。
//
// 只列**存在**的文件:用户还没触发过机器人时,面板里出现一个空条目
// 会让人以为日志丢了。
func ListLogs(bots []*Bot) []LogFile {
	out := make([]LogFile, 0, len(bots)+1)
	add := func(path string, botID int) {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		out = append(out, LogFile{
			Name: filepath.Base(path), Path: path,
			BotID: botID, Size: info.Size(), ModTime: info.ModTime(),
		})
	}
	if path, err := HostLogPath(); err == nil {
		add(path, 0)
	}
	ids := make([]int, 0, len(bots))
	for _, b := range bots {
		if b != nil {
			ids = append(ids, b.ID)
		}
	}
	sort.Ints(ids)
	for _, id := range ids {
		if path, err := BotLogPath(id); err == nil {
			add(path, id)
		}
	}
	return out
}

// ReadLogTail 读日志尾部的最近 maxLines 行。
//
// 只读最后 256 KiB:日志文件可能有几百 MB,一次读进内存既慢又占内存;
// 被截断时在最前面标注,免得用户以为自己看到的是全文。
func ReadLogTail(path string, maxLines int) (string, error) {
	if maxLines <= 0 {
		maxLines = 200
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	offset := int64(0)
	if info.Size() > logTailBytes {
		offset = info.Size() - logTailBytes
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	tail := lastLines(text, maxLines)
	if offset > 0 {
		tail = "…(较早内容已省略,完整内容见文件)\n" + tail
	}
	return tail, nil
}

// lastLines 取字符串的最后 n 行;末尾多余的换行不算一行。
func lastLines(text string, n int) string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= n {
		return text
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}

// ClearLog 清空一个日志文件:截断而不是删除,正在写入的进程继续追加,
// 不会因为文件句柄失效而丢日志。
func ClearLog(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("日志路径不能为空")
	}
	return os.Truncate(path, 0)
}

// LogFiles 返回当前可查看的日志(宿主 + 各机器人)。
func (a *App) LogFiles() []LogFile {
	return ListLogs(a.Bots)
}

// ReadLog 读取某个日志文件的尾部,供面板展示。
func (a *App) ReadLog(path string, maxLines int) (string, error) {
	return ReadLogTail(path, maxLines)
}

// ClearLog 清空某个日志文件(面板上的「清空」按钮)。
func (a *App) ClearLog(path string) error {
	return ClearLog(path)
}
