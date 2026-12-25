// Package fslocal 是 fs seam 的本地实现:虚拟路径映射到根目录、
// 越界拒绝、有界读、原子写、版本守卫、精确替换。
//
// 它不是安全边界的全部:策略(只读/工作区写)由 plugins/policy/fs-sandbox 装饰器负责;
// 这里只保证「不会因为实现漏洞绕过根目录」。
package fslocal

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// ProviderName 是 provider 名与插件 id。
const ProviderName = "fs-local"

// workspaceTempDirName 是 /tmp 的默认宿主落点：工作区下的 .ada_tmp。
const workspaceTempDirName = ".ada_tmp"

// hostMount 是宿主绝对路径的虚拟根:Windows 的 E:\x 编码为 /host/E:/x,
// 其它平台 /home/x 编码为 /host/home/x。它默认关闭,由权限档位显式打开。
const hostMount = "/host"

// Options 配置根目录。
type Options struct {
	// Workspace 是独立模式的 /workspace 根;托管模式下可为空。
	Workspace string
	// Tmp 是 /tmp 的宿主根目录;为空时放在 Workspace 下的 .ada_tmp。
	// 托管模式且 Workspace 为空时必须显式给出,避免把 /tmp 落到进程 cwd。
	Tmp string
	// WorkspaceChain 非 nil 时启用托管模式:优先用 workspace 服务解析 /workspace。
	WorkspaceChain *workspace.Chain
	// AllowHost 打开 /host/<宿主绝对路径>:权限档位为完全权限时才由宿主打开。
	// 它是「允许访问工作区以外的文件」的显式开关,默认关闭。
	AllowHost bool
	// ProtectHost 是允许访问宿主路径时仍禁止写入的目录(插件/运行时)。
	// 读不拦;写/编辑命中这些目录一律 EDENIED,对应「极危险操作」。
	ProtectHost []string
	// ReadRoots 是「可按宿主绝对路径只读访问」的目录(技能目录常在工作区之外,
	// 虚拟根表达不了)。只放开读与列目录。
	ReadRoots []string
	// WriteRoots 是「可按宿主绝对路径写入」的目录,与 ReadRoots 对称。
	//
	// 为什么需要它:技能这一层不再有虚拟根,新建技能要往 <工作区>/.ada/skills
	// 这种绝对路径写。白名单只放行写与编辑,且只由宿主按自己算出来的技能目录注入
	// (见 platform/host/cli);工作区其它位置仍走 /workspace 的沙箱与符号链接检查。
	WriteRoots []string
}

// FS 是本地实现。
type FS struct {
	workspace   string
	tmp         string
	resolvedWS  string
	resolvedTmp string
	wschain     *workspace.Chain
	allowHost   bool
	protectHost []string
	readRoots   []string
	writeRoots  []string
}

// New 创建实现;根目录必须是绝对路径。
func New(opts Options) (*FS, error) {
	if opts.Workspace == "" && opts.WorkspaceChain == nil {
		return nil, seamfs.Invalid("fs-local: Workspace 不能为空(或启用 workspace 托管模式)")
	}
	var ws string
	var err error
	if opts.Workspace != "" {
		ws, err = filepath.Abs(opts.Workspace)
		if err != nil {
			return nil, seamfs.Invalid(fmt.Sprintf("fs-local: Workspace 非法: %v", err))
		}
	}
	tmp := opts.Tmp
	if tmp == "" {
		if ws == "" {
			return nil, seamfs.Invalid("fs-local: 托管模式且 Workspace 为空时必须配置 tmp")
		}
		tmp = filepath.Join(ws, workspaceTempDirName)
	}
	tmp, err = filepath.Abs(tmp)
	if err != nil {
		return nil, seamfs.Invalid(fmt.Sprintf("fs-local: Tmp 非法: %v", err))
	}
	// 子进程的 TEMP/TMP/TMPDIR 会直接指向这里；先把目录落好，第一个临时文件
	// （包括不传 createDirs 的写入）才能成功。secureTarget 对不存在的根会拒绝写入，
	// 所以不能等到 Write 时再建。
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, seamfs.Invalid(fmt.Sprintf("fs-local: 创建临时目录失败: %v", err))
	}
	var protect []string
	for _, p := range opts.ProtectHost {
		if strings.TrimSpace(p) == "" {
			continue
		}
		abs, perr := filepath.Abs(p)
		if perr != nil {
			return nil, seamfs.Invalid(fmt.Sprintf("fs-local: 受保护目录非法: %v", perr))
		}
		protect = append(protect, filepath.Clean(abs))
	}
	f := &FS{workspace: ws, tmp: tmp, wschain: opts.WorkspaceChain, allowHost: opts.AllowHost, protectHost: protect}
	f.readRoots = normalizeRoots(opts.ReadRoots)
	f.writeRoots = normalizeRoots(opts.WriteRoots)
	f.resolvedWS = resolvedOrSelf(ws)
	f.resolvedTmp = resolvedOrSelf(tmp)
	return f, nil
}

// Name 返回 provider 名。
func (f *FS) Name() string { return ProviderName }

// Root 返回 /workspace 的宿主根,供 node:fs 安装时使用。
//
// 托管模式下按当前 workspace 绑定解析;独立模式直接用配置的 workspace。
func (f *FS) Root(ctx context.Context) (string, error) {
	if f.wschain != nil {
		if svc, err := f.wschain.Get(); err == nil {
			target, rerr := svc.ResolveHost(ctx, workspace.OpRead, workspace.MountRoot)
			if rerr != nil {
				return "", rerr
			}
			return target.Root, nil
		}
	}
	if f.workspace == "" {
		return "", seamfs.Invalid("fs-local: 没有可用的 workspace 根")
	}
	return f.workspace, nil
}

// resolve 把虚拟路径解析成宿主路径;任何越界都返回 EDENIED(source=sandbox)。
//
// 托管模式优先问 workspace 服务;只有服务在位但 provider 尚未就绪且本机仍配置了
// 根时才回退到独立模式。两者根不一致时 fail-closed,避免读写落到不同目录。
func (f *FS) resolve(ctx context.Context, op workspace.Op, v seamfs.Path) (host string, root string, err error) {
	s := string(v)
	if s == "" {
		return "", "", seamfs.Invalid("fs-local: 路径不能为空")
	}
	if strings.ContainsRune(s, 0) {
		return "", "", seamfs.Invalid("fs-local: 路径包含 NUL")
	}
	// 只读白名单优先:命中就能用宿主绝对路径读书,不受虚拟根限制。
	// 放在最前面是因为绝对路径可能不带前导 /(Windows 盘符),下面那几条
	// 虚拟路径的检查会直接把它当非法。
	if host, root, ok, err := f.resolveReadRoot(op, s); ok {
		return host, root, err
	}
	if host, root, ok, err := f.resolveWriteRoot(op, s); ok {
		return host, root, err
	}
	if strings.Contains(s, `\`) {
		return "", "", seamfs.Invalid("fs-local: 路径不能包含反斜杠")
	}
	if !strings.HasPrefix(s, "/") {
		return "", "", seamfs.Invalid("fs-local: 虚拟路径必须以 / 开头")
	}
	clean := path.Clean(s)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("路径越界: %s", s))
	}
	if clean == hostMount || strings.HasPrefix(clean, hostMount+"/") {
		return f.resolveHost(ctx, op, clean)
	}

	// 托管模式只接管 /workspace;/tmp 仍由本 provider 自己拥有。
	if f.wschain != nil && (clean == workspace.MountRoot || strings.HasPrefix(clean, workspace.MountRoot+"/")) {
		svc, gerr := f.wschain.Get()
		if gerr != nil {
			if f.workspace == "" {
				return "", "", gerr
			}
			// 已配置独立根:provider 尚未安装时保持旧行为;provider 出现后自动托管。
		} else {
			target, rerr := svc.ResolveHost(ctx, op, clean)
			if rerr != nil {
				return "", "", rerr
			}
			if f.workspace != "" && !sameDirectory(f.workspace, target.Root) {
				return "", "", workspace.Conflict("fs-local: 配置的 workspace 与 workspace 服务根不一致")
			}
			return target.Host, target.Root, nil
		}
	}

	var prefix, rel string
	switch {
	case clean == "/workspace" || strings.HasPrefix(clean, "/workspace/"):
		root = f.workspace
		prefix = "/workspace"
		rel = strings.TrimPrefix(clean, prefix)
	case clean == "/tmp" || strings.HasPrefix(clean, "/tmp/"):
		root = f.tmp
		prefix = "/tmp"
		rel = strings.TrimPrefix(clean, prefix)
	default:
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("不支持的虚拟根: %s", clean))
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		rel = "."
	}
	host = filepath.Join(root, filepath.FromSlash(rel))
	if !within(root, host) {
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("路径越界: %s", s))
	}

	// 符号链接:目标存在时解析它;目标不存在时解析「最深的已存在祖先」。
	// 只检查最终路径的 EvalSymlinks 会在「新文件 + 父目录是根外链接」时漏掉。
	target, err := secureTarget(root, host)
	if err != nil {
		return "", "", err
	}
	return target, root, nil
}

// resolveHost 处理 /host/<宿主绝对路径>。它只做三件事:
//
//  1. 解码成宿主绝对路径(Windows 盘符 / POSIX 绝对路径);
//  2. 落在工作区/临时目录里的绝对路径交回原根内解析,复用符号链接与越界检查;
//  3. 根外路径只在 allowHost 打开时放行(完全权限档位),否则明确拒绝。
func (f *FS) resolveHost(ctx context.Context, op workspace.Op, v string) (string, string, error) {
	rel := strings.TrimPrefix(v, hostMount)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "", "", seamfs.Denied("sandbox", "宿主路径不能为空")
	}
	host, ok := hostPathFromSlash(rel)
	if !ok {
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("不支持的宿主路径: %s", v))
	}
	host = filepath.Clean(host)
	if !filepath.IsAbs(host) {
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("宿主路径不是绝对路径: %s", v))
	}
	// 「完全权限」也不允许改插件/运行时目录:读可以,写/编辑拒绝。
	if op.Mutating() && f.hostProtected(host) {
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("宿主路径 %s 属于插件/运行时目录,拒绝写入", filepath.ToSlash(host)))
	}

	// 工作区内的绝对路径:走原来的 /workspace 解析,继续享受根内符号链接检查,
	// 结果也继续显示为 /workspace,不因为写法不同而换一套权限。
	if f.workspace != "" && withinPath(f.workspace, host) {
		relWS, rerr := filepath.Rel(f.workspace, host)
		if rerr == nil {
			return f.resolve(ctx, op, seamfs.Path(path.Join("/workspace", filepath.ToSlash(relWS))))
		}
	}
	if withinPath(f.tmp, host) {
		relTmp, rerr := filepath.Rel(f.tmp, host)
		if rerr == nil {
			return f.resolve(ctx, op, seamfs.Path(path.Join("/tmp", filepath.ToSlash(relTmp))))
		}
	}
	if !f.allowHost {
		return "", "", seamfs.Denied("sandbox", fmt.Sprintf("宿主路径 %s 不在工作区内;当前权限只允许访问工作区", filepath.ToSlash(host)))
	}
	return host, hostRoot(host), nil
}

// hostPathFromSlash 把 /host 后面的相对段还原成宿主绝对路径。
// Windows 必须是盘符路径(UNC 暂不支持);其它平台补一个前导 /。
func hostPathFromSlash(rel string) (string, bool) {
	if runtime.GOOS == "windows" {
		if len(rel) < 2 || rel[1] != ':' {
			return "", false
		}
		if len(rel) == 2 {
			rel += "/" // 盘符根 E: → E:/
		}
		return filepath.FromSlash(rel), true
	}
	return "/" + rel, true
}

// hostRoot 返回宿主路径的挂载根:Windows 是盘符根,其它平台是文件系统根。
// 它只用于 List/Search 把结果拼回 /host/... 的虚拟路径。
func hostRoot(host string) string {
	if runtime.GOOS == "windows" {
		if vol := filepath.VolumeName(host); vol != "" {
			return vol + string(filepath.Separator)
		}
	}
	return string(filepath.Separator)
}

// resolveReadRoot 处理「宿主绝对路径的只读访问」。
//
// 只在读与列目录时生效:写/编辑继续走虚拟根与沙箱策略,所以这份白名单不会
// 变成第二条写入通道。虚拟根(/workspace、/tmp、/host)不在这里处理——
// 它们各有解析与越界检查,让绝对路径插一脚会带来「同一路径两种根」的歧义。
func (f *FS) resolveReadRoot(op workspace.Op, raw string) (host, root string, matched bool, err error) {
	if (op != workspace.OpRead && op != workspace.OpList) || len(f.readRoots) == 0 {
		return "", "", false, nil
	}
	norm := strings.ReplaceAll(raw, "\\", "/")
	for _, v := range []string{workspace.MountRoot, "/tmp", hostMount} {
		if norm == v || strings.HasPrefix(norm, v+"/") {
			return "", "", false, nil
		}
	}
	hostPath := filepath.FromSlash(norm)
	if !filepath.IsAbs(hostPath) {
		return "", "", false, nil
	}
	for _, r := range f.readRoots {
		if !withinPath(r, hostPath) {
			continue
		}
		// 白名单目录本身还不存在(用户从没建过技能):没有可解析的符号链接,
		// 直接放行。否则 secureTarget 会把「根不存在」判成「父目录指向根外」,
		// 让一个空作用域报 EDENIED——技能清单会因此多出一条吓人的噪音。
		if _, serr := os.Stat(r); serr != nil {
			return hostPath, r, true, nil
		}
		target, terr := secureTarget(r, hostPath)
		if terr != nil {
			return "", "", true, terr
		}
		return target, r, true, nil
	}
	// 绝对路径但不在白名单里:交回虚拟根逻辑,由它给出「不支持的虚拟根」。
	return "", "", false, nil
}

// resolveWriteRoot 处理「宿主绝对路径的可写访问」。
//
// 与 resolveReadRoot 对称,但只在写与编辑时生效:读走只读白名单(那两张表由宿主
// 分别注入,读白名单里不会有写白名单之外的东西)。同样跳过虚拟根——它们各有自己的
// 解析与越界检查,让绝对路径插一脚会出现「同一路径两种根」的歧义。
func (f *FS) resolveWriteRoot(op workspace.Op, raw string) (host, root string, matched bool, err error) {
	if (op != workspace.OpWrite && op != workspace.OpEdit) || len(f.writeRoots) == 0 {
		return "", "", false, nil
	}
	norm := strings.ReplaceAll(raw, "\\", "/")
	for _, v := range []string{workspace.MountRoot, "/tmp", hostMount} {
		if norm == v || strings.HasPrefix(norm, v+"/") {
			return "", "", false, nil
		}
	}
	hostPath := filepath.FromSlash(norm)
	if !filepath.IsAbs(hostPath) {
		return "", "", false, nil
	}
	for _, r := range f.writeRoots {
		if !withinPath(r, hostPath) {
			continue
		}
		// 根还不存在(用户第一次建技能)时没有可解析的符号链接:交给调用方
		// 按 createDirs 去建。与只读白名单同一套判断,避免两边的行为分叉。
		if _, serr := os.Stat(r); serr != nil {
			return hostPath, r, true, nil
		}
		target, terr := secureTarget(r, hostPath)
		if terr != nil {
			return "", "", true, terr
		}
		return target, r, true, nil
	}
	// 绝对路径但不在写白名单里:交回虚拟根逻辑,由它给出「不支持的虚拟根」。
	return "", "", false, nil
}

// normalizeRoots 把白名单目录规整成绝对、去重的形式;非法项丢弃。
func normalizeRoots(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, p := range in {
		if abs, err := filepath.Abs(strings.TrimSpace(p)); err == nil {
			abs = filepath.Clean(abs)
			if key := strings.ToLower(abs); !seen[key] {
				seen[key] = true
				out = append(out, abs)
			}
		}
	}
	return out
}

// withinPath 是 within 的大小写不敏感版本(仅 Windows):宿主路径的盘符/目录
// 大小写常与配置不一致,不能因此把工作区内的路径判成根外。
func withinPath(root, p string) bool {
	if runtime.GOOS == "windows" {
		root, p = strings.ToLower(root), strings.ToLower(p)
	}
	return within(root, p)
}

// hostProtected 判断宿主路径是否落在受保护目录里。
func (f *FS) hostProtected(host string) bool {
	for _, p := range f.protectHost {
		if withinPath(p, host) {
			return true
		}
	}
	return false
}

// secureTarget 返回一个解析掉符号链接、且确定在 root 内的宿主路径。
//
// 对不存在的目标,逐级向上找已存在祖先并解析它,再把缺失的相对段拼回;
// 这样 Write 的父目录链接不会把临时文件/rename 带到根外。
func secureTarget(root, host string) (string, error) {
	resolvedRoot := resolvedOrSelf(root)
	if target, err := filepath.EvalSymlinks(host); err == nil {
		if !within(resolvedRoot, target) {
			return "", seamfs.Denied("sandbox", fmt.Sprintf("符号链接指向根外: %s", host))
		}
		return target, nil
	}

	cur := host
	var missing []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		// 先把当前段记为「缺失」,再判断父目录是否存在:
		// 父目录存在时,当前段仍要拼回最终路径。
		missing = append(missing, filepath.Base(cur))
		if _, err := os.Lstat(parent); err == nil {
			resolvedParent, err := filepath.EvalSymlinks(parent)
			if err != nil {
				return "", err
			}
			if !within(resolvedRoot, resolvedParent) {
				return "", seamfs.Denied("sandbox", fmt.Sprintf("路径父目录指向根外: %s", host))
			}
			parts := append([]string{resolvedParent}, reverse(missing)...)
			return filepath.Join(parts...), nil
		}
		cur = parent
	}
	return host, nil
}

func reverse(in []string) []string {
	out := make([]string, len(in))
	for i := range in {
		out[i] = in[len(in)-1-i]
	}
	return out
}

func resolvedOrSelf(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// sameDirectory 用 os.SameFile 比较两个目录,避免大小写/符号链接导致的误判。
func sameDirectory(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (f *FS) checkCtx(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "调用已取消", err)
	}
	return nil
}

// Stat 返回文件信息。
func (f *FS) Stat(ctx context.Context, p seamfs.Path) (seamfs.FileInfo, error) {
	if err := f.checkCtx(ctx); err != nil {
		return seamfs.FileInfo{}, err
	}
	host, _, err := f.resolve(ctx, workspace.OpRead, p)
	if err != nil {
		return seamfs.FileInfo{}, err
	}
	st, err := os.Stat(host)
	if err != nil {
		if os.IsNotExist(err) {
			return seamfs.FileInfo{}, seamfs.NotFound(p)
		}
		return seamfs.FileInfo{}, err
	}
	if st.IsDir() {
		return seamfs.FileInfo{Path: p, Kind: seamfs.KindDir, Size: 0, ModTime: st.ModTime()}, nil
	}
	version, err := versionFor(host)
	if err != nil {
		return seamfs.FileInfo{}, err
	}
	return seamfs.FileInfo{Path: p, Kind: kindFor(host, prefixBytes(host)), Size: st.Size(), ModTime: st.ModTime(), Version: version}, nil
}

// Read 有界读;offset/limit 越界返回 EINVALID。
func (f *FS) Read(ctx context.Context, req seamfs.ReadRequest) (seamfs.ReadResult, error) {
	if err := f.checkCtx(ctx); err != nil {
		return seamfs.ReadResult{}, err
	}
	if req.Offset < 0 {
		return seamfs.ReadResult{}, seamfs.Invalid("fs-local: offset 不能为负")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = seamfs.DefaultReadLimit
	}
	host, _, err := f.resolve(ctx, workspace.OpRead, req.Path)
	if err != nil {
		return seamfs.ReadResult{}, err
	}
	st, err := os.Stat(host)
	if err != nil {
		if os.IsNotExist(err) {
			return seamfs.ReadResult{}, seamfs.NotFound(req.Path)
		}
		return seamfs.ReadResult{}, err
	}
	if st.IsDir() {
		return seamfs.ReadResult{}, &seamerr.Error{Code: seamfs.CodeIsDir, Provider: ProviderName, Message: fmt.Sprintf("是目录: %s", req.Path)}
	}

	fh, err := os.Open(host)
	if err != nil {
		return seamfs.ReadResult{}, err
	}
	defer fh.Close()
	if req.Offset > 0 {
		if _, err := fh.Seek(req.Offset, io.SeekStart); err != nil {
			return seamfs.ReadResult{}, err
		}
	}
	buf := make([]byte, limit+1)
	n, rerr := io.ReadFull(fh, buf)
	if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
		return seamfs.ReadResult{}, rerr
	}
	truncated := int64(n) > limit
	content := buf[:int64(n)]
	if truncated {
		content = content[:limit]
	}

	kind := kindFor(host, prefixBytes(host))
	format := req.Format
	if format == "" {
		format = seamfs.FormatAuto
	}
	var out string
	if format == seamfs.FormatBytes {
		out = base64.StdEncoding.EncodeToString(content)
	} else {
		if kind != seamfs.KindText {
			return seamfs.ReadResult{}, &seamerr.Error{Code: seamfs.CodeBinary, Provider: ProviderName,
				Message: fmt.Sprintf("不是文本文件: %s(%s)", req.Path, kind)}
		}
		out = string(content)
	}
	version, err := versionFor(host)
	if err != nil {
		return seamfs.ReadResult{}, err
	}
	return seamfs.ReadResult{
		Content: out, Truncated: truncated, Version: version,
		Kind: kind, MimeType: mimeFor(host), Size: st.Size(),
	}, nil
}

// Write 原子写:临时文件 + rename;失败不留半文件。
func (f *FS) Write(ctx context.Context, req seamfs.WriteRequest) (seamfs.WriteResult, error) {
	if err := f.checkCtx(ctx); err != nil {
		return seamfs.WriteResult{}, err
	}
	if int64(len(req.Content)) > seamfs.DefaultWriteLimit {
		return seamfs.WriteResult{}, seamfs.TooLarge(fmt.Sprintf("写入超过上限(%d)", seamfs.DefaultWriteLimit))
	}
	host, _, err := f.resolve(ctx, workspace.OpWrite, req.Path)
	if err != nil {
		return seamfs.WriteResult{}, err
	}
	dir := filepath.Dir(host)
	if req.CreateDirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return seamfs.WriteResult{}, err
		}
	}
	if req.IfVersion != "" {
		current, err := versionFor(host)
		if err != nil {
			return seamfs.WriteResult{}, seamfs.Conflict(fmt.Sprintf("版本守卫失败(无法读取当前版本): %s", req.Path))
		}
		if current != req.IfVersion {
			return seamfs.WriteResult{}, seamfs.Conflict(fmt.Sprintf("版本已变化: %s", req.Path))
		}
	}

	tmp, err := os.CreateTemp(dir, ".ada-write-*")
	if err != nil {
		return seamfs.WriteResult{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(req.Content); err != nil {
		tmp.Close()
		return seamfs.WriteResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return seamfs.WriteResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return seamfs.WriteResult{}, err
	}
	if err := os.Rename(tmpName, host); err != nil {
		return seamfs.WriteResult{}, err
	}
	version, err := versionFor(host)
	if err != nil {
		return seamfs.WriteResult{}, err
	}
	return seamfs.WriteResult{Version: version, Size: int64(len(req.Content))}, nil
}

// Edit 精确替换:必须带 IfVersion(read-before-edit);多处命中需 All。
func (f *FS) Edit(ctx context.Context, req seamfs.EditRequest) (seamfs.EditResult, error) {
	if err := f.checkCtx(ctx); err != nil {
		return seamfs.EditResult{}, err
	}
	if req.IfVersion == "" {
		return seamfs.EditResult{}, seamfs.Conflict("缺少 IfVersion:必须先读后写")
	}
	if req.Old == "" {
		return seamfs.EditResult{}, seamfs.Invalid("fs-local: Old 不能为空")
	}
	host, _, err := f.resolve(ctx, workspace.OpEdit, req.Path)
	if err != nil {
		return seamfs.EditResult{}, err
	}
	info, err := os.Stat(host)
	if err != nil {
		if os.IsNotExist(err) {
			return seamfs.EditResult{}, seamfs.NotFound(req.Path)
		}
		return seamfs.EditResult{}, err
	}
	if info.Size() > seamfs.DefaultWriteLimit {
		return seamfs.EditResult{}, seamfs.TooLarge("文件超过编辑上限")
	}
	current, err := versionFor(host)
	if err != nil {
		return seamfs.EditResult{}, err
	}
	if current != req.IfVersion {
		return seamfs.EditResult{}, seamfs.Conflict("版本已变化")
	}
	content, err := os.ReadFile(host)
	if err != nil {
		return seamfs.EditResult{}, err
	}
	text := string(content)
	count := strings.Count(text, req.Old)
	if count == 0 {
		return seamfs.EditResult{}, seamfs.Invalid(editMissHint(text, req.Old))
	}
	if count > 1 && !req.All {
		return seamfs.EditResult{}, seamfs.Invalid(fmt.Sprintf("命中 %d 处,需要 All=true", count))
	}
	replaced := strings.Replace(text, req.Old, req.New, 1)
	if req.All {
		replaced = strings.ReplaceAll(text, req.Old, req.New)
	}
	write, err := f.Write(ctx, seamfs.WriteRequest{Path: req.Path, Content: []byte(replaced), IfVersion: req.IfVersion})
	if err != nil {
		return seamfs.EditResult{}, err
	}
	return seamfs.EditResult{Replacements: count, Version: write.Version}, nil
}

// List 列目录;递归受 MaxDepth 限制,最多返回 Limit 条(默认 2000)。
//
// Limit 是「本次返回的条数上限」而不是错误阈值:目录更大时返回前 Limit 条,
// 而不是让调用方永远拿不到列表。需要完整结果时由调用方显式增大 Limit。
func (f *FS) List(ctx context.Context, req seamfs.ListRequest) ([]seamfs.DirEntry, error) {
	if err := f.checkCtx(ctx); err != nil {
		return nil, err
	}
	host, root, err := f.resolve(ctx, workspace.OpList, req.Path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(host)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, seamfs.NotFound(req.Path)
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, &seamerr.Error{Code: seamfs.CodeNotDir, Provider: ProviderName, Message: fmt.Sprintf("不是目录: %s", req.Path)}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = seamfs.DefaultListLimit
	}
	depth := 1
	if req.Recursive {
		depth = req.MaxDepth
		if depth <= 0 {
			depth = 32
		}
	}
	virtualRoot := virtualPrefix(root, f)

	var out []seamfs.DirEntry
	err = filepath.WalkDir(host, func(p string, d os.DirEntry, err error) error {
		// 遍历可能很长(大目录/递归列目录),而调用方(JS 运行时)在同一个
		// 工作协程上同步等它返回:每进一个条目检查一次取消,才能让工具超时
		// 及时收尾,不至于把整个运行时钉死。
		if cerr := f.checkCtx(ctx); cerr != nil {
			return cerr
		}
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(host, p)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		curDepth := strings.Count(filepath.ToSlash(rel), "/") + 1
		if curDepth > depth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info2, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		vp := seamfs.Path(virtualRoot + "/" + filepath.ToSlash(mustRel(root, p)))
		kind := seamfs.KindOther
		if d.IsDir() {
			kind = seamfs.KindDir
		} else {
			kind = kindFor(p, prefixBytes(p))
		}
		out = append(out, seamfs.DirEntry{Path: vp, Name: d.Name(), Kind: kind, Size: info2.Size()})
		if len(out) >= limit {
			return errListLimit
		}
		return nil
	})
	if err == errListLimit {
		// 命中上限不是失败:保留已收集的前 limit 条,排序后返回。
		err = nil
	}
	if err != nil {
		return nil, err
	}
	if len(out) > limit {
		out = out[:limit]
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

var errListLimit = fmt.Errorf("fs-local: 列表超过上限")

func virtualPrefix(root string, f *FS) string {
	clean := filepath.Clean(root)
	if clean == filepath.Clean(f.tmp) {
		return "/tmp"
	}
	if f.workspace != "" && clean == filepath.Clean(f.workspace) {
		return "/workspace"
	}
	// 宿主根:Windows 的 E:\ 编成 /host/E:,其它平台的 / 编成 /host。
	mount := strings.TrimSuffix(filepath.ToSlash(clean), "/")
	if runtime.GOOS == "windows" {
		return hostMount + "/" + mount
	}
	return hostMount + mount
}

// Search 在工作区/临时目录内按字面量搜索文本文件。
//
// 只搜索文本;单文件读取上限 1 MiB;命中数量受 req.Limit 限制(默认 200)。
func (f *FS) Search(ctx context.Context, req seamfs.SearchRequest) (seamfs.SearchResult, error) {
	if err := f.checkCtx(ctx); err != nil {
		return seamfs.SearchResult{}, err
	}
	if req.Query == "" {
		return seamfs.SearchResult{}, seamfs.Invalid("fs-local: 搜索词不能为空")
	}
	host, root, err := f.resolve(ctx, workspace.OpSearch, req.Path)
	if err != nil {
		return seamfs.SearchResult{}, err
	}
	info, err := os.Stat(host)
	if err != nil {
		if os.IsNotExist(err) {
			return seamfs.SearchResult{}, seamfs.NotFound(req.Path)
		}
		return seamfs.SearchResult{}, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 200
	}
	virtualRoot := virtualPrefix(root, f)

	var matches []seamfs.SearchMatch
	addFile := func(p string) error {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !bytes.Contains(data, []byte(req.Query)) {
			return nil
		}
		if kindFor(p, prefixBytes(p)) != seamfs.KindText {
			return nil
		}
		vp := seamfs.Path(virtualRoot + "/" + filepath.ToSlash(mustRel(root, p)))
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, req.Query) {
				matches = append(matches, seamfs.SearchMatch{Path: vp, Line: i + 1, Text: strings.TrimSpace(line)})
				if len(matches) >= limit {
					return errSearchLimit
				}
			}
		}
		return nil
	}

	if info.IsDir() {
		err = filepath.WalkDir(host, func(p string, d os.DirEntry, werr error) error {
			// 与 List 同理:全树搜索是同步遍历,逐条检查 ctx 才能被工具超时
			// 及时打断;否则搜索会一直跑到遍历结束,独占 JS 运行时。
			if cerr := f.checkCtx(ctx); cerr != nil {
				return cerr
			}
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				return nil
			}
			if info2, ierr := d.Info(); ierr == nil && info2.Size() > seamfs.DefaultReadLimit {
				return nil
			}
			return addFile(p)
		})
	} else {
		if cerr := f.checkCtx(ctx); cerr != nil {
			return seamfs.SearchResult{}, cerr
		}
		err = addFile(host)
	}
	if err == errSearchLimit {
		err = nil
	}
	if err != nil {
		return seamfs.SearchResult{}, err
	}
	return seamfs.SearchResult{Matches: matches}, nil
}

// errSearchLimit 用于停止 WalkDir,不是对外错误。
var errSearchLimit = errors.New("fs-local: 搜索结果达到上限")

func mustRel(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return rel
}

// versionFor 计算版本凭证(有界:最多读 1 MiB 参与哈希)。
func versionFor(host string) (seamfs.Version, error) {
	st, err := os.Stat(host)
	if err != nil {
		return "", err
	}
	content := prefixBytes(host)
	return seamfs.VersionOf(content, st.ModTime(), st.Size()), nil
}

// prefixBytes 读取文件前 1 MiB(有界,版本与类型探测共用)。
func prefixBytes(host string) []byte {
	fh, err := os.Open(host)
	if err != nil {
		return nil
	}
	defer fh.Close()
	buf := make([]byte, seamfs.DefaultReadLimit)
	n, _ := io.ReadFull(fh, buf)
	return buf[:n]
}

var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".svg": true,
}

var mimeByExt = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".svg": "image/svg+xml", ".json": "application/json",
	".md": "text/markdown", ".go": "text/plain", ".ts": "text/plain", ".txt": "text/plain",
	".log": "text/plain", ".yaml": "text/yaml", ".yml": "text/yaml",
}

func kindFor(host string, prefix []byte) seamfs.FileKind {
	if imageExts[strings.ToLower(filepath.Ext(host))] {
		return seamfs.KindImage
	}
	if !utf8.Valid(prefix) {
		return seamfs.KindBinary
	}
	for _, b := range prefix {
		if b == 0 {
			return seamfs.KindBinary
		}
	}
	return seamfs.KindText
}

func mimeFor(host string) string {
	if m := mimeByExt[strings.ToLower(filepath.Ext(host))]; m != "" {
		return m
	}
	return "text/plain"
}

// Plugin 返回 fs-local 插件:inject fs seam,把本地实现安装进 Chain。
//
// workspace 是可选依赖:旧 preset 没有 workspace 栈时完全按自己的根工作。
func Plugin() contract.Plugin {
	return contract.Func(ProviderName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamfs.Chain](ctx, "fs")
		if err != nil {
			return nil, err
		}
		var wschain *workspace.Chain
		if v, ok := ctx.TryService(workspace.ServiceName); ok {
			if ch, ok := v.(*workspace.Chain); ok {
				wschain = ch
			}
		}
		workspaceCfg := cfg.String("workspace")
		if wschain != nil && workspaceCfg != "" {
			if svc, gerr := wschain.Get(); gerr == nil {
				target, rerr := svc.ResolveHost(ctx.Context(), workspace.OpRead, workspace.MountRoot)
				if rerr != nil {
					return nil, rerr
				}
				abs, aerr := filepath.Abs(workspaceCfg)
				if aerr != nil || !sameDirectory(abs, target.Root) {
					return nil, workspace.Conflict("fs-local: 配置的 workspace 与 workspace 服务根不一致")
				}
			}
		}
		impl, err := New(Options{
			Workspace:      workspaceCfg,
			Tmp:            cfg.String("tmp"),
			WorkspaceChain: wschain,
			AllowHost:      cfg.Bool("allowHost"),
			ProtectHost:    cfg.Strings("protectHost"),
			ReadRoots:      cfg.Strings("readRoots"),
			WriteRoots:     cfg.Strings("writeRoots"),
		})
		if err != nil {
			return nil, err
		}
		return chain.Install(impl)
	}).WithInject("fs").WithOptional(workspace.ServiceName)
}

// editMissHint 给未命中一个可操作的原因:换行符不一致、或最相近的一行在哪。
// 只报「未命中」时模型只能整文件重读或盲试,真实会话里为此多花了多轮 shell 排查。
func editMissHint(text, old string) string {
	base := "fs-local: 未命中待替换内容"
	// 换行归一后能命中:明确指出是 CRLF/LF 差异,并告诉模型按文件实际换行重发。
	lf := func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
	if strings.Contains(lf(text), lf(old)) {
		if strings.Contains(text, "\r\n") {
			return base + ":换行归一后可命中,文件是 CRLF 而 old 里是 LF;请把 old/new 的换行改成 \\r\\n 后重发,或先 read_file 核对原文"
		}
		return base + ":换行归一后可命中,文件是 LF 而 old 里带 \\r;请去掉 old/new 里的 \\r 后重发"
	}
	// 找 old 首个非空行在文件中的相近行(去空白后互为前缀/包含),给行号与原文片段。
	probe := ""
	for _, line := range strings.Split(old, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			probe = t
			break
		}
	}
	if probe != "" {
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			t := strings.TrimSpace(line)
			if t == "" {
				continue
			}
			if strings.Contains(t, probe) || strings.Contains(probe, t) || commonPrefixRunes(t, probe) >= 8 {
				snip := t
				if r := []rune(snip); len(r) > 120 {
					snip = string(r[:120]) + "…"
				}
				return fmt.Sprintf("%s:第 %d 行有相近内容 %q;old 必须与文件逐字一致(含缩进与换行),请 read_file 该处后按原文重发", base, i+1, snip)
			}
		}
	}
	return base + ":old 的首行在文件中也找不到;请先 read_file 核对路径与原文,不要原样重试"
}

// commonPrefixRunes 数两行共同前缀长度:缩进/空格差异的相近行靠它定位。
func commonPrefixRunes(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	n := 0
	for n < len(ra) && n < len(rb) && ra[n] == rb[n] {
		n++
	}
	return n
}
