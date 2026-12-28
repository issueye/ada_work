//go:build !mygo_tsx_prebuilt

package tsx

import (
	"github.com/MoeForge/moejs/bytecode"
	"github.com/issueye/ada_tsx/internal/tsxbc"
)

// BuildOptions configures AOT precompilation of a TSX/TypeScript app into a
// binary .moebc bytecode bundle for production builds.
type BuildOptions = tsxbc.BuildOptions

// TranspileError reports a JSX/TSX syntax error with 1-based line and column.
type TranspileError = tsxbc.TranspileError

// SyntaxError reports a TSX/TypeScript/JavaScript parse or compile error with
// 1-based file, line, and column.
type SyntaxError = tsxbc.SyntaxError

// Transpile compiles TSX/JSX source into TypeScript/JavaScript suitable for
// moejs with 1-to-1 line number preservation.
func Transpile(source string) (string, error) {
	return tsxbc.Transpile(source)
}

// BuildBundle transpiles and compiles an entire TSX/TypeScript module graph
// into compact, verified .moebc binary bytecode ready to embed in production
// builds via Options.Bytecode or tsx.SetPrebuilt.
func BuildBundle(opts BuildOptions) ([]byte, error) {
	if opts.VirtualExports == nil {
		opts.VirtualExports = map[string][]string{
			"mygo/ui":  uiExportNames(),
			"mygo":     uiExportNames(),
			"mygo/app": appExportNames(),
		}
	}
	return tsxbc.BuildBundle(opts)
}

// BuildBundleFile compiles a TSX/TypeScript app into .moebc bytecode and writes
// it to outPath, creating parent directories as needed.
func BuildBundleFile(opts BuildOptions, outPath string) error {
	if opts.VirtualExports == nil {
		opts.VirtualExports = map[string][]string{
			"mygo/ui":  uiExportNames(),
			"mygo":     uiExportNames(),
			"mygo/app": appExportNames(),
		}
	}
	return tsxbc.BuildBundleFile(opts, outPath)
}

func compileSourceModule(name, src, ext string) (*compiledMod, error) {
	return tsxbc.CompileSourceModule(name, src, ext)
}

func compileEarlyExports(cm *compiledMod) (*bytecode.Function, error) {
	return tsxbc.CompileEarlyExports(cm)
}

func compileScriptSource(name, src string) (*bytecode.Function, error) {
	return tsxbc.CompileScriptSource(name, src)
}
