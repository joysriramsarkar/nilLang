package wasm

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nodePath returns the Node executable, or skips the test. Node is the
// reference host for the WASM runtime: without an engine that can instantiate
// the module, a structural test can only prove the bytes exist, not that they
// mean anything.
func nodePath(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed, so the WASM module cannot be executed")
	}
	return node
}

// runWASM compiles source, instantiates the module under the bundled runtime,
// and returns the inspected value of main.
func runWASM(t *testing.T, node, source string) (string, error) {
	t.Helper()
	mod := compileSource(t, source)
	dir := t.TempDir()
	wasmPath := filepath.Join(dir, "app.wasm")
	if err := os.WriteFile(wasmPath, mod.Binary, 0o644); err != nil {
		t.Fatalf("writing module: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"commonjs"}`), 0o644); err != nil {
		t.Fatalf("writing package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nil_runtime.cjs"), []byte(NilRuntimeJS()), 0o644); err != nil {
		t.Fatalf("writing runtime: %v", err)
	}
	runner := `const fs = require('fs');
const NilRuntime = require('./nil_runtime.cjs');
const bytes = fs.readFileSync(process.argv[2]);
const wasmModule = new WebAssembly.Module(bytes);
const instance = new WebAssembly.Instance(wasmModule, NilRuntime.makeImportObject());
NilRuntime.attach(instance);
try {
  const value = instance.exports.main ? instance.exports.main() : 0n;
  process.stdout.write('NILRESULT:' + NilRuntime.inspect(value));
} catch (error) {
  process.stdout.write('NILERROR:' + (error && error.message ? error.message : String(error)));
  process.exitCode = 1;
}
`
	if err := os.WriteFile(filepath.Join(dir, "runner.cjs"), []byte(runner), 0o644); err != nil {
		t.Fatalf("writing runner: %v", err)
	}
	cmd := exec.Command(node, filepath.Join(dir, "runner.cjs"), wasmPath)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("node: %v: %s", err, text)
	}
	if strings.HasPrefix(text, "NILERROR:") {
		return "", fmt.Errorf("runtime: %s", strings.TrimPrefix(text, "NILERROR:"))
	}
	if !strings.HasPrefix(text, "NILRESULT:") {
		return "", fmt.Errorf("runner produced %q", text)
	}
	return strings.TrimPrefix(text, "NILRESULT:"), nil
}

// TestWasmSleepIsVirtual proves sleep advances the host's virtual clock
// instead of blocking: elapsed virtual time is observed through time(),
// and the wall-clock duration of the run stays well under the slept
// amount (a real 2500ms sleep cannot pass this on any machine).
func TestWasmSleepIsVirtual(t *testing.T) {
	node := nodePath(t)
	start := time.Now()
	got, err := runWASM(t, node, `let t0 = time(); sleep(2500); (time() - t0) >= 2;`)
	if err != nil {
		t.Fatalf("%v", err)
	}
	if got != "true" {
		t.Fatalf("virtual elapsed check: got %q, want true", got)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("sleep blocked for %v; the virtual clock must not wait", elapsed)
	}
}

// TestWasmHeapCollectsGarbage proves the linear-memory heap is collected:
// a loop allocating a fresh string per iteration through a helper call
// (a GC safe point at every dispatch) must not grow linear memory without
// bound. Without collection this program allocates several megabytes of
// garbage; with it, growth stays within the collection threshold slop.
func TestWasmHeapCollectsGarbage(t *testing.T) {
	node := nodePath(t)
	source := `
fn junk(n) { let s = "garbage-value-" + str(n); return n; }
let i = 0;
let last = 0;
while (i < 100000) { last = junk(i); i = i + 1; }
last;
`
	mod := compileSource(t, source)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"commonjs"}`), 0o644); err != nil {
		t.Fatalf("writing package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nil_runtime.cjs"), []byte(NilRuntimeJS()), 0o644); err != nil {
		t.Fatalf("writing runtime: %v", err)
	}
	wasmPath := filepath.Join(dir, "app.wasm")
	if err := os.WriteFile(wasmPath, mod.Binary, 0o644); err != nil {
		t.Fatalf("writing module: %v", err)
	}
	runner := `const fs = require('fs');
const NilRuntime = require('./nil_runtime.cjs');
const bytes = fs.readFileSync(process.argv[2]);
const wasmModule = new WebAssembly.Module(bytes);
const instance = new WebAssembly.Instance(wasmModule, NilRuntime.makeImportObject());
NilRuntime.attach(instance);
const initial = instance.exports.memory.buffer.byteLength;
const value = instance.exports.main();
const finalBytes = instance.exports.memory.buffer.byteLength;
process.stdout.write('NILRESULT:' + NilRuntime.inspect(value) + ':MEM:' + initial + ':' + finalBytes);
`
	runnerPath := filepath.Join(dir, "runner.cjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o644); err != nil {
		t.Fatalf("writing runner: %v", err)
	}
	cmd := exec.Command(node, runnerPath, wasmPath)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v: %s", err, strings.TrimSpace(string(out)))
	}
	text := strings.TrimSpace(string(out))
	if !strings.HasPrefix(text, "NILRESULT:99999:MEM:") {
		t.Fatalf("unexpected runner output %q", text)
	}
	parts := strings.Split(strings.TrimPrefix(text, "NILRESULT:99999:MEM:"), ":")
	var initialBytes, finalBytes int
	if _, err := fmt.Sscanf(parts[0]+":"+parts[1], "%d:%d", &initialBytes, &finalBytes); err != nil {
		t.Fatalf("parsing memory sizes from %q: %v", text, err)
	}
	if growth := finalBytes - initialBytes; growth > 3*1024*1024 {
		t.Fatalf("heap grew by %d bytes over 100000 garbage iterations; garbage is not being collected (initial %d, final %d)",
			growth, initialBytes, finalBytes)
	}
}

// TestWasmExecution proves the emitted module and the host runtime agree on
// the tagged value ABI: arithmetic, strings, collections, closures, globals,
// match and reactivity all cross the import boundary the same way.
func TestWasmExecution(t *testing.T) {
	node := nodePath(t)
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{"integer arithmetic", "1 + 2 * 3;", "7"},
		{"float arithmetic", "1.5 * 2.0 + 0.5;", "3.5"},
		{"string concat", `"total: " + 42;`, "total: 42"},
		{"string equals number", `"1" == 1;`, "true"},
		{"length of string", `len("Nilang");`, "6"},
		{"array literal", `[10, 20, 30][1];`, "20"},
		{"nested array", `[[10, 20], [30, 40]][1][0];`, "30"},
		{"hash literal", `{"name": "Nilang", "version": 1}["version"];`, "1"},
		{"hash order", `{"z": 1, "y": 2, "x": 3};`, "{z: 1, y: 2, x: 3}"},
		{"hash miss", `{"a": 1}["missing"] == null;`, "true"},
		{"array push", `let a = [1, 2]; len(push(a, 3));`, "3"},
		{"array reverse", `reverse([1, 2, 3])[0];`, "3"},
		{"array sort", `sort([3, 1, 2])[0];`, "1"},
		{"keys", `keys({"b": 2, "a": 1})[1];`, "a"},
		{"indexOf", `indexOf([10, 20], 20);`, "1"},
		{"checked get", `unwrapOr(get([10], 9), -1);`, "-1"},
		{"string helpers", `upper(trim("  nilang  "));`, "NILANG"},
		{"split join", `join(split("a,b,c", ","), "-");`, "a-b-c"},
		{"replace", `replace("a-b-c", "-", "+");`, "a+b+c"},
		{"contains", `contains("nilang", "lang") && hasPrefix("nilang", "nil") && hasSuffix("nilang", "ang");`, "true"},
		{"hash copy", `set({"a": 1}, "b", 2)["b"];`, "2"},
		{"assert", `assert(1 < 2, "math is broken");`, "true"},
		{"while loop", `let i = 0; let s = 0; while (i < 5) { s = s + i; i = i + 1; } s;`, "10"},
		{"for range", `let t = 0; for i in 0..5 { t = t + i; } t;`, "10"},
		{"for array", `let t = 0; for x in [10, 20, 30] { t = t + x; } t;`, "60"},
		{"function", `fn multiply(a, b) { return a * b; } multiply(6, 7);`, "42"},
		{"global", `let x = 99; fn getX() { return x; } getX();`, "99"},
		{"mutable closure", `fn makeCounter() { let count = 0; return fn() { count = count + 1; return count; }; } let c = makeCounter(); c(); c(); c();`, "3"},
		{"two closures", `fn makeCounter() { let count = 0; return fn() { count = count + 1; return count; }; } let a = makeCounter(); let b = makeCounter(); a(); a(); b(); a();`, "3"},
		{"higher order", `fn applyTwice(f, val) { return f(f(val)); } fn double(n) { return n * 2; } applyTwice(double, 5);`, "20"},
		{"optional", `let opt = Some(88); unwrapOr(opt, 12);`, "88"},
		{"none", `let opt = None(); isNone(opt);`, "true"},
		{"result", `match Ok(5) { Ok(v) => v, Err(e) => 0 };`, "5"},
		{"enum", `enum E { A(Int) } A(3);`, "{variant: A, payload: 3}"},
		{"struct", `struct P { b: Int, a: Int } P { b: 1, a: 2 };`, "{b: 1, a: 2}"},
		{"reactive signal", `let s = signal(0); sset(s, 1); sset(s, 2); sget(s) + sver(s);`, "4"},
		{"reactive array", `let a = reactiveArray(1, 2, 3); ra_push(a, 4); ra_len(a) * 100 + ra_get(a, 0) * 10 + ra_get(a, 3);`, "414"},
		{"store", `let st = store({"k": 1}); store_set(st, "k", 41); store_get(st, "k") + 1;`, "42"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := runWASM(t, node, tc.source)
			if err != nil {
				t.Fatalf("%v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
