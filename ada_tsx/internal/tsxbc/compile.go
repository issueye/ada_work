//go:build !mygo_tsx_prebuilt

package tsxbc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/MoeForge/moejs/bytecode"
	"github.com/MoeForge/moejs/compiler"
	"github.com/MoeForge/moejs/engine"
	"github.com/MoeForge/moejs/syntax"
)

func init() {
	engine.SetCompiler(compiler.Hook{})
}

// BuildOptions configures AOT precompilation of a TSX/TypeScript app into a
// binary .moebc bytecode bundle for production builds.
type BuildOptions struct {
	FS    fs.FS
	Dir   string
	Entry string
	// Entries lists additional entry modules to include in the bundle
	// (plugin component tables: every component module must be in the
	// bundle even though nothing imports the others). Entry remains
	// the bundle's primary entry.
	Entries    []string
	Source     string
	Modules    map[string]string
	KeepSource bool
	// VirtualExports optionally overrides the export names validated for virtual
	// modules ("mygo/ui", "mygo/app"). If nil, all imported names are accepted.
	VirtualExports map[string][]string
}

// SyntaxError reports a TSX/TypeScript/JavaScript parse or compile error with
// 1-based file, line, and column.
type SyntaxError struct {
	File    string
	Line    int
	Column  int
	Message string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s:%d:%d: SyntaxError: %s", e.File, e.Line, e.Column, e.Message)
}

// BuildBundle transpiles and compiles an entire TSX/TypeScript module graph
// into compact, verified .moebc binary bytecode.
func BuildBundle(opts BuildOptions) ([]byte, error) {
	readSource := func(modPath string) (string, error) {
		p, err := ValidateModPath(modPath)
		if err != nil {
			return "", err
		}
		if opts.Modules != nil {
			if src, ok := opts.Modules[p]; ok {
				return src, nil
			}
			if src, ok := opts.Modules["./"+p]; ok {
				return src, nil
			}
		}
		if opts.Source != "" && (p == "App.tsx" || p == CleanModPath(opts.Entry)) {
			return opts.Source, nil
		}
		if opts.Dir != "" {
			joined, err := ContainedJoin(opts.Dir, p)
			if err != nil {
				return "", err
			}
			data, err := os.ReadFile(joined)
			if err == nil {
				return string(data), nil
			}
		}
		if opts.FS != nil {
			data, err := fs.ReadFile(opts.FS, p)
			if err == nil {
				return string(data), nil
			}
		}
		return "", fmt.Errorf("tsx: file %q not found", p)
	}

	resolvePath := func(baseDir, spec string) (string, error) {
		raw, err := ResolveModPath(baseDir, spec)
		if err != nil {
			return "", err
		}
		for _, c := range ModuleCandidates(raw) {
			if _, err := readSource(c); err == nil {
				return c, nil
			} else if errors.Is(err, ErrModulePathEscape) {
				return "", err
			}
		}
		return "", fmt.Errorf("tsx: module %q not found", spec)
	}

	entryPath := CleanModPath(opts.Entry)
	if opts.Entry == "" {
		if opts.Source != "" {
			entryPath = "App.tsx"
		} else {
			entryPath = "App.tsx"
			for _, cand := range []string{"App.tsx", "main.tsx", "index.tsx", "app.tsx", "main.ts", "index.ts"} {
				if _, err := readSource(cand); err == nil {
					entryPath = cand
					break
				}
			}
		}
	}

	collected := make(map[string]*Module)
	var visit func(modPath string) (*Module, error)
	visit = func(modPath string) (*Module, error) {
		p, err := ValidateModPath(modPath)
		if err != nil {
			return nil, err
		}
		if cm, ok := collected[p]; ok {
			return cm, nil
		}
		src, err := readSource(p)
		if err != nil {
			return nil, err
		}
		cm, err := CompileSourceModule(p, src, strings.ToLower(path.Ext(p)))
		if err != nil {
			return nil, err
		}
		collected[p] = cm

		if cm.Code.Module != nil && cm.Code.Module.Links != nil {
			base := path.Dir(p)
			for _, req := range cm.Code.Module.Links.Requests {
				spec := req.Specifier
				if isVirtualSpec(spec) {
					continue
				}
				target, err := resolvePath(base, spec)
				if err != nil {
					return nil, fmt.Errorf("%s:%d:%d: %w", p, req.Line, req.Col, err)
				}
				if _, err := visit(target); err != nil {
					return nil, err
				}
			}
		}
		return cm, nil
	}

	entryMod, err := visit(entryPath)
	if err != nil {
		return nil, err
	}
	for _, extra := range opts.Entries {
		p := CleanModPath(extra)
		if p == "" || p == entryPath {
			continue
		}
		if _, err := visit(p); err != nil {
			return nil, err
		}
	}

	byCode := make(map[*bytecode.Function]string, len(collected))
	for name, cm := range collected {
		byCode[cm.Code] = name
	}

	virtualFor := func(spec string) *bytecode.Function {
		if opts.VirtualExports != nil {
			if names, ok := opts.VirtualExports[spec]; ok {
				return BuildGlobalExportModule(spec, "__v_"+spec, names)
			}
		}
		return BuildGlobalExportModule(spec, "__v_"+spec, collectImportedNames(collected, spec))
	}
	virtCache := map[string]*bytecode.Function{}
	getVirt := func(spec string) *bytecode.Function {
		if fn, ok := virtCache[spec]; ok {
			return fn
		}
		fn := virtualFor(spec)
		virtCache[spec] = fn
		return fn
	}

	linkOpts := engine.LinkOptions{
		Resolve: func(referrer *bytecode.Function, request int) (*bytecode.Function, error) {
			spec := referrer.Module.Links.Requests[request].Specifier
			if isVirtualSpec(spec) {
				return getVirt(spec), nil
			}
			base := path.Dir(byCode[referrer])
			target, err := resolvePath(base, spec)
			if err != nil {
				return nil, err
			}
			return collected[target].Code, nil
		},
		EarlyExports: func(code *bytecode.Function) (*bytecode.Function, error) {
			cm := collected[byCode[code]]
			if cm == nil {
				return nil, errors.New("tsx: unknown module for early exports")
			}
			return CompileEarlyExports(cm)
		},
	}
	// Link every entry graph: validates imports per component and
	// generates EarlyExports variants for cyclic graphs reachable only
	// from a non-primary entry (mounted later by module name).
	if _, err = engine.LinkModules(entryMod.Code, linkOpts); err != nil {
		return nil, err
	}
	for _, extra := range opts.Entries {
		p := CleanModPath(extra)
		if p == "" || p == entryPath {
			continue
		}
		if _, err = engine.LinkModules(collected[p].Code, linkOpts); err != nil {
			return nil, err
		}
	}

	return EncodeBundle(&Bundle{
		Entry:   entryPath,
		Modules: collected,
	}, !opts.KeepSource)
}

// BuildBundleFile compiles a TSX/TypeScript app into .moebc bytecode and writes
// it to outPath, creating parent directories as needed.
func BuildBundleFile(opts BuildOptions, outPath string) error {
	data, err := BuildBundle(opts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(outPath, data, 0o644)
}

// CompileSourceModule transpiles (for .tsx/.jsx) and compiles one ES module to
// moejs bytecode.
func CompileSourceModule(name, src, ext string) (*Module, error) {
	compiledSrc := src
	if ext == ".tsx" || ext == ".jsx" || ext == "" {
		var err error
		compiledSrc, err = Transpile(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	isTS := ext != ".js" && ext != ".mjs"
	mod, err := syntax.ParseModule(name, compiledSrc, syntax.Options{TypeScript: isTS})
	if err != nil {
		return nil, formatCompileError(err)
	}
	fn, err := compiler.CompileModule(mod)
	if err != nil {
		return nil, formatCompileError(err)
	}
	return &Module{Code: fn, TS: isTS}, nil
}

// CompileEarlyExports compiles the EarlyExports variant of cm when an import
// cycle requires it.
func CompileEarlyExports(cm *Module) (*bytecode.Function, error) {
	if cm.Early != nil {
		return cm.Early, nil
	}
	if cm.Code.Source == nil || cm.Code.Source.Src == "" {
		return nil, errors.New("tsx: cannot build EarlyExports variant without source")
	}
	mod, err := syntax.ParseModule(cm.Code.Source.Name, cm.Code.Source.Src, syntax.Options{
		EarlyExports: true,
		TypeScript:   cm.TS,
	})
	if err != nil {
		return nil, formatCompileError(err)
	}
	fn, err := compiler.CompileModule(mod)
	if err != nil {
		return nil, formatCompileError(err)
	}
	cm.Early = fn
	return fn, nil
}

// CompileScriptSource transpiles (if TSX) and compiles a TypeScript/TSX script.
func CompileScriptSource(name, src string) (*bytecode.Function, error) {
	jsSrc, err := Transpile(src)
	if err != nil {
		return nil, err
	}
	scr, err := syntax.ParseScript(name, jsSrc, syntax.Options{TypeScript: true})
	if err != nil {
		return nil, formatCompileError(err)
	}
	fn, err := compiler.CompileScript(scr)
	if err != nil {
		return nil, formatCompileError(err)
	}
	return fn, nil
}

func isVirtualSpec(spec string) bool {
	switch spec {
	case "mygo/ui", "mygo/go", "mygo/app", "mygo":
		return true
	}
	return false
}

func collectImportedNames(mods map[string]*Module, targetSpec string) []string {
	seen := map[string]bool{}
	var out []string
	for _, cm := range mods {
		if cm.Code.Module == nil || cm.Code.Module.Links == nil {
			continue
		}
		l := cm.Code.Module.Links
		for _, imp := range l.Imports {
			if imp.Request >= 0 && imp.Request < len(l.Requests) && l.Requests[imp.Request].Specifier == targetSpec {
				if !imp.Namespace && imp.Name != "" && !seen[imp.Name] {
					seen[imp.Name] = true
					out = append(out, imp.Name)
				}
			}
		}
		for _, re := range l.Reexports {
			if re.Request >= 0 && re.Request < len(l.Requests) && l.Requests[re.Request].Specifier == targetSpec {
				if !re.All && re.Import != "" && !seen[re.Import] {
					seen[re.Import] = true
					out = append(out, re.Import)
				}
			}
		}
	}
	return out
}

func formatCompileError(err error) error {
	if se, ok := errors.AsType[*syntax.Error](err); ok {
		return &SyntaxError{File: se.Name, Line: se.Line, Column: se.Col, Message: se.Message()}
	}
	if ce, ok := errors.AsType[*compiler.Error](err); ok {
		return &SyntaxError{File: ce.Name, Line: ce.Line, Column: ce.Col, Message: strings.TrimPrefix(ce.Msg, "SyntaxError: ")}
	}
	return err
}
