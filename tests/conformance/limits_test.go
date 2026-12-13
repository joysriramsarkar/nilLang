package conformance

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

// The two decisions pinned here were proven by a four-engine probe:
//
//   - Hashable keys are Int, Bool and String only (the canonical Go set).
//     The C map once hashed floats by their bits and accepted null, and the
//     WASM host accepted both, so one program gave three answers.
//   - The call-depth limit is 1024 frames in every engine. The Go engines
//     always enforced it; AOT and WASM ran past it until the host stack
//     gave out. Both compiled engines now guard and refuse by name.
//
// The corpus error cases only run through the two Go engines, so the
// compiled engines need their own assertions that the refusal — not a
// wrong answer, not a crash — is what crosses the boundary.

func aotAvailable(t *testing.T) bool {
	t.Helper()
	tc := toolchain.DiscoverToolchain(llvm.TargetHost)
	if _, ok := tc.Assembler(); !ok {
		return false
	}
	_, ok := tc.Linker()
	return ok
}

func wasmRunError(t *testing.T, node, dir, source string) string {
	t.Helper()
	res := frontend.Check(source, frontend.Options{})
	if !res.OK {
		t.Fatalf("frontend rejected: %s", res.ErrSummary())
	}
	h := hir.NewOptimizer().Optimize(hir.NewLowerer().LowerProgram(res.Lowered))
	mod, err := wasm.NewCompiler().Compile(mir.NewLowerer().LowerHIR(h))
	if err != nil {
		t.Fatalf("wasm compile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "case.wasm"), mod.Binary, 0o644); err != nil {
		t.Fatalf("writing module: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := exec.CommandContext(ctx, node, filepath.Join(dir, "runner.cjs"), filepath.Join(dir, "case.wasm"))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	cancel()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatal("node timed out")
	}
	text := strings.TrimSpace(string(out))
	if err == nil {
		return ""
	}
	return text
}

func wasmHarnessDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"commonjs"}`), 0o644); err != nil {
		t.Fatalf("writing package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nil_runtime.cjs"), []byte(wasm.NilRuntimeJS()), 0o644); err != nil {
		t.Fatalf("writing runtime: %v", err)
	}
	runner := `const fs = require('fs');
const NilRuntime = require('./nil_runtime.cjs');
try {
  const bytes = fs.readFileSync(process.argv[2]);
  const wasmModule = new WebAssembly.Module(bytes);
  const instance = new WebAssembly.Instance(wasmModule, NilRuntime.makeImportObject());
  NilRuntime.attach(instance);
  process.stdout.write('NILRESULT:' + NilRuntime.inspect(instance.exports.main()));
} catch (error) {
  process.stdout.write('NILERROR:' + (error && error.message ? error.message : String(error)));
  process.exitCode = 1;
}
`
	if err := os.WriteFile(filepath.Join(dir, "runner.cjs"), []byte(runner), 0o644); err != nil {
		t.Fatalf("writing runner: %v", err)
	}
	return dir
}

// refusedByCompiledEngines asserts both compiled engines reject source with
// a message containing want, rather than answering or crashing.
func refusedByCompiledEngines(t *testing.T, source, want string) {
	t.Helper()

	t.Run("aot", func(t *testing.T) {
		if !aotAvailable(t) {
			t.Skip("no assembler/linker on this machine")
		}
		outcome := run.AOT(t, source, "refused")
		if outcome.Skipped != "" {
			t.Fatalf("aot skipped instead of refusing by name: %s", outcome.Skipped)
		}
		if !outcome.Failed {
			t.Fatalf("aot answered %q instead of refusing", outcome.Text)
		}
		if !strings.Contains(outcome.Message, want) {
			t.Errorf("aot refusal does not name the construct: want %q in %q", want, outcome.Message)
		}
	})

	t.Run("wasm", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node is not installed")
		}
		got := wasmRunError(t, node, wasmHarnessDir(t), source)
		if got == "" {
			t.Fatal("wasm answered instead of refusing")
		}
		if !strings.Contains(got, want) {
			t.Errorf("wasm refusal does not name the construct: want %q in %q", want, got)
		}
	})
}

func TestHashKeyRefusalsAcrossCompiledEngines(t *testing.T) {
	if testing.Short() {
		t.Skip("compiled-engine refusals build binaries per case")
	}
	cases := map[string]string{
		"float key": `let h = {1.5: "x"}; h[1.5];`,
		"null key":  `let h = {null: "x"}; h[null];`,
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			refusedByCompiledEngines(t, source, "unusable as hash key")
		})
	}
}

// TestCancelAwaitAcrossCompiledEngines pins the compiled cancellation
// protocol: the body has already settled eagerly, so cancel marks the
// future and await reports the cancellation. (The Go engines race the
// same program against task completion, so this is asserted only where
// the outcome is deterministic.)
func TestCancelAwaitAcrossCompiledEngines(t *testing.T) {
	if testing.Short() {
		t.Skip("compiled-engine limits build binaries per case")
	}
	refusedByCompiledEngines(t, `let f = task { return 7; }; cancel(f); await f;`, "task cancelled")
}

// wasmValueText runs a program and returns its inspected main result, or
// the NILERROR text when the host rejects it.
func wasmValueText(t *testing.T, node, dir, source string) string {
	t.Helper()
	res := frontend.Check(source, frontend.Options{})
	if !res.OK {
		t.Fatalf("frontend rejected: %s", res.ErrSummary())
	}
	h := hir.NewOptimizer().Optimize(hir.NewLowerer().LowerProgram(res.Lowered))
	mod, err := wasm.NewCompiler().Compile(mir.NewLowerer().LowerHIR(h))
	if err != nil {
		t.Fatalf("wasm compile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "case.wasm"), mod.Binary, 0o644); err != nil {
		t.Fatalf("writing module: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := exec.CommandContext(ctx, node, filepath.Join(dir, "runner.cjs"), filepath.Join(dir, "case.wasm"))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	cancel()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text
	}
	return strings.TrimPrefix(text, "NILRESULT:")
}

// TestComponentEmitDispatchAcrossCompiledEngines pins the generated
// emit/dispatch helpers on the MIR, AOT and WASM paths. The direct AST
// compiler path does not build them (its component hash has no dispatch
// key); MIR-first is the canonical pipeline, and the evaluator uses its
// own component environment — both already behave this way.
func TestComponentEmitDispatchAcrossCompiledEngines(t *testing.T) {
	if testing.Short() {
		t.Skip("compiled-engine component helpers build binaries per case")
	}
	component := `
let c = component Counter {
    state count: i32 = 0;
    render {
        return count;
    }
    on inc {
        count = count + 1;
        emit("changed", count);
    }
};
`
	// Dispatch takes (name, payload) in compiled engines: the generated
	// helper has two parameters, and the bytecode VM rejects under-arity
	// calls rather than padding. The evaluator accepts the one-argument
	// form; compiled code passes null for a payload it does not supply.
	cases := map[string]string{
		"emit records lastEvent":       component + "c.dispatch(\"inc\", null);\nc.lastEvent.payload;\n",
		"dispatch syncs the state map": component + "c.dispatch(\"inc\", null);\nc.state.count;\n",
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			program, ok := run.Lower(source)
			if !ok {
				t.Fatal("frontend rejected the component program")
			}
			mirOutcome := run.MIR(program)
			if mirOutcome.Failed || mirOutcome.Skipped != "" {
				t.Fatalf("mir: failed=%v skipped=%q message=%q", mirOutcome.Failed, mirOutcome.Skipped, mirOutcome.Message)
			}
			if mirOutcome.Text != "1" {
				t.Errorf("mir: got %q, want 1", mirOutcome.Text)
			}

			if aotAvailable(t) {
				aotOutcome := run.AOT(t, source, "component")
				if aotOutcome.Failed || aotOutcome.Skipped != "" {
					t.Fatalf("aot: failed=%v skipped=%q message=%q", aotOutcome.Failed, aotOutcome.Skipped, aotOutcome.Message)
				}
				if aotOutcome.Text != "1" {
					t.Errorf("aot: got %q, want 1", aotOutcome.Text)
				}
			} else {
				t.Log("aot skipped: no assembler/linker")
			}

			node, err := exec.LookPath("node")
			if err != nil {
				t.Log("wasm skipped: node not installed")
				return
			}
			if got := wasmValueText(t, node, wasmHarnessDir(t), source); got != "1" {
				t.Errorf("wasm: got %q, want 1", got)
			}
		})
	}

	t.Run("unknown event is refused by name", func(t *testing.T) {
		source := component + "c.dispatch(\"nope\", null);\n"
		program, ok := run.Lower(source)
		if !ok {
			t.Fatal("frontend rejected the component program")
		}
		mirOutcome := run.MIR(program)
		if !mirOutcome.Failed || !strings.Contains(mirOutcome.Message, "unknown component event") {
			t.Errorf("mir: want unknown-event refusal, got %+v", mirOutcome)
		}
		refusedByCompiledEngines(t, source, "unknown component event")
	})
}

func TestCallDepthLimitAcrossCompiledEngines(t *testing.T) {
	if testing.Short() {
		t.Skip("compiled-engine limits build binaries per case")
	}
	cases := map[string]string{
		"deep finite recursion": `fn count(n) { if (n <= 0) { return 0; } return count(n - 1) + 1; } count(2000);`,
		"unbounded recursion":   `fn loop(n) { return loop(n + 1); } loop(0);`,
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			refusedByCompiledEngines(t, source, "call frame depth exceeded")
		})
	}
}
