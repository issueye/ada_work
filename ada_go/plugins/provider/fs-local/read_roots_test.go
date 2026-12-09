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

	// 写仍然拒绝。
	if _, err := f.Write(context.Background(), seamfs.WriteRequest{Path: seamfs.Path(file), Content: []byte("x")}); err == nil {
		t.Fatal("白名单不该放开写")
	}
}
