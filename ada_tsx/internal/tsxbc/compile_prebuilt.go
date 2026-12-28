//go:build mygo_tsx_prebuilt

package tsxbc

import (
	"errors"
	"fmt"

	"github.com/MoeForge/moejs/bytecode"
)

var errPrebuiltOnly = errors.New("tsx: runtime compilation disabled (built with -tags mygo_tsx_prebuilt); provide prebuilt .moebc bytecode via tsx.SetPrebuilt or Options.Bytecode")

func CompileSourceModule(name, _, _ string) (*Module, error) {
	return nil, fmt.Errorf("%s: %w", name, errPrebuiltOnly)
}

func CompileEarlyExports(cm *Module) (*bytecode.Function, error) {
	if cm.Early != nil {
		return cm.Early, nil
	}
	return nil, errPrebuiltOnly
}

func CompileScriptSource(_, _ string) (*bytecode.Function, error) {
	return nil, errPrebuiltOnly
}
