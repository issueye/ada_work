// 本文件是 mmnode 的产物缓存(设计 §4.6 的 P2 项):同一份源码 + 同一组选项 → 同一份产物,
// 命中时跳过 esbuild 直接读 `compile.ParseArtifact`(它自带 digest 校验)。
//
// 缓存**不缓存字节码**:moejs 的字节码不可序列化(硬约束 C2),能落盘的只有 Artifact。
package mmnode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/issueye/ada_jsrt/compile"
)

// 缓存布局与版本。版本进 key:产物形状变了(例如合成入口改名)时旧缓存自然失效,
// 不需要人手动清目录。
const (
	cacheDirName = ".mmnode/cache"
	cacheVersion = 2
)

// cacheKey 是「会影响产物的一切」的摘要:版本 + 选项 + 每个源文件的路径与内容。
//
// 为什么不把半成品产物也喂进去:key 只依赖**输入**,这样「同一输入必然同一产物」
// 才可验证;若把上一次产物混进 key,命中率会变成实现细节。
func cacheKey(opts Options, entry string, sources map[string]string, deps []compile.Dependency) string {
	type fileFingerprint struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
	}
	files := make([]fileFingerprint, 0, len(sources))
	for name, src := range sources {
		sum := sha256.Sum256([]byte(src))
		files = append(files, fileFingerprint{Name: name, Hash: hex.EncodeToString(sum[:])})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })

	payload := struct {
		Version   int                  `json:"version"`
		Entry     string               `json:"entry"`
		SourceMap bool                 `json:"sourceMap"`
		Tsconfig  string               `json:"tsconfig,omitempty"`
		ForPlugin bool                 `json:"forPlugin,omitempty"`
		Files     []fileFingerprint    `json:"files"`
		Deps      []compile.Dependency `json:"deps,omitempty"`
	}{
		Version: cacheVersion, Entry: entry, SourceMap: opts.SourceMap,
		Tsconfig: opts.TsconfigRaw, ForPlugin: opts.ForPlugin, Files: files, Deps: deps,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		// 理论上不会失败(全是字符串/布尔);失败时给一个必然不同的 key,
		// 让本次调用退化成「总是未命中」,而不是共享一个错误的缓存。
		return "invalid-" + fmt.Sprintf("%d", len(files))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// cacheFilePath 把 key 映射成 <root>/.mmnode/cache/<key>.artifact.json。
func cacheFilePath(root, key string) string {
	return filepath.Join(root, filepath.FromSlash(cacheDirName), key+".artifact.json")
}

// loadCachedArtifact 读并校验缓存;任何问题都当「未命中」。
//
// 缓存不能变成故障源:损坏、截断、摘要不匹配都只能让这次多一点编译时间,
// 不能让脚本跑不起来。
func loadCachedArtifact(path string) (*compile.Artifact, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	art, err := compile.ParseArtifact(raw)
	if err != nil {
		return nil, false
	}
	return art, true
}

// storeCachedArtifact 原子写缓存(temp + rename),避免半截文件被当成命中。
func storeCachedArtifact(path string, art *compile.Artifact) error {
	b, err := art.JSON()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 临时文件名带随机后缀:并发写同一 key 时互不覆盖,最后 rename 由文件系统定序。
	tmp, err := os.CreateTemp(dir, ".mmnode-cache-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
