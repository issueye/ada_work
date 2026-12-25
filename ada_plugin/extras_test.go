package ada_plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeExtra(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExtrasDigestNoneAndCovered(t *testing.T) {
	dir := t.TempDir()
	writeExtra(t, dir, "plugin.json", "{}")
	writeExtra(t, dir, SignatureFile, "{}")
	writeExtra(t, dir, "plugin.ts", "export {}")
	writeExtra(t, dir, "ui/ui.manifest.json", "{}")
	writeExtra(t, dir, "ui/Hello.module.js", "x")
	if err := os.MkdirAll(filepath.Join(dir, "empty", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	covered := UICoveredPaths("ui", &Manifest{Files: []FileEntry{{Name: "Hello.module.js"}}})
	covered["plugin.ts"] = true
	got, err := ExtrasDigest(dir, covered, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("无附加文件应返回空摘要,得到 %q(空目录不进摘要)", got)
	}
	// UI 目录里清单外的文件是附加文件。
	writeExtra(t, dir, "ui/stray.bin", "y")
	got, err = ExtrasDigest(dir, covered, 0, 0)
	if err != nil || !IsDigest(got) {
		t.Fatalf("清单外文件应进摘要: %q %v", got, err)
	}
}

func TestExtrasDigestDeterministicAndTamper(t *testing.T) {
	mk := func(order []string) string {
		dir := t.TempDir()
		writeExtra(t, dir, "plugin.json", "{}")
		bodies := map[string]string{
			"data/model.bin": "weights", "README.md": "hi",
			".hidden": "h", "a/b/c.txt": "deep",
		}
		for _, name := range order {
			writeExtra(t, dir, name, bodies[name])
		}
		d, err := ExtrasDigest(dir, nil, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d1 := mk([]string{"data/model.bin", "README.md", ".hidden", "a/b/c.txt"})
	d2 := mk([]string{"a/b/c.txt", ".hidden", "README.md", "data/model.bin"})
	if d1 != d2 {
		t.Fatalf("创建顺序不应影响摘要: %s != %s", d1, d2)
	}

	dir := t.TempDir()
	writeExtra(t, dir, "plugin.json", "{}")
	writeExtra(t, dir, "data/model.bin", "weights")
	before, err := ExtrasDigest(dir, nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	writeExtra(t, dir, "data/model.bin", "tampered")
	after, _ := ExtrasDigest(dir, nil, 0, 0)
	if after == before {
		t.Fatal("附加文件内容被改应改变摘要")
	}
	if err := os.Rename(filepath.Join(dir, "data", "model.bin"),
		filepath.Join(dir, "data", "other.bin")); err != nil {
		t.Fatal(err)
	}
	renamed, _ := ExtrasDigest(dir, nil, 0, 0)
	if renamed == after {
		t.Fatal("附加文件改名应改变摘要(路径进摘要)")
	}
}

func TestExtrasDigestRejects(t *testing.T) {
	dir := t.TempDir()
	writeExtra(t, dir, "plugin.json", "{}")
	writeExtra(t, dir, "big.bin", strings.Repeat("x", 64))
	if _, err := ExtrasDigest(dir, nil, 0, 16); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超大附加文件应拒绝: %v", err)
	}
	writeExtra(t, dir, "two.txt", "y")
	if _, err := ExtrasDigest(dir, nil, 1, 0); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("附加文件数超限应拒绝: %v", err)
	}

	linkDir := t.TempDir()
	writeExtra(t, linkDir, "plugin.json", "{}")
	if err := os.Symlink(filepath.Join(dir, "big.bin"), filepath.Join(linkDir, "link.bin")); err != nil {
		t.Skipf("平台无法创建符号链接: %v", err)
	}
	if _, err := ExtrasDigest(linkDir, nil, 0, 0); err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("符号链接应拒绝: %v", err)
	}
}

func TestExtrasDigestCaseFoldDuplicate(t *testing.T) {
	dir := t.TempDir()
	writeExtra(t, dir, "plugin.json", "{}")
	writeExtra(t, dir, "Data.bin", "a")
	writeExtra(t, dir, "data.bin", "b")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 3 {
		t.Skip("大小写不敏感文件系统无法造重名")
	}
	if _, err := ExtrasDigest(dir, nil, 0, 0); err == nil || !strings.Contains(err.Error(), "重名") {
		t.Fatalf("大小写折叠重名应拒绝: %v", err)
	}
}
