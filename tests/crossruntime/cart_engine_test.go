package crossruntime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/compiler/hir"
	"github.com/joysriramsarkar/nilLang/compiler/llvm"
	"github.com/joysriramsarkar/nilLang/compiler/mir"
	"github.com/joysriramsarkar/nilLang/compiler/toolchain"
	"github.com/joysriramsarkar/nilLang/compiler/wasm"
	"github.com/joysriramsarkar/nilLang/tests/conformance/run"
)

// TestCartEngineAcrossEveryEngine is the dialect gate.
//
// # Why this one program, in addition to the corpus
//
// The shared conformance corpus compares the *value* a program returns. A real
// application prints, mutates hashes inside arrays, and branches on business
// rules. cart_engine.nil is that shape — the nilbazar cart logic as one
// self-contained program — and it names the constructs whose portability was
// ever in question: `fn`, `for ... in`, the ternary, `push`, nested mutation
// (`cart.items[i].qty = ...`), and string interpolation.
//
// Running it through all four canonical engines is what makes "one language"
// a tested claim rather than a README sentence. A fifth implementation (the
// Rust subset runtime in onuronOS) is not run here: it has no arrays or hashes
// to run it on, and docs/spec/LANGUAGE_SPEC_CANONICAL.md records exactly that.
func TestCartEngineAcrossEveryEngine(t *testing.T) {
	const program = "cart_engine.nil"
	source := loadSource(t, program)
	expected := loadExpected(t, program)

	for _, engine := range engines() {
		t.Run(engine.Name(), func(t *testing.T) {
			output, err := engine.Run(t, source)
			if err != nil {
				t.Fatalf("%s: %v", engine.Name(), err)
			}
			if got := strings.TrimRight(output, "\n"); got != expected {
				t.Errorf("%s output mismatch:\n got: %q\nwant: %q", engine.Name(), got, expected)
			}
		})
	}

	t.Run("aot", func(t *testing.T) {
		tc := toolchain.DiscoverToolchain(llvm.TargetHost)
		if _, ok := tc.Assembler(); !ok {
			t.Skip("no LLVM assembler (clang/llc) on this machine")
		}
		if _, ok := tc.Linker(); !ok {
			t.Skip("no linker on this machine")
		}
		outcome := run.AOT(t, source, program)
		if outcome.Skipped != "" {
			t.Fatalf("aot skipped the reference program: %s", outcome.Skipped)
		}
		if outcome.Failed {
			t.Fatalf("aot failed: %s\nmodule:\n%s", outcome.Message, outcome.Module)
		}
		// A compiled program also renders main's result, which is the last
		// println's nil. The Go engines' stdout capture has no such suffix
		// because it records only what the program printed.
		if want := expected + "\nnull"; outcome.Text != want {
			t.Errorf("aot output mismatch:\n got: %q\nwant: %q", outcome.Text, want)
		}
	})

	t.Run("wasm", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node is not installed, so the WASM module cannot be instantiated")
		}
		res := frontend.Check(source, frontend.Options{})
		if !res.OK {
			t.Fatalf("frontend rejected the reference program: %s", res.ErrSummary())
		}
		h := hir.NewOptimizer().Optimize(hir.NewLowerer().LowerProgram(res.Lowered))
		mod, err := wasm.NewCompiler().Compile(mir.NewLowerer().LowerHIR(h))
		if err != nil {
			t.Fatalf("wasm compile: %v", err)
		}

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"commonjs"}`), 0o644); err != nil {
			t.Fatalf("writing package.json: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "nil_runtime.cjs"), []byte(wasm.NilRuntimeJS()), 0o644); err != nil {
			t.Fatalf("writing runtime: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "case.wasm"), mod.Binary, 0o644); err != nil {
			t.Fatalf("writing module: %v", err)
		}
		runner := `const fs = require('fs');
const NilRuntime = require('./nil_runtime.cjs');
const bytes = fs.readFileSync(process.argv[2]);
const wasmModule = new WebAssembly.Module(bytes);
const instance = new WebAssembly.Instance(wasmModule, NilRuntime.makeImportObject());
NilRuntime.attach(instance);
const log = console.log;
console.log = function () {};
try {
  instance.exports.main();
} finally {
  console.log = log;
}
process.stdout.write('NILOUT:\n' + NilRuntime._logLines.join('\n'));
`
		runnerPath := filepath.Join(dir, "runner.cjs")
		if err := os.WriteFile(runnerPath, []byte(runner), 0o644); err != nil {
			t.Fatalf("writing runner: %v", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, node, runnerPath, filepath.Join(dir, "case.wasm"))
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		if timedOut {
			t.Fatal("node timed out running the reference program")
		}
		if err != nil {
			t.Fatalf("node: %v: %s", err, strings.TrimSpace(string(out)))
		}
		text := string(out)
		if !strings.HasPrefix(text, "NILOUT:\n") {
			t.Fatalf("runner produced %q", text)
		}
		if got := strings.TrimRight(strings.TrimPrefix(text, "NILOUT:\n"), "\n"); got != expected {
			t.Errorf("wasm output mismatch:\n got: %q\nwant: %q", got, expected)
		}
	})
}
