package tsx

import (
	"sync"

	"github.com/MoeForge/moejs/bytecode"
	"github.com/issueye/ada_tsx/internal/tsxbc"
)

// Bundle is a precompiled TSX/TypeScript module graph ready to link and run
// directly on moejs/engine without parsing, transpiling, or compiling source.
type Bundle = tsxbc.Bundle

type compiledMod = tsxbc.Module

// EncodeBundle serializes a compiled Bundle into compact binary .moebc format.
// When stripSource is true, SourceInfo.Src is omitted while keeping filenames
// and LineTables so stack traces still report exact file:line:col locations.
func EncodeBundle(b *Bundle, stripSource bool) ([]byte, error) {
	return tsxbc.EncodeBundle(b, stripSource)
}

// DecodeBundle decodes and verifies a .moebc binary bytecode bundle directly
// into immutable *bytecode.Function templates ready for engine.LinkModules.
func DecodeBundle(data []byte) (*Bundle, error) {
	return tsxbc.DecodeBundle(data)
}

func buildGlobalExportModule(modName, globalName string, names []string) *bytecode.Function {
	return tsxbc.BuildGlobalExportModule(modName, globalName, names)
}

var prebuiltState struct {
	mu  sync.RWMutex
	raw []byte
	bun *Bundle
	err error
}

// SetPrebuilt registers precompiled .moebc bytecode for the process.
// `mygo-tsx build` generates an init() call to SetPrebuilt in the main package so
// production apps automatically load prebuilt bytecode without changing Go code.
func SetPrebuilt(data []byte) {
	prebuiltState.mu.Lock()
	prebuiltState.raw = data
	prebuiltState.bun = nil
	prebuiltState.err = nil
	prebuiltState.mu.Unlock()
}

// Prebuilt returns the registered prebuilt bytecode bytes, or nil in dev mode.
func Prebuilt() []byte {
	prebuiltState.mu.RLock()
	defer prebuiltState.mu.RUnlock()
	return prebuiltState.raw
}

func loadGlobalPrebuilt() (*Bundle, error) {
	prebuiltState.mu.RLock()
	raw := prebuiltState.raw
	prebuiltState.mu.RUnlock()
	if len(raw) == 0 {
		return nil, nil
	}
	prebuiltState.mu.Lock()
	defer prebuiltState.mu.Unlock()
	if prebuiltState.bun != nil || prebuiltState.err != nil {
		return prebuiltState.bun, prebuiltState.err
	}
	b, err := DecodeBundle(raw)
	prebuiltState.bun = b
	prebuiltState.err = err
	return b, err
}
