package mmnode_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/mmnode"
)

// writeCachedScript 写一个脚本并返回根目录与 Options。
func writeCachedScript(t *testing.T, body string) (string, mmnode.Options) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "script.ts")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, mmnode.Options{Root: root, Entry: "script.ts", Cache: true}
}

// cacheFile 返回某个脚本对应的缓存文件(目录里只会有一个)。
func cacheFile(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, ".mmnode", "cache")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("缓存目录不存在: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".artifact.json") {
			return filepath.Join(dir, e.Name())
		}
	}
	t.Fatalf("缓存目录里没有产物文件: %s", dir)
	return ""
}

// 1. 第一次编译写缓存,第二次命中:产物一致,且缓存文件是合法 Artifact。
func TestCacheHit(t *testing.T) {
	root, opts := writeCachedScript(t, "export function main(): number { return 0 }\n")
	first, entry, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("首次编译失败: %v", err)
	}
	path := cacheFile(t, root)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseArtifact(t, raw); err != nil {
		t.Fatalf("缓存不是合法产物: %v", err)
	}

	second, entry2, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("命中缓存失败: %v", err)
	}
	if entry != entry2 {
		t.Fatalf("虚拟入口不一致: %q vs %q", entry, entry2)
	}
	if first.Digest != second.Digest {
		t.Fatalf("命中缓存后产物不同: %s vs %s", first.Digest, second.Digest)
	}
}

// 2. 缓存损坏只当未命中(重新编译),不能把脚本挡在门外。
func TestCacheCorruptFallsBack(t *testing.T) {
	root, opts := writeCachedScript(t, "export function main(): number { return 1 }\n")
	if _, _, err := mmnode.BuildArtifact(opts); err != nil {
		t.Fatalf("首次编译失败: %v", err)
	}
	path := cacheFile(t, root)
	if err := os.WriteFile(path, []byte("这不是 JSON"), 0o644); err != nil {
		t.Fatal(err)
	}
	art, _, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("损坏缓存应回退到编译: %v", err)
	}
	if art.Digest == "" {
		t.Fatalf("回退后的产物缺 digest: %+v", art)
	}
	// 回退编译会把缓存重新写好。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("回退后应重写缓存: %v", err)
	}
	if _, err := parseArtifact(t, raw); err != nil {
		t.Fatalf("重写的缓存不是合法产物: %v", err)
	}
}

// 3. 源码变了 key 就变:旧缓存不会被复用。
func TestCacheKeyTracksSource(t *testing.T) {
	root, opts := writeCachedScript(t, "export function main(): number { return 1 }\n")
	first, _, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("首次编译失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "script.ts"),
		[]byte("export function main(): number { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, _, err := mmnode.BuildArtifact(opts)
	if err != nil {
		t.Fatalf("二次编译失败: %v", err)
	}
	if first.Digest == second.Digest {
		t.Fatal("源码变了,产物摘要却相同:缓存 key 没有算入源码")
	}
	// 两个 key 各有一份缓存文件。
	dir := filepath.Join(root, ".mmnode", "cache")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("应有两份缓存,实际 %d", len(entries))
	}
}

// parseArtifact 是 compile.ParseArtifact 的测试包装(校验因由被测代码负责)。
func parseArtifact(t *testing.T, raw []byte) (*compile.Artifact, error) {
	t.Helper()
	return compile.ParseArtifact(raw)
}
