package tsx

import (
	"testing"

	"github.com/MoeForge/moejs/bytecode"
)

// TestPrebuiltDirectBytecodeExecution runs under BOTH normal builds and
// `-tags mygo_tsx_prebuilt` builds (where moejs/syntax, moejs/compiler, and
// tsx/transpile.go are completely excluded from the binary).
func TestPrebuiltDirectBytecodeExecution(t *testing.T) {
	// Synthesize a minimal ES module exporting `hello` (a value read from globalThis.__mygo_go)
	// directly in bytecode, encode to .moebc, decode, and execute with zero compiler!
	modFn := buildGlobalExportModule("App.tsx", "__mygo_go", []string{"greet"})
	data, err := EncodeBundle(&Bundle{
		Entry: "App.tsx",
		Modules: map[string]*compiledMod{
			"App.tsx": {Code: modFn},
		},
	}, true)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}

	bun, err := DecodeBundle(data)
	if err != nil {
		t.Fatalf("DecodeBundle: %v", err)
	}
	if bun.Entry != "App.tsx" || bun.Modules["App.tsx"] == nil {
		t.Fatalf("unexpected decoded bundle: %+v", bun)
	}
	if err := bytecode.VerifyRegisters(bun.Modules["App.tsx"].Code); err != nil {
		t.Fatalf("VerifyRegisters: %v", err)
	}

	app := New(Options{Bytecode: data})
	defer app.Close()
	BindFunc1(app, "greet", func(who string) string { return "Hello from Go, " + who + "!" })

	got, err := Call[string](app, "greet", "Bytecode")
	if err != nil {
		t.Fatalf("Call(greet): %v", err)
	}
	if got != "Hello from Go, Bytecode!" {
		t.Fatalf("greet = %q, want %q", got, "Hello from Go, Bytecode!")
	}
}
