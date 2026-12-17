package plugins

// 内置 MCP 管理插件:它以 page.main 整页的形式管理「MCP 服务器」,
// 列表/新增/删除与开关都在组件里,数据落在当前机器人工作区的 .ada/mcp.json。
// agent 侧的 provider/mcp-client 默认读同一个文件,因此桌面改完、重启机器人进程即可生效。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	mcpPluginID = "mcp-client"
	mcpFile     = "mcp.json"
)

// mcplName 与 agent 侧 mcp-client 的 server key 约束保持一致:它会成为工具名
// 的一段,不允许空格/路径分隔符。
var mcplName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// MCPServerInfo 是暴露给桌面插件的一条 MCP server 配置。
type MCPServerInfo struct {
	Name      string            `json:"name,omitempty"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	TimeoutMs int               `json:"timeoutMs,omitempty"`
	// Enabled 缺省 true;false 时 agent 侧 mcp-client 跳过该 server。
	Enabled *bool `json:"enabled,omitempty"`
}

// MCPInfo 是当前机器人（或组）的 MCP 配置快照;Error 用于把坏文件直接显示在页面上。
type MCPInfo struct {
	Workspace string          `json:"workspace"`
	Path      string          `json:"path"`
	Servers   []MCPServerInfo `json:"servers"`
	Error     string          `json:"error,omitempty"`
	Available bool            `json:"available"`
}

type mcpDoc struct {
	Servers    map[string]MCPServerInfo `json:"servers"`
	McpServers map[string]MCPServerInfo `json:"mcpServers,omitempty"`
}

// mcpWorkspace 取当前会话所属机器人的工作区(仅用于界面显示);没有会话时不猜。
func (h *Host) mcpWorkspace() string {
	s := h.snapshot()
	for _, se := range s.Sessions {
		if se.ID != s.ActiveID {
			continue
		}
		for _, b := range s.Bots {
			if b.ID == se.BotID {
				return b.Workspace
			}
		}
	}
	return ""
}

// mcpBotID 取当前会话所属机器人的 id;没有会话时不猜。
func (h *Host) mcpBotID() int {
	s := h.snapshot()
	for _, se := range s.Sessions {
		if se.ID == s.ActiveID {
			return se.BotID
		}
	}
	return 0
}

// mcpInfo 读当前机器人的 MCP 配置;文件不存在视为「还没配」,不是错误。
func (h *Host) mcpInfo() MCPInfo {
	ws := h.mcpWorkspace()
	info := MCPInfo{Workspace: ws, Available: ws != ""}
	botID := h.mcpBotID()
	if botID == 0 {
		info.Error = "先选择一个会话,才能看到它所属机器人的 MCP 配置"
		return info
	}
	if !h.onUI(func() { info.Path = h.app.MCPFileFor(h.app.BotByID(botID)) }) {
		info.Error = "宿主界面线程繁忙,稍后再看 MCP 配置"
		return info
	}
	if info.Path == "" {
		info.Error = "这个机器人还没有家目录"
		return info
	}
	servers, err := readMCPFile(info.Path)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Servers = mcpServers(servers)
	return info
}

func mcpServers(m map[string]MCPServerInfo) []MCPServerInfo {
	out := make([]MCPServerInfo, 0, len(m))
	for name, s := range m {
		s.Name = name
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func readMCPFile(path string) (map[string]MCPServerInfo, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]MCPServerInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 MCP 配置失败: %w", err)
	}
	var doc mcpDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("MCP 配置不是合法 JSON: %w", err)
	}
	if doc.Servers == nil {
		doc.Servers = map[string]MCPServerInfo{}
	}
	for name, s := range doc.McpServers {
		if _, ok := doc.Servers[name]; !ok {
			doc.Servers[name] = s
		}
	}
	return doc.Servers, nil
}

// saveMCP 校验并原子写入当前机器人的 MCP 配置（团队成员写组共享那份）。
func (h *Host) saveMCP(servers []MCPServerInfo) (MCPInfo, error) {
	botID := h.mcpBotID()
	if botID == 0 {
		return MCPInfo{}, fmt.Errorf("先选择一个会话")
	}
	out := map[string]MCPServerInfo{}
	for _, s := range servers {
		info, err := normalizeMCPServer(s)
		if err != nil {
			return MCPInfo{}, err
		}
		if _, dup := out[info.Name]; dup {
			return MCPInfo{}, fmt.Errorf("MCP 服务器名重复: %s", info.Name)
		}
		out[info.Name] = info
	}
	var path string
	if !h.onUI(func() { path = h.app.MCPFileFor(h.app.BotByID(botID)) }) {
		return MCPInfo{}, fmt.Errorf("宿主界面线程繁忙,稍后重试")
	}
	if path == "" {
		return MCPInfo{}, fmt.Errorf("这个机器人还没有家目录")
	}
	if err := writeMCPFile(path, out); err != nil {
		return MCPInfo{}, err
	}
	return h.mcpInfo(), nil
}

func normalizeMCPServer(s MCPServerInfo) (MCPServerInfo, error) {
	name := strings.TrimSpace(s.Name)
	if !mcplName.MatchString(name) {
		return MCPServerInfo{}, fmt.Errorf("MCP 服务器名 %q 只能用字母/数字/点/下划线/短横线,长度 1-64", name)
	}
	command := strings.TrimSpace(s.Command)
	url := strings.TrimSpace(s.URL)
	if command == "" && url == "" {
		return MCPServerInfo{}, fmt.Errorf("MCP 服务器 %s 需要 command 或 url", name)
	}
	if command != "" && url != "" {
		return MCPServerInfo{}, fmt.Errorf("MCP 服务器 %s 的 command 与 url 只能选一个", name)
	}
	args := make([]string, 0, len(s.Args))
	for _, a := range s.Args {
		if a = strings.TrimSpace(a); a != "" {
			args = append(args, a)
		}
	}
	if len(args) > 64 {
		return MCPServerInfo{}, fmt.Errorf("MCP 服务器 %s 的参数超过 64 个", name)
	}
	return MCPServerInfo{Name: name, Command: command, Args: args,
		Env: s.Env, URL: url, Headers: s.Headers, TimeoutMs: s.TimeoutMs, Enabled: s.Enabled}, nil
}

func writeMCPFile(path string, servers map[string]MCPServerInfo) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建 .ada 目录失败: %w", err)
	}
	// 文件里的 server 名就是 map key,不再重复写 name 字段。
	clean := make(map[string]MCPServerInfo, len(servers))
	for name, s := range servers {
		s.Name = ""
		clean[name] = s
	}
	data, err := json.MarshalIndent(mcpDoc{Servers: clean}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 MCP 配置失败: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("写入 MCP 配置失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("替换 MCP 配置失败: %w", err)
	}
	return nil
}
