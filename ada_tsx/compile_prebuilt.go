//go:build mygo_tsx_prebuilt

package tsx

import (
	"github.com/MoeForge/moejs/bytecode"
	"github.com/issueye/ada_tsx/internal/tsxbc"
)

func compileSourceModule(name, src, ext string) (*compiledMod, error) {
	return tsxbc.CompileSourceModule(name, src, ext)
}

func compileEarlyExports(cm *compiledMod) (*bytecode.Function, error) {
	return tsxbc.CompileEarlyExports(cm)
}

func compileScriptSource(name, src string) (*bytecode.Function, error) {
	return tsxbc.CompileScriptSource(name, src)
}
