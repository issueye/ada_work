package fslocal_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	fslocal "github.com/issueye/ada_go_v2/plugins/provider/fs-local"
	workspacelocal "github.com/issueye/ada_go_v2/plugins/provider/workspace-local"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

func newFS(t *testing.T) (*fslocal.FS, string) {
	t.Helper()
	dir := t.TempDir()
	f, err := fslocal.New(fslocal.Options{Workspace: dir})
	if err != nil {
		t.Fatalf("创建 fs-local 失败: %v", err)
	}
	return f, dir
}

func ws(p string) seamfs.Path { return seamfs.Path("/workspace" + p) }

// hostVirtual 把宿主绝对路径编成 /host/...(与 text-helper 的规则一致)。
func hostVirtual(p string) seamfs.Path {
	if runtime.GOOS == "windows" {
		return seamfs.Path("/host/" + filepath.ToSlash(p))
	}
	return seamfs.Path("/host" + p)
}

func errCode(err error) seamerr.Code {
	var e *seamerr.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// 1. 写→读→编辑:版本守卫、read-before-edit。
func TestWriteReadEdit(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()

	w, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/a.txt"), Content: []byte("hello"), CreateDirs: true})
	if err != nil {
		t.Fatalf("写失败: %v", err)
	}
	if w.Version == "" {
		t.Fatalf("写应返回版本")
	}
	r, err := f.Read(ctx, seamfs.ReadRequest{Path: ws("/a.txt")})
	if err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if r.Content != "hello" || r.Version != w.Version || r.Kind != seamfs.KindText {
		t.Fatalf("读结果不正确: %+v", r)
	}

	e, err := f.Edit(ctx, seamfs.EditRequest{Path: ws("/a.txt"), IfVersion: r.Version, Old: "hello", New: "world"})
	if err != nil {
		t.Fatalf("编辑失败: %v", err)
	}
	if e.Replacements != 1 {
		t.Fatalf("应替换 1 处,实际 %d", e.Replacements)
	}
	if got, _ := f.Read(ctx, seamfs.ReadRequest{Path: ws("/a.txt")}); got.Content != "world" {
		t.Fatalf("编辑后内容不正确: %q", got.Content)
	}

	// 过期版本 → ECONFLICT,且不落盘。
	if _, err := f.Edit(ctx, seamfs.EditRequest{Path: ws("/a.txt"), IfVersion: r.Version, Old: "world", New: "x"}); err == nil || errCode(err) != seamfs.CodeConflict {
		t.Fatalf("过期版本编辑应 ECONFLICT,实际 %v", err)
	}
	if got, _ := f.Read(ctx, seamfs.ReadRequest{Path: ws("/a.txt")}); got.Content != "world" {
		t.Fatalf("冲突的编辑不应落盘: %q", got.Content)
	}
	// 缺少版本 → ECONFLICT(read-before-edit)。
	if _, err := f.Edit(ctx, seamfs.EditRequest{Path: ws("/a.txt"), Old: "world", New: "x"}); err == nil || errCode(err) != seamfs.CodeConflict {
		t.Fatalf("缺少 IfVersion 应 ECONFLICT,实际 %v", err)
	}
}

// TestDefaultTempDirUsesAdaTmp 守住 /tmp 的默认宿主落点与自动建目录：
// 新约定只认工作区根的 .ada_tmp，不再使用带连字符的旧目录名。
func TestDefaultTempDirUsesAdaTmp(t *testing.T) {
	f, dir := newFS(t)
	tmp := filepath.Join(dir, ".ada_tmp")
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{
		Path: seamfs.Path("/tmp/scratch.txt"), Content: []byte("tmp"), CreateDirs: true,
	}); err != nil {
		t.Fatalf("写 /tmp 失败: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(tmp, "scratch.txt")); err != nil || string(got) != "tmp" {
		t.Fatalf("/tmp 应落到 .ada_tmp: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ada-tmp")); !os.IsNotExist(err) {
		t.Fatalf("不应再创建旧 .ada-tmp: %v", err)
	}
}

// 2. 越界与非法路径全部拒绝。
func TestRejectsEscape(t *testing.T) {
	f, _ := newFS(t)
	bad := []seamfs.Path{
		"/workspace/../x",
		"/workspace/../../etc/passwd",
		"/user/x",
		"/plugin/x/a",
		"workspace/a",
		seamfs.Path("/workspace/a\x00b"),
	}
	for _, p := range bad {
		if _, err := f.Read(context.Background(), seamfs.ReadRequest{Path: p}); err == nil {
			t.Fatalf("非法路径应被拒绝: %q", p)
		}
	}
	// 反斜杠混用同样拒绝。
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{Path: seamfs.Path(`/workspace\a.txt`), Content: []byte("x")}); err == nil {
		t.Fatalf("反斜杠路径应被拒绝")
	}
}

// 3. 有界读/写与二进制。
func TestBoundsAndBinary(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()

	huge := make([]byte, seamfs.DefaultWriteLimit+1)
	if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/huge.txt"), Content: huge, CreateDirs: true}); err == nil || errCode(err) != seamfs.CodeTooLarge {
		t.Fatalf("超限写应 ETOOLARGE,实际 %v", err)
	}

	if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/text.txt"), Content: []byte("hello world"), CreateDirs: true}); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	r, err := f.Read(ctx, seamfs.ReadRequest{Path: ws("/text.txt"), Limit: 5})
	if err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if !r.Truncated || len(r.Content) != 5 || r.Content != "hello" {
		t.Fatalf("有界读结果不正确: %+v", r)
	}

	bin := []byte{0x00, 0x01, 0x02}
	if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/bin.bin"), Content: bin, CreateDirs: true}); err != nil {
		t.Fatalf("写二进制失败: %v", err)
	}
	if _, err := f.Read(ctx, seamfs.ReadRequest{Path: ws("/bin.bin"), Format: seamfs.FormatText}); err == nil || errCode(err) != seamfs.CodeBinary {
		t.Fatalf("二进制按文本读应 EBINARY,实际 %v", err)
	}
	br, err := f.Read(ctx, seamfs.ReadRequest{Path: ws("/bin.bin"), Format: seamfs.FormatBytes})
	if err != nil || br.Kind != seamfs.KindBinary {
		t.Fatalf("二进制按 bytes 读结果不正确: %v %+v", err, br)
	}
}

// 4. 列目录:非递归/递归/上限。
func TestList(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()
	for _, p := range []string{"/a.txt", "/sub/b.txt", "/sub/deep/c.txt"} {
		if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws(p), Content: []byte("x"), CreateDirs: true}); err != nil {
			t.Fatalf("写 %s 失败: %v", p, err)
		}
	}
	top, err := f.List(ctx, seamfs.ListRequest{Path: ws("/")})
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	if len(top) != 3 {
		t.Fatalf("非递归应返回 3 条(.ada_tmp + a.txt + sub),实际 %d: %+v", len(top), top)
	}
	recursive, err := f.List(ctx, seamfs.ListRequest{Path: ws("/"), Recursive: true})
	if err != nil {
		t.Fatalf("递归列目录失败: %v", err)
	}
	if len(recursive) != 6 {
		t.Fatalf("递归应返回 6 条(含 .ada_tmp 等 3 个目录),实际 %d: %+v", len(recursive), recursive)
	}
	if got, err := f.List(ctx, seamfs.ListRequest{Path: ws("/"), Recursive: true, Limit: 1}); err != nil || len(got) != 1 {
		t.Fatalf("Limit=1 应返回 1 条而不是报错,实际 %v len=%d", err, len(got))
	}
}

// 4.1 列子目录时条目路径必须是完整虚拟路径。
// 回归:早先 rel 是相对「被列的目录」算的,列 /workspace/sub 会给出 /workspace/b.txt。
func TestListSubdirectoryPaths(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()
	for _, p := range []string{"/sub/b.txt", "/sub/deep/c.txt"} {
		if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws(p), Content: []byte("x"), CreateDirs: true}); err != nil {
			t.Fatalf("写 %s 失败: %v", p, err)
		}
	}
	entries, err := f.List(ctx, seamfs.ListRequest{Path: ws("/sub"), Recursive: true})
	if err != nil {
		t.Fatalf("列子目录失败: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("应返回 3 条(deep、b.txt、c.txt),实际 %d: %+v", len(entries), entries)
	}
	for _, e := range entries {
		if !strings.HasPrefix(string(e.Path), "/workspace/sub/") {
			t.Fatalf("条目路径丢了子目录前缀: %q", e.Path)
		}
	}
}

// 5. 符号链接指向根外:拒绝(平台不支持创建链接时跳过)。
func TestSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatalf("写外部文件失败: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link")); err != nil {
		t.Skipf("平台无法创建符号链接: %v", err)
	}
	f, err := fslocal.New(fslocal.Options{Workspace: dir})
	if err != nil {
		t.Fatalf("创建 fs-local 失败: %v", err)
	}
	if _, err := f.Read(context.Background(), seamfs.ReadRequest{Path: ws("/link")}); err == nil {
		t.Fatalf("指向根外的符号链接应被拒绝")
	}
}

// 5.1 新文件经由根外父目录符号链接写入:必须拒绝(不能只检查已存在目标)。
func TestWriteThroughSymlinkParent(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skipf("平台无法创建符号链接: %v", err)
	}
	f, err := fslocal.New(fslocal.Options{Workspace: dir})
	if err != nil {
		t.Fatalf("创建 fs-local 失败: %v", err)
	}
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{
		Path:       ws("/link/escaped.txt"),
		Content:    []byte("x"),
		CreateDirs: true,
	}); err == nil {
		t.Fatalf("父目录符号链接指向根外时应拒绝")
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped.txt")); err == nil {
		t.Fatalf("根外文件不应被创建")
	}
}

// 6. 换行与编码:CRLF 原样返回,不做换行改写。
func TestPreservesCRLF(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()
	content := []byte("a\r\nb\r\n")
	if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/crlf.txt"), Content: content, CreateDirs: true}); err != nil {
		t.Fatalf("写失败: %v", err)
	}
	r, err := f.Read(ctx, seamfs.ReadRequest{Path: ws("/crlf.txt")})
	if err != nil {
		t.Fatalf("读失败: %v", err)
	}
	if !strings.Contains(r.Content, "\r\n") {
		t.Fatalf("读结果不应改写换行: %q", r.Content)
	}
}

func newManaged(t *testing.T, cfgRoot string, workspaces []workspacelocal.Workspace) (*fslocal.FS, *workspacelocal.Provider, *workspace.Chain) {
	t.Helper()
	chain := workspace.NewChain()
	provider, err := workspacelocal.New(workspacelocal.Options{Active: workspaces[0].ID, Workspaces: workspaces}, nil)
	if err != nil {
		t.Fatalf("创建 workspace provider 失败: %v", err)
	}
	if _, err := chain.Install(provider); err != nil {
		t.Fatalf("安装 workspace provider 失败: %v", err)
	}
	f, err := fslocal.New(fslocal.Options{
		Workspace: cfgRoot, Tmp: t.TempDir(), WorkspaceChain: chain,
	})
	if err != nil {
		t.Fatalf("创建托管 fs-local 失败: %v", err)
	}
	return f, provider, chain
}

// 7. 托管模式:/workspace 落到 provider 的根,绑定优先于 active,/tmp 仍本地。
func TestManagedWorkspace(t *testing.T) {
	root1, root2 := t.TempDir(), t.TempDir()
	f, _, _ := newManaged(t, "", []workspacelocal.Workspace{
		{ID: "alpha", Root: root1}, {ID: "beta", Root: root2},
	})
	ctx := context.Background()
	if _, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/a.txt"), Content: []byte("hello"), CreateDirs: true}); err != nil {
		t.Fatalf("托管写失败: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root1, "a.txt")); err != nil || string(data) != "hello" {
		t.Fatalf("文件应写到 alpha 根: data=%q err=%v", data, err)
	}

	bound := workspace.WithBinding(ctx, workspace.Binding{SessionID: "s1", Workspace: "beta"})
	if _, err := f.Write(bound, seamfs.WriteRequest{Path: ws("/b.txt"), Content: []byte("beta"), CreateDirs: true}); err != nil {
		t.Fatalf("绑定写失败: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root2, "b.txt")); err != nil || string(data) != "beta" {
		t.Fatalf("绑定应写到 beta 根: data=%q err=%v", data, err)
	}

	if _, err := f.Write(ctx, seamfs.WriteRequest{Path: seamfs.Path("/tmp/t.txt"), Content: []byte("tmp"), CreateDirs: true}); err != nil {
		t.Fatalf("/tmp 写失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root1, "t.txt")); err == nil {
		t.Fatalf("/tmp 不应落到工作区根")
	}
}

// 8. 托管模式仍拒绝只读工作区的写;两侧根不一致必须 ECONFLICT。
func TestManagedReadOnlyAndConflict(t *testing.T) {
	root1, root2 := t.TempDir(), t.TempDir()
	f, _, _ := newManaged(t, "", []workspacelocal.Workspace{{ID: "alpha", Root: root1, ReadOnly: true}})
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{Path: ws("/a.txt"), Content: []byte("x"), CreateDirs: true}); err == nil {
		t.Fatalf("只读工作区写应被拒绝")
	}

	bad, _, _ := newManaged(t, root2, []workspacelocal.Workspace{{ID: "alpha", Root: root1}})
	if _, err := bad.Write(context.Background(), seamfs.WriteRequest{Path: ws("/a.txt"), Content: []byte("x"), CreateDirs: true}); err == nil || errCode(err) != workspace.CodeConflict {
		t.Fatalf("根不一致应 ECONFLICT,实际 %v", err)
	}
}

// 9. 托管模式未就绪:有 seam 无 provider 且无独立根 → EUNIMPLEMENTED。
func TestManagedNotReady(t *testing.T) {
	chain := workspace.NewChain()
	f, err := fslocal.New(fslocal.Options{Tmp: t.TempDir(), WorkspaceChain: chain})
	if err != nil {
		t.Fatalf("创建托管 fs-local 失败: %v", err)
	}
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{Path: ws("/a.txt"), Content: []byte("x")}); err == nil || !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("provider 未就绪应 EUNIMPLEMENTED,实际 %v", err)
	}
	_ = f
}

// 10. /host 宿主路径:工作区内默认可读,根外默认拒绝;AllowHost 打开后读写/列目录放行。
func TestHostPaths(t *testing.T) {
	wsDir := t.TempDir()
	inside := filepath.Join(wsDir, "inside.txt")
	if err := os.WriteFile(inside, []byte("in"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	outside := filepath.Join(outDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("out"), 0o644); err != nil {
		t.Fatal(err)
	}

	closed, err := fslocal.New(fslocal.Options{Workspace: wsDir})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 工作区内的绝对路径不需要 AllowHost:交回 /workspace 解析。
	r, err := closed.Read(ctx, seamfs.ReadRequest{Path: hostVirtual(inside)})
	if err != nil || r.Content != "in" {
		t.Fatalf("工作区内绝对路径应可读: %q %v", r.Content, err)
	}

	// 根外默认拒绝,并且是明确的 EDENIED,不是底层 CreateFile 错误。
	if _, err := closed.Read(ctx, seamfs.ReadRequest{Path: hostVirtual(outside)}); err == nil || errCode(err) != seamfs.CodeDenied {
		t.Fatalf("根外路径默认应 EDENIED,实际 %v", err)
	} else if !strings.Contains(err.Error(), "不在工作区内") {
		t.Fatalf("拒绝原因应说明工作区边界: %v", err)
	}

	// 完全权限:AllowHost 打开后读、写、列目录都可用。
	open, err := fslocal.New(fslocal.Options{Workspace: wsDir, AllowHost: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := open.Read(ctx, seamfs.ReadRequest{Path: hostVirtual(outside)}); err != nil {
		t.Fatalf("AllowHost 下根外读失败: %v", err)
	}
	written := filepath.Join(outDir, "written.txt")
	if _, err := open.Write(ctx, seamfs.WriteRequest{Path: hostVirtual(written), Content: []byte("w")}); err != nil {
		t.Fatalf("AllowHost 下根外写失败: %v", err)
	}
	if data, err := os.ReadFile(written); err != nil || string(data) != "w" {
		t.Fatalf("根外写入未落盘: %q %v", data, err)
	}
	entries, err := open.List(ctx, seamfs.ListRequest{Path: hostVirtual(outDir), Limit: 10})
	if err != nil {
		t.Fatalf("AllowHost 下列目录失败: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Name == "outside.txt" {
			found = true
			if !strings.HasPrefix(string(e.Path), "/host/") {
				t.Fatalf("宿主路径应显示为 /host/...: %q", e.Path)
			}
		}
	}
	if !found {
		t.Fatalf("根外列目录应包含 outside.txt: %+v", entries)
	}

	// 受保护目录:读仍可,写/编辑一律拒绝(完全权限也不改插件/运行时)。
	guarded, err := fslocal.New(fslocal.Options{Workspace: wsDir, AllowHost: true, ProtectHost: []string{outDir}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guarded.Read(ctx, seamfs.ReadRequest{Path: hostVirtual(outside)}); err != nil {
		t.Fatalf("受保护目录的读不应被拦: %v", err)
	}
	if _, err := guarded.Write(ctx, seamfs.WriteRequest{Path: hostVirtual(filepath.Join(outDir, "blocked.txt")), Content: []byte("x")}); err == nil || errCode(err) != seamfs.CodeDenied {
		t.Fatalf("受保护目录的写应 EDENIED,实际 %v", err)
	}
}

// seedWalkTree 生成足够多的文件,让「遍历」有可观察的耗时窗口。
// 文件内容带 7KB 前缀:List 的 kindFor 会读文件前缀,Search 会整读比较,
// 两者都真的碰磁盘,不是空目录遍历。
func seedWalkTree(t *testing.T, dir string, n int) {
	t.Helper()
	body := []byte(strings.Repeat("package x\n", 700))
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, fmt.Sprintf("f%04d.go", i))
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatalf("写测试文件失败: %v", err)
		}
	}
}

// walkProbe 先热身再测一次遍历耗时;太快时跳过,避免用绝对时间做断言。
func walkProbe(t *testing.T, run func(context.Context) error) time.Duration {
	t.Helper()
	if err := run(context.Background()); err != nil {
		t.Fatalf("热身遍历失败: %v", err)
	}
	start := time.Now()
	if err := run(context.Background()); err != nil {
		t.Fatalf("探测遍历失败: %v", err)
	}
	return time.Since(start)
}

// TestListStopsOnCancel 守住「取消要在大目录遍历中途生效」:
// fs 宿主调用在 JS 运行时的工作协程上同步执行,遍历不查 ctx 的话,
// 一次慢 list 会独占运行时,后续工具只能排队超时,最后报运行时损坏。
func TestListStopsOnCancel(t *testing.T) {
	f, dir := newFS(t)
	seedWalkTree(t, dir, 600)
	probe := walkProbe(t, func(ctx context.Context) error {
		_, err := f.List(ctx, seamfs.ListRequest{Path: ws("/"), Recursive: true, Limit: 10000})
		return err
	})
	if probe < 25*time.Millisecond {
		t.Skipf("测试树遍历太快(%s),跳过中途取消断言", probe)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(probe/4, cancel)
	defer cancel()
	start := time.Now()
	_, err := f.List(ctx, seamfs.ListRequest{Path: ws("/"), Recursive: true, Limit: 10000})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("取消后仍返回了完整列表(耗时 %s)", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应映射成 context.Canceled: %v", err)
	}
	if elapsed >= probe {
		t.Fatalf("取消没有打断遍历: 已取消 %s,正常遍历 %s", elapsed, probe)
	}
}

// TestSearchStopsOnCancel 与 List 同理:全树搜索是同步遍历,必须能在
// 中途被工具超时/取消打断。
func TestSearchStopsOnCancel(t *testing.T) {
	f, dir := newFS(t)
	seedWalkTree(t, dir, 600)
	probe := walkProbe(t, func(ctx context.Context) error {
		_, err := f.Search(ctx, seamfs.SearchRequest{Path: ws("/"), Query: "no-such-symbol-anywhere", Limit: 50})
		return err
	})
	if probe < 25*time.Millisecond {
		t.Skipf("测试树搜索太快(%s),跳过中途取消断言", probe)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(probe/4, cancel)
	defer cancel()
	start := time.Now()
	_, err := f.Search(ctx, seamfs.SearchRequest{Path: ws("/"), Query: "no-such-symbol-anywhere", Limit: 50})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("取消后仍返回了搜索结果(耗时 %s)", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应映射成 context.Canceled: %v", err)
	}
	if elapsed >= probe {
		t.Fatalf("取消没有打断搜索: 已取消 %s,正常搜索 %s", elapsed, probe)
	}
}

// edit 未命中必须给可操作原因:CRLF 差异与相近行位置。
// TestEditCRLFNormalize 守住 CRLF 文件用 LF 的 old/new 直接编辑成功,
// 写回保持 CRLF 并在 Note 明示归一(不再要求模型发 \r\n)。
func TestEditCRLFNormalize(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()
	w, err := f.Write(ctx, seamfs.WriteRequest{Path: ws("/c.txt"), Content: []byte("line1\r\nfunc main() {}\r\n"), CreateDirs: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.Edit(ctx, seamfs.EditRequest{Path: ws("/c.txt"), IfVersion: w.Version, Old: "line1\nfunc main() {}", New: "line1\nfunc main() { println(1) }"})
	if err != nil {
		t.Fatalf("CRLF 文件 LF old 应自动归一成功: %v", err)
	}
	if res.Replacements != 1 || !strings.Contains(res.Note, "CRLF") {
		t.Fatalf("应明示 CRLF 归一: %+v", res)
	}
	got, err := f.Read(ctx, seamfs.ReadRequest{Path: ws("/c.txt")})
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Content) != "line1\r\nfunc main() { println(1) }\r\n" {
		t.Fatalf("写回应保持 CRLF: %q", got.Content)
	}
}

// TestEditNormalizeVariants 覆盖 LF 文件 old 带 \r、字面转义 old、
// 混合换行明示、未命中附相近行原文片段。
func TestEditNormalizeVariants(t *testing.T) {
	f, _ := newFS(t)
	ctx := context.Background()
	write := func(name, content string) seamfs.Version {
		w, err := f.Write(ctx, seamfs.WriteRequest{Path: ws(name), Content: []byte(content), CreateDirs: true})
		if err != nil {
			t.Fatal(err)
		}
		return w.Version
	}
	// LF 文件、old 带 CRLF:去 \r 匹配。
	v := write("/lf.txt", "a\nb\n")
	if _, err := f.Edit(ctx, seamfs.EditRequest{Path: ws("/lf.txt"), IfVersion: v, Old: "a\r\nb", New: "a\r\nc"}); err != nil {
		t.Fatalf("LF 文件 CRLF old 应归一: %v", err)
	}
	// 字面转义 old(两字符 \r\n、\t):还原后匹配 CRLF 文件。
	v = write("/lit.txt", "x\r\n\ty := 1\r\n")
	res, err := f.Edit(ctx, seamfs.EditRequest{Path: ws("/lit.txt"), IfVersion: v, Old: `x\r\n\ty := 1`, New: "x\n\ty := 2"})
	if err != nil {
		t.Fatalf("字面转义 old 应还原匹配: %v", err)
	}
	if !strings.Contains(res.Note, "字面转义") {
		t.Fatalf("应明示字面转义还原: %+v", res)
	}
	// 混合换行:按命中种类转换并明示。
	v = write("/mix.txt", "a\r\nb\nc\r\n")
	res, err = f.Edit(ctx, seamfs.EditRequest{Path: ws("/mix.txt"), IfVersion: v, Old: "b\nc", New: "b\ncc"})
	if err != nil {
		t.Fatalf("混合换行应按命中种类编辑: %v", err)
	}
	if !strings.Contains(res.Note, "混合换行") {
		t.Fatalf("混合换行应明示: %+v", res)
	}
	// 未命中:附相近行原文片段(行号+原文)。
	v = write("/miss.txt", "line1\nfunc main() {}\n")
	_, err = f.Edit(ctx, seamfs.EditRequest{Path: ws("/miss.txt"), IfVersion: v, Old: "func main() { }", New: "x"})
	if err == nil || !strings.Contains(err.Error(), "原文如下") || !strings.Contains(err.Error(), "2: func main() {}") {
		t.Fatalf("未命中应附相近行原文: %v", err)
	}
}
