package tsxbc

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// ErrModulePathEscape is returned when a module path would resolve outside
// the module root (the plugin's own directory / FS / bundle): a leading
// "../" after cleaning, an absolute path, a drive-letter path, or a symlink
// inside the root that points out of it. ada_tsx fork addition: upstream
// mygo-tsx trusted the app's own sources and joined paths unchecked, which
// is not safe for third-party plugin packages.
var ErrModulePathEscape = errors.New("tsx: module path escapes the module root")

// CleanModPath normalizes a module path to slash form and cleans it. It
// does not by itself guarantee containment; use ValidateModPath for any
// path that came from plugin code (an import specifier, a bundle entry).
func CleanModPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "./")
	return path.Clean(p)
}

// ValidateModPath cleans p and rejects anything that is not a plain
// relative path inside the module root: empty, ".", absolute ("/x"),
// drive-letter ("C:/x"), NUL-bearing, or escaping via "..". Backslashes
// are treated as separators first, so "..\\secret" cannot slip past on
// Windows where filepath would honor them.
func ValidateModPath(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: %q", ErrModulePathEscape, p)
	}
	slash := strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(slash, "/") || hasDrivePrefix(slash) {
		return "", fmt.Errorf("%w: %q is absolute", ErrModulePathEscape, p)
	}
	c := path.Clean(slash)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("%w: %q", ErrModulePathEscape, p)
	}
	return c, nil
}

func hasDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// ResolveModPath resolves an import specifier against the importing
// module's directory (baseDir, "" or "." for the root) and validates
// containment. A result of "." means the root directory itself (the caller
// expands it to index candidates). Bare specifiers ("utils.ts") resolve
// against the root, as upstream did; virtual modules ("mygo/ui") are the
// caller's to intercept before this.
func ResolveModPath(baseDir, spec string) (string, error) {
	if spec == "" || strings.ContainsRune(spec, 0) {
		return "", fmt.Errorf("%w: %q", ErrModulePathEscape, spec)
	}
	slash := strings.ReplaceAll(spec, "\\", "/")
	if strings.HasPrefix(slash, "/") || hasDrivePrefix(slash) {
		return "", fmt.Errorf("%w: %q is absolute", ErrModulePathEscape, spec)
	}
	var raw string
	if strings.HasPrefix(slash, "./") || strings.HasPrefix(slash, "../") || slash == "." || slash == ".." {
		if baseDir == "" || baseDir == "." {
			raw = path.Clean(slash)
		} else {
			raw = path.Clean(path.Join(baseDir, slash))
		}
	} else {
		raw = path.Clean(slash)
	}
	if raw == "." {
		return ".", nil
	}
	if raw == ".." || strings.HasPrefix(raw, "../") {
		return "", fmt.Errorf("%w: %q", ErrModulePathEscape, spec)
	}
	return raw, nil
}

// ModuleCandidates expands a resolved module path to the files tried for
// it: the path itself, then extension and index fallbacks when it has no
// extension. Every candidate of a contained path is contained.
func ModuleCandidates(raw string) []string {
	if raw == "." {
		return []string{"index.tsx", "index.ts", "index.jsx", "index.js"}
	}
	candidates := []string{raw}
	if path.Ext(raw) == "" {
		candidates = append(candidates,
			raw+".tsx", raw+".ts", raw+".jsx", raw+".js",
			raw+"/index.tsx", raw+"/index.ts", raw+"/index.js",
		)
	}
	return candidates
}

// ContainedJoin joins a validated module path onto a directory root and
// verifies the result stays inside the root, including through symlinks:
// if the target exists, its fully resolved path must remain under the
// fully resolved root. (A symlink swapped in between this check and the
// caller's read is a TOCTOU race the host's plugin directory permissions
// have to cover; the lexical check still bounds the path itself.)
func ContainedJoin(root, modPath string) (string, error) {
	p, err := ValidateModPath(modPath)
	if err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(absRoot, filepath.FromSlash(p))
	if !withinDir(absRoot, joined) {
		return "", fmt.Errorf("%w: %q", ErrModulePathEscape, modPath)
	}
	if resolved, err := filepath.EvalSymlinks(joined); err == nil {
		resolvedRoot := absRoot
		if rr, err := filepath.EvalSymlinks(absRoot); err == nil {
			resolvedRoot = rr
		}
		if !withinDir(resolvedRoot, resolved) {
			return "", fmt.Errorf("%w: %q resolves outside the module root", ErrModulePathEscape, modPath)
		}
		return resolved, nil
	}
	return joined, nil
}

func withinDir(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
