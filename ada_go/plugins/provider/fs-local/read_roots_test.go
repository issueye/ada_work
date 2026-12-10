package fslocal_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	fslocal "github.com/issueye/ada_go_v2/plugins/provider/fs-local"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
)

func TestReadRootsAbsolute(t *testing.T) {
	ws := t.TempDir()
	ext := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ext, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(ext, "x", "a.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := fslocal.New(fslocal.Options{Workspace: ws, ReadRoots: []string{ext}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.Read(context.Background(), seamfs.ReadRequest{Path: seamfs.Path(file)})
	if err != nil {
		t.Fatalf("绝对路径读应放行: %v", err)
	}
	if res.Content != "hi" {
		t.Fatalf("内容不对: %q", res.Content)
	}

	// 列目录:作用域根本身也要能读(技能扫描就是从根开始的)。
	entries, err := f.List(context.Background(), seamfs.ListRequest{Path: seamfs.Path(ext)})
	if err != nil {
		t.Fatalf("列目录应放行: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("应列出 x")
	}

	// 写仍然拒绝:只读白名单不放开写。
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{Path: seamfs.Path(file), Content: []byte("x")}); err == nil {
		t.Fatal("白名单不该放开写")
	}
}

// TestWriteRootsAbsolute 守住可写白名单:与只读白名单对称,只在写/编辑时生效,
// 并且不因为「能写」就把读放全。
func TestWriteRootsAbsolute(t *testing.T) {
	ws := t.TempDir()
	ext := t.TempDir()

	f, err := fslocal.New(fslocal.Options{Workspace: ws, ReadRoots: []string{ext}, WriteRoots: []string{ext}})
	if err != nil {
		t.Fatal(err)
	}
	// 新目录 + 新文件:第一次建技能就是这个形态(createDirs)。
	skill := filepath.Join(ext, "skills", "guide", "SKILL.md")
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{
		Path: seamfs.Path(skill), Content: []byte("# 指南"), CreateDirs: true,
	}); err != nil {
		t.Fatalf("可写白名单内的绝对路径应放行: %v", err)
	}
	got, err := os.ReadFile(skill)
	if err != nil || string(got) != "# 指南" {
		t.Fatalf("文件应真实落盘: %q %v", got, err)
	}

	// 白名单外:写仍拒绝。
	outside := filepath.Join(t.TempDir(), "nope.txt")
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{
		Path: seamfs.Path(outside), Content: []byte("x"),
	}); err == nil {
		t.Fatal("白名单外的绝对路径不该可写")
	}

	// 走 .. 试图穿出白名单:拒绝。
	escape := filepath.Join(ext, "..", "escape.txt")
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{
		Path: seamfs.Path(escape), Content: []byte("x"), CreateDirs: true,
	}); err == nil {
		t.Fatal("越界路径不该可写")
	}
}
