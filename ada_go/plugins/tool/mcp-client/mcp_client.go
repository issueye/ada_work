package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

const (
	defaultStartupTimeout = 20 * time.Second
	defaultCallTimeout    = 60 * time.Second
	maxTools              = 512
	maxSummaryRunes       = 600
	maxResultRunes        = 64 << 10
	mcpDefaultFile        = ".ada/mcp.json"
)

// serverConfig 是一个 MCP server;command 走 stdio,url 走 Streamable HTTP,
// 两者只能选一个。env 与 headers 的值支持 ${VAR} 环境变量展开,
// 避免把 token 直接写进 preset。
type serverConfig struct {
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	TimeoutMs int               `json:"timeoutMs,omitempty"`
	// Enabled 缺省 true;桌面管理页的「停用」写 false,进程重启后跳过该 server。
	Enabled *bool `json:"enabled,omitempty"`
}

func (s serverConfig) active() bool { return s.Enabled == nil || *s.Enabled }

type config struct {
	// Servers 与 McpServers 是同一形状的两种拼写:后者兼容常见的
	// Claude Desktop 配置,二者同时存在时以 Servers 为准。
	Servers    map[string]serverConfig `json:"servers,omitempty"`
	McpServers map[string]serverConfig `json:"mcpServers,omitempty"`
	// Prefix 是工具名前缀,缺省 mcp;工具名形如 mcp__server__tool。
	Prefix string `json:"prefix,omitempty"`
	// File 是没有显式 servers 时读取的配置文件,缺省 .ada/mcp.json
	// (相对 agent 进程 cwd,也就是工作区)。桌面端的 MCP 管理页写同一文件。
	File string `json:"file,omitempty"`
	// StartupTimeoutMs / CallTimeoutMs 是本插件对每个 server/调用的默认上限。
	StartupTimeoutMs int `json:"startupTimeoutMs,omitempty"`
	CallTimeoutMs    int `json:"callTimeoutMs,omitempty"`
}

type connection struct {
	name    string
	tr      transport
	timeout time.Duration
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
	Annotations struct {
		ReadOnlyHint bool `json:"readOnlyHint,omitempty"`
	} `json:"annotations,omitempty"`
}

type toolPage struct {
	Tools      []mcpTool `json:"tools"`
	NextCursor string    `json:"nextCursor,omitempty"`
}

type toolContent struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Resource *struct {
		URI      string `json:"uri"`
		MimeType string `json:"mimeType,omitempty"`
		Text     string `json:"text,omitempty"`
	} `json:"resource,omitempty"`
}

type toolCallResult struct {
	Content           []toolContent `json:"content"`
	IsError           bool          `json:"isError,omitempty"`
	StructuredContent any           `json:"structuredContent,omitempty"`
}

// Plugin 返回 mcp-client:注入 tools,连接 server 并注册远端工具。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		registry, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "mcp-client: 解析配置失败: %v", err)
		}
		servers := conf.Servers
		if len(servers) == 0 {
			servers = conf.McpServers
		}
		if len(servers) == 0 {
			path := strings.TrimSpace(conf.File)
			if path == "" {
				path = mcpDefaultFile
			}
			fromFile, ferr := readMCPFile(path)
			if ferr != nil {
				return nil, kernel.Fail(kernel.CodeInvalid, "mcp-client: 读取 MCP 配置 %s 失败: %v", path, ferr)
			}
			servers = fromFile
		}
		startup := time.Duration(conf.StartupTimeoutMs) * time.Millisecond
		if startup <= 0 {
			startup = defaultStartupTimeout
		}
		callTimeout := time.Duration(conf.CallTimeoutMs) * time.Millisecond
		if callTimeout <= 0 {
			callTimeout = defaultCallTimeout
		}
		prefix := strings.TrimSpace(conf.Prefix)
		if prefix == "" {
			prefix = "mcp"
		}
		h := &pluginState{registry: registry, prefix: prefix, callTimeout: callTimeout}
		var conns []*connection
		cleanup := func(ctx context.Context) {
			for i := len(conns) - 1; i >= 0; i-- {
				_ = conns[i].tr.close()
			}
			h.close(ctx)
		}
		for _, name := range sortedNames(servers) {
			sc := servers[name]
			if !sc.active() {
				continue
			}
			before := len(h.disposers)
			conn, err := h.connect(ctx.Context(), name, sc, startup)
			if err != nil {
				// 一个 MCP server 不可用不应该让整个 agent 起不来:记日志、跳过,
				// 其余 server 与内置工具照常可用。配置错误在日志里可见。
				ctx.Log().Warn("mcp-client: 跳过 MCP server", "server", name, "err", err)
				continue
			}
			conns = append(conns, conn)
			if err := h.registerTools(ctx.Context(), conn); err != nil {
				ctx.Log().Warn("mcp-client: 注册 MCP 工具失败,跳过", "server", name, "err", err)
				_ = conn.tr.close()
				h.rollback(ctx.Context(), before)
				continue
			}
		}
		return func(c context.Context) error { cleanup(c); return nil }, nil
	}).WithInject("tools")
}

type pluginState struct {
	registry    *tools.Registry
	prefix      string
	callTimeout time.Duration
	disposers   []kernel.Dispose
}

func (h *pluginState) close(ctx context.Context) {
	for i := len(h.disposers) - 1; i >= 0; i-- {
		_ = h.disposers[i](ctx)
	}
	h.disposers = nil
}

// rollback 撤销某个 server 已注册的工具;连接失败/列工具失败时用。
func (h *pluginState) rollback(ctx context.Context, first int) {
	for i := len(h.disposers) - 1; i >= first; i-- {
		_ = h.disposers[i](ctx)
	}
	h.disposers = h.disposers[:first]
}

func (h *pluginState) connect(ctx context.Context, name string, sc serverConfig, startup time.Duration) (*connection, error) {
	command := strings.TrimSpace(sc.Command)
	url := strings.TrimSpace(expand(sc.URL))
	if command != "" && url != "" {
		return nil, fmt.Errorf("command 与 url 只能选一个")
	}
	var tr transport
	timeout := h.callTimeout
	if sc.TimeoutMs > 0 {
		timeout = time.Duration(sc.TimeoutMs) * time.Millisecond
	}
	if url != "" {
		headers := map[string]string{}
		for k, v := range sc.Headers {
			headers[k] = expand(v)
		}
		tr = newHTTPTransport(url, headers, timeout)
	} else {
		if command == "" {
			return nil, fmt.Errorf("缺少 command 或 url")
		}
		env := envForServer(sc.Env)
		args := make([]string, len(sc.Args))
		for i, a := range sc.Args {
			args[i] = expand(a)
		}
		var err error
		tr, err = startStdio(name, command, args, env)
		if err != nil {
			return nil, err
		}
	}
	initCtx, cancel := context.WithTimeout(ctx, startup)
	defer cancel()
	var initRes struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := tr.call(initCtx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": PluginName, "version": "0.1.0"},
	}, &initRes); err != nil {
		_ = tr.close()
		return nil, err
	}
	if initRes.ProtocolVersion == "" {
		_ = tr.close()
		return nil, fmt.Errorf("initialize 没有返回 protocolVersion")
	}
	if setter, ok := tr.(interface{ setProtocol(string) }); ok {
		setter.setProtocol(initRes.ProtocolVersion)
	}
	notifyCtx, cancelNotify := context.WithTimeout(ctx, 5*time.Second)
	err := tr.notify(notifyCtx, "notifications/initialized", map[string]any{})
	cancelNotify()
	if err != nil {
		_ = tr.close()
		return nil, err
	}
	return &connection{name: name, tr: tr, timeout: timeout}, nil
}

func (h *pluginState) registerTools(ctx context.Context, conn *connection) error {
	listCtx, cancel := context.WithTimeout(ctx, conn.timeout)
	defer cancel()
	all, err := listTools(listCtx, conn.tr)
	if err != nil {
		return err
	}
	if len(all) > maxTools {
		return fmt.Errorf("工具数 %d 超过上限 %d", len(all), maxTools)
	}
	for _, t := range all {
		name := toolName(h.prefix, conn.name, t.Name)
		inputSchema := t.InputSchema
		if len(inputSchema) == 0 {
			inputSchema = map[string]any{"type": "object"}
		}
		def := tools.ToolDef{
			Name: name, Summary: summary(conn.name, t),
			Input: schema.FromMap(inputSchema), ReadOnly: t.Annotations.ReadOnlyHint,
			Timeout: conn.timeout, Source: PluginName,
			Tags: []string{"mcp", conn.name},
		}
		def.Handler = h.handler(conn, t.Name)
		disp, err := h.registry.Register(def)
		if err != nil {
			return err
		}
		h.disposers = append(h.disposers, disp)
	}
	return nil
}

func (h *pluginState) handler(conn *connection, remote string) tools.Handler {
	return func(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
		var args any = map[string]any{}
		if len(call.Args) > 0 && string(call.Args) != "null" {
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return errorResult("MCP 工具参数不是合法 JSON: " + err.Error()), nil
			}
		}
		if args == nil {
			args = map[string]any{}
		}
		callCtx, cancel := context.WithTimeout(ctx, conn.timeout)
		defer cancel()
		var res toolCallResult
		if err := conn.tr.call(callCtx, "tools/call", map[string]any{
			"name": remote, "arguments": args,
		}, &res); err != nil {
			return errorResult("MCP 调用 " + conn.name + "/" + remote + " 失败: " + err.Error()), nil
		}
		return toResult(res), nil
	}
}

func listTools(ctx context.Context, tr transport) ([]mcpTool, error) {
	var out []mcpTool
	cursor := ""
	for page := 0; page < 50; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var res toolPage
		if err := tr.call(ctx, "tools/list", params, &res); err != nil {
			return nil, err
		}
		out = append(out, res.Tools...)
		if res.NextCursor == "" {
			return out, nil
		}
		cursor = res.NextCursor
	}
	return nil, fmt.Errorf("tools/list 分页超过 50 页")
}

func toResult(res toolCallResult) tools.Result {
	status := tools.StatusOK
	if res.IsError {
		status = tools.StatusError
	}
	var blocks []llm.Block
	for _, c := range res.Content {
		switch c.Type {
		case "text":
			if c.Text != "" {
				blocks = append(blocks, llm.Block{Kind: llm.BlockText, Text: c.Text})
			}
		case "resource":
			if c.Resource != nil {
				text := c.Resource.Text
				if text == "" {
					text = fmt.Sprintf("[resource] %s (%s)", c.Resource.URI, c.Resource.MimeType)
				}
				blocks = append(blocks, llm.Block{Kind: llm.BlockText, Text: text})
			}
		case "image":
			blocks = append(blocks, llm.Block{Kind: llm.BlockText,
				Text: fmt.Sprintf("[image] %s (%d base64 字节,未内联)", c.MimeType, len(c.Data))})
		case "audio":
			blocks = append(blocks, llm.Block{Kind: llm.BlockText,
				Text: fmt.Sprintf("[audio] %s (%d base64 字节,未内联)", c.MimeType, len(c.Data))})
		default:
			blocks = append(blocks, llm.Block{Kind: llm.BlockText,
				Text: fmt.Sprintf("[%s] 未支持的 MCP 内容类型", c.Type)})
		}
	}
	if res.StructuredContent != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		blocks = append(blocks, llm.Block{Kind: llm.BlockText, Text: "structuredContent: " + string(raw)})
	}
	if len(blocks) == 0 {
		blocks = []llm.Block{{Kind: llm.BlockText, Text: "(MCP 工具没有返回内容)"}}
	}
	text := blocksText(blocks)
	if len([]rune(text)) > maxResultRunes {
		text = string([]rune(text)[:maxResultRunes]) + "\n…(已截断)"
		blocks = []llm.Block{{Kind: llm.BlockText, Text: text}}
	}
	return tools.Result{Content: blocks, Status: status}
}

func blocksText(blocks []llm.Block) string {
	var b strings.Builder
	for i, blk := range blocks {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(blk.Text)
	}
	return b.String()
}

func errorResult(msg string) tools.Result {
	return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: msg}}}
}

func summary(server string, t mcpTool) string {
	s := strings.TrimSpace(t.Description)
	if s == "" {
		s = "MCP 工具 " + t.Name
	}
	s = "[" + server + "] " + s
	if len([]rune(s)) > maxSummaryRunes {
		s = string([]rune(s)[:maxSummaryRunes]) + "…"
	}
	return s
}

var invalidToolChar = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func toolName(prefix, server, tool string) string {
	return safeName(prefix) + "__" + safeName(server) + "__" + safeName(tool)
}

func safeName(s string) string {
	s = strings.TrimSpace(s)
	s = invalidToolChar.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "x"
	}
	return s
}

func sortedNames(m map[string]serverConfig) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// readMCPFile 读桌面 MCP 管理页写的同一个文件;不存在表示还没配,不是错误。
func readMCPFile(path string) (map[string]serverConfig, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]serverConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Servers    map[string]serverConfig `json:"servers"`
		McpServers map[string]serverConfig `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := map[string]serverConfig{}
	for name, sc := range doc.Servers {
		out[name] = sc
	}
	for name, sc := range doc.McpServers {
		if _, ok := out[name]; !ok {
			out[name] = sc
		}
	}
	return out, nil
}

// envForServer 只给 server 必要的基础变量 + 显式配置;不把父进程里的
// API key 之类无差别传给子进程。
func envForServer(overrides map[string]string) []string {
	keep := []string{"PATH", "HOME", "USERPROFILE", "USERNAME", "APPDATA", "LOCALAPPDATA",
		"SYSTEMROOT", "SystemRoot", "SystemDrive", "WINDIR",
		"COMSPEC", "ComSpec", "PATHEXT", "TEMP", "TMP", "LANG", "LC_ALL"}
	vars := map[string]string{}
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok {
			vars[k] = v
		}
	}
	for k, v := range overrides {
		vars[k] = expand(v)
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+vars[k])
	}
	return env
}

func expand(s string) string { return os.ExpandEnv(s) }
