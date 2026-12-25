package adaindex

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// 文件发现与排除：
//   - 目录：.git、node_modules、vendor 与常见构建产物目录整棵跳过；
//   - 文件：>1MB、二进制扩展名、内容含 NUL（读时判定）跳过；
//   - .gitignore 最小实现：根与嵌套目录的 .gitignore，支持目录名、
//     通配（* ? **）、锚定（/ 前缀或含 /）、取反（! 前缀）、
//     目录限定（/ 后缀）。边界：不读 .git/info/exclude 与全局
//     gitignore，不处理字符类转义细节与已跟踪文件豁免；
//   - 符号链接不跟随（文件与目录都跳过），避免环与越界。

const maxFileBytes = 1 << 20 // 1MB

var excludedDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true,
	"dist": true, "build": true, "target": true, "out": true,
	"bin": true, "obj": true, ".next": true, ".nuxt": true,
	".cache": true, "__pycache__": true, "coverage": true,
	".terraform": true, ".venv": true, "venv": true,
}

var binaryExts = map[string]bool{
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".a": true,
	".o": true, ".obj": true, ".class": true, ".jar": true, ".war": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".bmp": true,
	".ico": true, ".webp": true, ".avif": true, ".tif": true, ".tiff": true,
	".mp3": true, ".mp4": true, ".wav": true, ".ogg": true, ".webm": true,
	".mov": true, ".avi": true, ".mkv": true, ".flac": true,
	".zip": true, ".tar": true, ".gz": true, ".bz2": true, ".xz": true,
	".7z": true, ".rar": true, ".zst": true, ".tgz": true,
	".pdf": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true,
	".ppt": true, ".pptx": true, ".woff": true, ".woff2": true,
	".ttf": true, ".otf": true, ".eot": true, ".db": true, ".sqlite": true,
	".sqlite3": true, ".bin": true, ".dat": true, ".wasm": true,
	".pyc": true, ".pyo": true, ".DS_Store": true,
}

// excludedFileName 按名字/扩展名判排除（不含大小与内容判定）。
func excludedFileName(name string) bool {
	if strings.HasSuffix(name, ".min.js") || strings.HasSuffix(name, ".min.css") {
		return true
	}
	return binaryExts[strings.ToLower(filepath.Ext(name))]
}

// isBinaryContent 以前 8KB 含 NUL 判二进制。
func isBinaryContent(data []byte) bool {
	n := len(data)
	if n > 8192 {
		n = 8192
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

// ---- .gitignore 最小实现 ----

type ignoreRule struct {
	base     string // 规则所在目录（相对 root 的斜杠路径，根为 ""）
	pattern  string
	neg      bool
	dirOnly  bool
	anchored bool
}

// ignoreSet 是按出现顺序排列的规则集，后匹配者胜（与 git 一致：
// 深层 .gitignore 的规则排在后面，覆盖浅层）。
type ignoreSet []ignoreRule

func parseGitignore(base string, data []byte) []ignoreRule {
	var rules []ignoreRule
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
			line = line[1:]
		} else {
			line = strings.TrimRight(line, " ")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
		}
		r := ignoreRule{base: base}
		if strings.HasPrefix(line, "!") {
			r.neg = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			r.anchored = true
			line = strings.TrimPrefix(line, "/")
		} else if strings.Contains(line, "/") {
			// 含中间斜杠的模式相对 .gitignore 所在目录锚定。
			r.anchored = true
		}
		if line == "" {
			continue
		}
		r.pattern = line
		rules = append(rules, r)
	}
	return rules
}

// ignored 判 rel（相对 root 斜杠路径）是否被忽略。文件在被忽略目录
// 之下也算忽略（逐级父目录按目录判定），供 touch 单路径检查用。
func (s ignoreSet) ignored(rel string, isDir bool) bool {
	ignored := false
	for _, r := range s {
		if r.matches(rel, isDir) {
			ignored = !r.neg
		}
	}
	return ignored
}

func (r ignoreRule) matches(rel string, isDir bool) bool {
	sub := rel
	if r.base != "" {
		if rel == r.base {
			return false
		}
		if !strings.HasPrefix(rel, r.base+"/") {
			return false
		}
		sub = rel[len(r.base)+1:]
	}
	// 逐级检查：任一父目录命中即整棵命中；末级按 isDir 判定。
	parts := strings.Split(sub, "/")
	for i := 1; i <= len(parts); i++ {
		prefix := strings.Join(parts[:i], "/")
		prefixIsDir := i < len(parts) || isDir
		if r.dirOnly && !prefixIsDir {
			continue
		}
		if r.anchored {
			if matchPathPattern(r.pattern, prefix) {
				return true
			}
		} else {
			// 无斜杠模式匹配任意一段名字。
			if ok, _ := path.Match(r.pattern, parts[i-1]); ok {
				return true
			}
		}
	}
	return false
}

// matchPathPattern 是带 ** 的路径通配：** 匹配零或多段，
// 其余段用 path.Match。
func matchPathPattern(pattern, p string) bool {
	return matchSegs(strings.Split(pattern, "/"), strings.Split(p, "/"))
}

func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], segs[0]); !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// ---- 目录扫描 ----

// scannedFile 是扫描发现的一个应索引文件及其 stat 快照。
type scannedFile struct {
	size    int64
	modTime int64 // UnixNano
}

// scanRoot 递归扫描 root，返回应索引文件（相对斜杠路径 → stat）。
// 只 stat 不读内容；二进制内容判定留给处理阶段。不可读目录跳过。
func scanRoot(root string) map[string]scannedFile {
	out := map[string]scannedFile{}
	var walk func(relDir string, rules ignoreSet)
	walk = func(relDir string, rules ignoreSet) {
		absDir := root
		if relDir != "" {
			absDir = filepath.Join(root, filepath.FromSlash(relDir))
		}
		if data, err := os.ReadFile(filepath.Join(absDir, ".gitignore")); err == nil {
			rules = append(append(ignoreSet{}, rules...), parseGitignore(relDir, data)...)
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			name := e.Name()
			rel := name
			if relDir != "" {
				rel = relDir + "/" + name
			}
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if e.IsDir() {
				if excludedDirs[name] || rules.ignored(rel, true) {
					continue
				}
				walk(rel, rules)
				continue
			}
			if !e.Type().IsRegular() || excludedFileName(name) || rules.ignored(rel, false) {
				continue
			}
			info, err := e.Info()
			if err != nil || info.Size() > maxFileBytes {
				continue
			}
			out[rel] = scannedFile{size: info.Size(), modTime: info.ModTime().UnixNano()}
		}
	}
	walk("", nil)
	return out
}

// pathExcluded 判单个相对路径是否被排除（touch 用）：沿途目录名、
// 文件名与各层 .gitignore。isDir 时只判目录规则。
func pathExcluded(root, rel string, isDir bool) bool {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		if i < len(parts)-1 || isDir {
			if excludedDirs[p] {
				return true
			}
		}
	}
	if !isDir && excludedFileName(parts[len(parts)-1]) {
		return true
	}
	var rules ignoreSet
	// 收集根到父目录各层 .gitignore。
	dir := ""
	for i := 0; i < len(parts); i++ {
		abs := root
		if dir != "" {
			abs = filepath.Join(root, filepath.FromSlash(dir))
		}
		if data, err := os.ReadFile(filepath.Join(abs, ".gitignore")); err == nil {
			rules = append(rules, parseGitignore(dir, data)...)
		}
		if i < len(parts)-1 {
			if dir == "" {
				dir = parts[i]
			} else {
				dir += "/" + parts[i]
			}
		}
	}
	return rules.ignored(rel, isDir)
}
