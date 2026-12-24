// Package hostmod 是 ada:fs 的贡献者:shim 与方法实现随 seam/fs 一起
// 维护,bridge 不再认识 fs 命名空间。住 seam 的子包而不是 seam 本身,
// 是为了守住「seam 包只放类型/错误/事件名」(AGENTS §5.1)与行数预算;
// 实现只经 seam 的 Chain 调用,策略装饰器(沙箱/workspace/caps/审批)
// 照常生效,本包不直接碰文件系统。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:fs 的宿主模块贡献。
// fs 服务缺席时模块不进模块表(静态 import 失败),与迁移前一致。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "fs",
		ShimJS: `const host = globalThis.__adaHost;
export function read(path) { return JSON.parse(host.dispatch("fs", "read", JSON.stringify({ path: String(path) }))).value; }
export function write(path, content, createDirs) { host.dispatch("fs", "write", JSON.stringify({ path: String(path), content: String(content), createDirs: !!createDirs })); }
export function edit(path, old, newText, all) { return JSON.parse(host.dispatch("fs", "edit", JSON.stringify({ path: String(path), old: String(old), new: String(newText), all: !!all }))).replacements; }
export function search(query, path, limit) { return JSON.parse(host.dispatch("fs", "search", JSON.stringify({ query: String(query), path: String(path || "/workspace"), limit: Number(limit) || 0 }))); }
export function list(path, recursive, limit) { return JSON.parse(host.dispatch("fs", "list", JSON.stringify({ path: String(path || "/workspace"), recursive: !!recursive, limit: Number(limit) || 0 }))); }
`,
		AvailableWhen: func(lookup pluginhost.ServiceLookup) bool {
			_, ok := lookup("fs")
			return ok
		},
		PermissionsWhen: nodePermissions,
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(call), nil
		},
	}
}

// nodePermissions 把 fs/workspace 的现有策略翻译成 node:fs 运行时权限。
//
// 规则与迁移前 bridge 的实现保持一致:
//   - fs/workspace 链上有策略时,node:fs 不开放(必须走 ada:fs,避免绕过策略);
//   - 没有策略时,以 fs 链的根为 /workspace,读开放,写按 workspace 当前根决定;
//   - 路径白名单固定为 /workspace/**,不额外放宽。
func nodePermissions(ctx context.Context, lookup pluginhost.ServiceLookup) *pluginhost.Permissions {
	var fsChain *fs.Chain
	if v, ok := lookup("fs"); ok {
		fsChain, _ = v.(*fs.Chain)
	}
	if fsChain == nil || len(fsChain.Applied()) > 0 {
		return nil
	}
	write := true
	if v, ok := lookup(workspace.ServiceName); ok {
		if ch, ok := v.(*workspace.Chain); ok {
			if len(ch.Applied()) > 0 {
				return nil
			}
			if svc, err := ch.Get(); err == nil {
				if info, ierr := svc.Current(ctx); ierr != nil || info.ReadOnly {
					write = false
				}
			} else {
				write = false
			}
		}
	}
	root, err := fsChain.Root(ctx)
	if err != nil || root == "" {
		return nil
	}
	return &pluginhost.Permissions{
		Root: root, Mount: "/workspace", Cwd: "/workspace",
		Write: write, Allow: []string{"/workspace/**"},
	}
}

// chain 在调用时取 fs 服务链:注册是静态的,服务装配是动态的。
func chain(call pluginhost.CallInfo) (*fs.Chain, error) {
	if call.Services != nil {
		if v, ok := call.Services("fs"); ok {
			if ch, ok := v.(*fs.Chain); ok && ch != nil {
				return ch, nil
			}
		}
	}
	return nil, fmt.Errorf("fs 服务不可用")
}

func impl(call pluginhost.CallInfo) (fs.FS, error) {
	ch, err := chain(call)
	if err != nil {
		return nil, err
	}
	return ch.Get()
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	switch method {
	case "read":
		var req struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("fs.read 的参数不是合法 JSON: %w", err)
		}
		if req.Path == "" {
			return nil, fmt.Errorf("fs.read 路径必须是非空字符串")
		}
		svc, err := impl(info)
		if err != nil {
			return nil, err
		}
		res, err := svc.Read(ctx, fs.ReadRequest{Path: fs.Path(req.Path)})
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Value string `json:"value"`
		}{Value: res.Content})
	case "write":
		var req struct {
			Path       string `json:"path"`
			Content    string `json:"content"`
			CreateDirs bool   `json:"createDirs"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("fs.write 的参数不是合法 JSON: %w", err)
		}
		if req.Path == "" {
			return nil, fmt.Errorf("fs.write 路径必须是非空字符串")
		}
		svc, err := impl(info)
		if err != nil {
			return nil, err
		}
		if _, err := svc.Write(ctx, fs.WriteRequest{
			Path: fs.Path(req.Path), Content: []byte(req.Content), CreateDirs: req.CreateDirs,
		}); err != nil {
			return nil, err
		}
		return []byte("{}"), nil
	case "edit":
		var req struct {
			Path string `json:"path"`
			Old  string `json:"old"`
			New  string `json:"new"`
			All  bool   `json:"all"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("fs.edit 的参数不是合法 JSON: %w", err)
		}
		if req.Path == "" {
			return nil, fmt.Errorf("fs.edit 路径非法")
		}
		if req.Old == "" {
			return nil, fmt.Errorf("fs.edit old 不能为空")
		}
		svc, err := impl(info)
		if err != nil {
			return nil, err
		}
		read, err := svc.Read(ctx, fs.ReadRequest{Path: fs.Path(req.Path)})
		if err != nil {
			return nil, err
		}
		res, err := svc.Edit(ctx, fs.EditRequest{
			Path: fs.Path(req.Path), IfVersion: read.Version, Old: req.Old, New: req.New, All: req.All,
		})
		if err != nil {
			return nil, err
		}
		return json.Marshal(struct {
			Replacements int `json:"replacements"`
		}{Replacements: res.Replacements})
	case "search":
		var req struct {
			Query string `json:"query"`
			Path  string `json:"path"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("fs.search 的参数不是合法 JSON: %w", err)
		}
		if req.Query == "" {
			return nil, fmt.Errorf("fs.search query 不能为空")
		}
		svc, err := impl(info)
		if err != nil {
			return nil, err
		}
		res, err := svc.Search(ctx, fs.SearchRequest{Path: fs.Path(workspacePath(req.Path)), Query: req.Query, Limit: req.Limit})
		if err != nil {
			return nil, err
		}
		// 空结果必须是 [] 而不是 null:TS 侧直接读 matches.length,
		// JSON null 会变成 null 并抛 TypeError(用户侧表现为「工具没有跑完」)。
		matches := res.Matches
		if matches == nil {
			matches = []fs.SearchMatch{}
		}
		return json.Marshal(matches)
	case "list":
		var req struct {
			Path      string `json:"path"`
			Recursive bool   `json:"recursive"`
			Limit     int    `json:"limit"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("fs.list 的参数不是合法 JSON: %w", err)
		}
		svc, err := impl(info)
		if err != nil {
			return nil, err
		}
		entries, err := svc.List(ctx, fs.ListRequest{Path: fs.Path(workspacePath(req.Path)), Recursive: req.Recursive, Limit: req.Limit})
		if err != nil {
			return nil, err
		}
		// 空目录同理:给 TS 一个 [] 而不是 null。
		if entries == nil {
			entries = []fs.DirEntry{}
		}
		return json.Marshal(entries)
	default:
		return nil, fmt.Errorf("ada:fs 没有方法 %q", method)
	}
}

// workspacePath 把相对路径补到 /workspace 下;本来就是绝对路径的不动。
//
// ada:fs 的虚拟路径一律以 / 开头;Windows 盘符路径(C:\... 或 C:/...)不以 / 开头,
// 但它已经是绝对路径。若再补一次 /workspace,provider 会拿到 /workspace/C:\...
// 这种非法串(表现为 EINVALID「路径不能包含反斜杠」),技能作用域的只读白名单
// (宿主绝对路径)就会整条失效。
func workspacePath(p string) string {
	if strings.HasPrefix(p, "/") || filepath.IsAbs(filepath.FromSlash(p)) {
		return p
	}
	return "/workspace/" + p
}
