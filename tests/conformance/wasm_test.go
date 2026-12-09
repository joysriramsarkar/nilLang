package conformance

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/compiler/hir"
	"github.com/joysriramsarkar/nilLang/compiler/mir"
	"github.com/joysriramsarkar/nilLang/compiler/wasm"
)

// expectedInspect renders a conformance expectation the way the runtimes render
// the corresponding value. The expected side is a Go value written by hand; the
// actual side crosses the WASM ABI as a tagged word, so both are reduced to the
// same text before comparison.
func expectedInspect(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case bool:
		if v {
			return "true"
		}
		return "false"
	case string:
		return v
	default:
		return fmt.Sprintf("%v", v)
	}
}

// TestWasmConformance runs every non-error program in the shared corpus
// through the WASM backend and the bundled host runtime.
//
// This is the third *engine* check for WASM rather than a structural test: the
// module is instantiated by Node, main is called, and the value that comes back
// is compared with the same expectation the interpreter and VM use. It is
// skipped in -short and when Node is absent, because a structural test cannot
// prove what a module means.
func TestWasmConformance(t *testing.T) {
	if testing.Short() {
		t.Skip("the WASM conformance run instantiates every corpus module")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed, so the WASM modules cannot be instantiated")
	}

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
  const mod = new WebAssembly.Module(bytes);
  const instance = new WebAssembly.Instance(mod, NilRuntime.makeImportObject());
  NilRuntime.attach(instance);
  const value = instance.exports.main ? instance.exports.main() : 0n;
  process.stdout.write('NILRESULT:' + NilRuntime.inspect(value));
} catch (error) {
  process.stdout.write('NILERROR:' + (error && error.message ? error.message : String(error)));
  process.exitCode = 1;
}
`
	runnerPath := filepath.Join(dir, "runner.cjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o644); err != nil {
		t.Fatalf("writing runner: %v", err)
	}

	total := 0
	agreed := 0
	for _, tc := range conformanceCases {
		if tc.ExpectError != "" {
			continue
		}
		total++
		res := frontend.Check(tc.Source, frontend.Options{})
		if !res.OK {
			t.Errorf("%s: frontend rejected: %s", tc.Name, res.ErrSummary())
			continue
		}
		h := hir.NewOptimizer().Optimize(hir.NewLowerer().LowerProgram(res.Lowered))
		m := mir.NewLowerer().LowerHIR(h)
		if len(m.Unsupported) > 0 {
			t.Errorf("%s: MIR cannot lower: %s", tc.Name, strings.Join(m.Unsupported, "; "))
			continue
		}
		mod, err := wasm.NewCompiler().Compile(m)
		if err != nil {
			t.Errorf("%s: wasm compile: %v", tc.Name, err)
			continue
		}
		wasmPath := filepath.Join(dir, "case.wasm")
		if err := os.WriteFile(wasmPath, mod.Binary, 0o644); err != nil {
			t.Fatalf("writing case module: %v", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, node, runnerPath, wasmPath)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		text := strings.TrimSpace(string(out))
		if timedOut {
			t.Errorf("%s: node timed out", tc.Name)
			continue
		}
		if err != nil {
			t.Errorf("%s: node: %v: %s", tc.Name, err, text)
			continue
		}
		if strings.HasPrefix(text, "NILERROR:") {
			t.Errorf("%s: runtime: %s", tc.Name, strings.TrimPrefix(text, "NILERROR:"))
			continue
		}
		if !strings.HasPrefix(text, "NILRESULT:") {
			t.Errorf("%s: runner produced %q", tc.Name, text)
			continue
		}
		got := strings.TrimPrefix(text, "NILRESULT:")
		want := expectedInspect(tc.Expected)
		if got != want {
			t.Errorf("%s: got %q, want %q", tc.Name, got, want)
			continue
		}
		agreed++
	}
	t.Logf("%d of %d WASM cases agree with the corpus", agreed, total)
}
