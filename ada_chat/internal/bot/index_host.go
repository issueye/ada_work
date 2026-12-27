package bot

// index.* 反向 handler:agent 侧 index-helper 工具经它调用桌面宿主的
// ada_index 独立进程。root 只认会话绑定解析出的机器人工作区——照
// memory identity / terminal cwd 的模式,身份与目录都由宿主决定,
// 模型自带 root 一律拒绝(不是忽略:静默忽略会让模型以为自己查的
// 是另一个目录)。工作区还须在已配置工作区集合内且真实存在。
//
// index-helper 归全局级,启停走批 B 三态覆盖:全局停用或此机器人
// 显式关时,这里返回带「回退 search_files」的明确错误;进程缺失
// 同样。首次 search/touch 自动 index.open 由插件宿主 open-once
// 保证(见 internal/plugins/index.go)。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"

	"ada_chat/internal/app"
)

// indexParams 是三条 index.* 反向方法的公共参数形状。Root 只是为了
// 检出模型自带路径并拒绝,永远不参与解析。
type indexParams struct {
	SessionID string   `json:"sessionId"`
	Root      string   `json:"root"`
	Query     string   `json:"query"`
	Limit     int      `json:"limit,omitempty"`
	Mode      string   `json:"mode,omitempty"`
	Paths     []string `json:"paths,omitempty"`
}

func decodeIndexParams(params json.RawMessage) (indexParams, error) {
	var in indexParams
	if err := json.Unmarshal(params, &in); err != nil {
		return in, fmt.Errorf("index 参数非法: %w", err)
	}
	if strings.TrimSpace(in.Root) != "" {
		return in, fmt.Errorf("index 不接受模型自带 root(%q):索引根目录由会话绑定的工作区决定", in.Root)
	}
	return in, nil
}

// indexWorkspace 解析调用方机器人与工作区并做全部校验:
//   - botID 已由会话绑定(桌面)或连接绑定(网关)确定;
//   - index-helper 对该机器人有效启用(三态覆盖折算);
//   - 工作区非空、在已配置工作区集合内、真实存在。
//
// gatewayWorkspace 非空时是网关启动规格里抄下的工作区(子 agent 的
// cwd),以它为准而不是机器人当前设置——会话实际跑在那个目录里。
func (s *Supervisor) indexWorkspace(botID int, gatewayWorkspace string) (string, error) {
	if s == nil || s.app == nil || botID <= 0 {
		return "", fmt.Errorf("无法识别调用方会话")
	}
	var root string
	var exists, enabled, configured bool
	if !s.app.OnUI(func() {
		b := s.app.BotByID(botID)
		if b == nil {
			return
		}
		exists = true
		enabled = s.app.EffectivePluginEnabled(b, app.IndexHelperPluginID)
		root = strings.TrimSpace(gatewayWorkspace)
		if root == "" {
			root = strings.TrimSpace(s.app.EffectiveWorkspace(b))
		}
		configured = root != "" && s.app.IsConfiguredWorkspace(root)
	}) {
		return "", fmt.Errorf("界面线程未响应")
	}
	if !exists {
		return "", fmt.Errorf("无法识别调用方会话:机器人 %d 不存在", botID)
	}
	if !enabled {
		return "", fmt.Errorf("%s 已停用(全局默认或此机器人覆盖),请回退 search_files", app.IndexHelperPluginID)
	}
	if root == "" {
		return "", fmt.Errorf("当前会话没有绑定机器人的工作区,index 不可用,请回退 search_files")
	}
	if !configured {
		return "", fmt.Errorf("工作区 %q 不在已配置工作区内,index 不可用,请回退 search_files", root)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("工作区路径非法: %w", err)
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return "", fmt.Errorf("工作区不存在或不是文件夹: %s,请回退 search_files", abs)
	}
	return abs, nil
}

// rpcIndex 是三条方法的共同实现:解析校验后转发插件宿主。
func (s *Supervisor) rpcIndex(ctx context.Context, botID int, gatewayWorkspace, method string, params json.RawMessage) (any, error) {
	in, err := decodeIndexParams(params)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.SessionID) == "" {
		return nil, fmt.Errorf("index 扩展缺少会话上下文")
	}
	root, err := s.indexWorkspace(botID, gatewayWorkspace)
	if err != nil {
		return nil, err
	}
	h := s.terminal.Load()
	if h == nil {
		return nil, fmt.Errorf("ada_index 桌面宿主未就绪,请回退 search_files")
	}
	switch method {
	case control.MethodIndexSearch:
		query := strings.TrimSpace(in.Query)
		if query == "" {
			return nil, fmt.Errorf("index.search 需要非空 query")
		}
		limit := in.Limit
		if limit < 0 {
			return nil, fmt.Errorf("index.search limit 不能为负")
		}
		if limit > 100 {
			limit = 100
		}
		return h.IndexSearch(ctx, root, query, limit, strings.TrimSpace(in.Mode))
	case control.MethodIndexTouch:
		paths, err := indexTouchPaths(root, in.Paths)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			// 全部是工作区之外的写:与索引无关,不打开进程直接回。
			return map[string]any{"updated": 0, "generation": 0, "ignored": true}, nil
		}
		return h.IndexTouch(ctx, root, paths)
	case control.MethodIndexStatus:
		return h.IndexStatus(ctx, root)
	default:
		return nil, fmt.Errorf("未知 index 方法 %q", method)
	}
}

// indexTouchPaths 把 touch 路径收敛成 root 内相对路径。touch 是
// fs 写后通知(fs-index-touch),路径是 fs 虚拟路径:/workspace/<rel>
// 映射到会话工作区;相对路径按 root 解析;真实绝对路径落在 root 内
// 转相对。工作区之外的路径(机器人家目录等虚拟根、逃逸路径)静默
// 丢弃——那类写与项目索引无关,报错只会让通知方刷日志;全部丢弃
// 时返回空清单,handler 直接回 ignored 不打开索引。
func indexTouchPaths(root string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("index.touch 需要非空 paths")
	}
	var out []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if rel, ok := strings.CutPrefix(filepath.ToSlash(p), "/workspace/"); ok {
			p = rel
		} else if p == "/workspace" {
			continue // 工作区本身,不是具体文件
		}
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, filepath.FromSlash(p))
		}
		abs = filepath.Clean(abs)
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == "." || rel == ".." ||
			strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, nil
}

// handleIndexDesktop 注册桌面侧 index.*:身份按会话绑定解析。
// 宿主未就绪时也注册——静态方法登记要求 handler 齐全,调用时报
// 明确错误而不是方法不存在。
func (s *Supervisor) handleIndexDesktop(r *instance, reg helloRegistrar) {
	for _, method := range []string{control.MethodIndexSearch, control.MethodIndexTouch, control.MethodIndexStatus} {
		reg.Handle(method, func(ctx context.Context, params json.RawMessage) (any, error) {
			in, err := decodeIndexParams(params)
			if err != nil {
				return nil, err
			}
			if r == nil {
				return nil, fmt.Errorf("无法识别调用方会话")
			}
			botID, err := s.bindingBot(r, in.SessionID)
			if err != nil {
				return nil, err
			}
			return s.rpcIndex(ctx, botID, "", method, params)
		})
	}
}

// handleIndexGateway 注册网关侧 index.*:机器人由连接绑定确定,
// 工作区取网关启动规格抄下的 cwd(与子 agent 实际目录一致)。
func (g *rpcLinkGateway) handleIndexGateway(reg helloRegistrar, botID int) {
	workspace := ""
	for _, spec := range g.specs {
		if spec.BotID == botID {
			workspace = spec.Workspace
			break
		}
	}
	for _, method := range []string{control.MethodIndexSearch, control.MethodIndexTouch, control.MethodIndexStatus} {
		reg.Handle(method, func(ctx context.Context, params json.RawMessage) (any, error) {
			return g.s.rpcIndex(ctx, botID, workspace, method, params)
		})
	}
}
