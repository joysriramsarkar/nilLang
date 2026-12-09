package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/ast"
	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
	"github.com/joysriramsarkar/nilLang/compiler/vm"
)

func parseForMIR(t *testing.T, source string) *ast.Program {
	t.Helper()
	p := parser.New(lexer.New(source))
	program := p.ParseProgram()
	if len(p.Errors()) > 0 {
		t.Fatalf("parse errors: %v", p.Errors())
	}
	return program
}

func TestMIRInlinesFileModuleAlias(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.nil"), []byte(`let add = fn(a, b) { return a + b; };`), 0o644); err != nil {
		t.Fatal(err)
	}

	program := parseForMIR(t, `import "./lib.nil" as L; let result = L.add(2, 3);`)
	bc, err := CompileViaMirInDir(program, dir)
	if err != nil {
		t.Fatalf("MIR module expansion failed: %v", err)
	}

	machine := vm.New(bc)
	if err := machine.Run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	value, ok := machine.GlobalByName("result")
	if !ok {
		t.Fatal("program left no result global")
	}
	if value.Inspect() != "5" {
		t.Fatalf("result = %s, want 5", value.Inspect())
	}
}

// TestExpandModulesFeedsAOT pins the entry point the ahead-of-time builder
// uses. Without it the frontend tree still contained an ImportStatement and the
// LLVM emitter refused the call to the imported function.
func TestExpandModulesFeedsAOT(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.nil"), []byte(`export fn add(a, b) { return a + b; }`), 0o644); err != nil {
		t.Fatal(err)
	}

	program := parseForMIR(t, `import { add } from "./lib.nil"; let result = add(2, 3);`)
	expanded, err := ExpandModules(program, dir)
	if err != nil {
		t.Fatalf("ExpandModules: %v", err)
	}
	for _, stmt := range expanded.Statements {
		if _, stillImported := stmt.(*ast.ImportStatement); stillImported {
			t.Fatal("an import survived expansion, so the AOT emitter cannot resolve the call")
		}
	}
	if len(expanded.Spans) == 0 {
		t.Fatal("module expansion dropped every expression span")
	}
}

func TestMIRRejectsCircularFileModules(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.nil"), []byte(`import "./b.nil" as B; let a = fn() { return B.b; };`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.nil"), []byte(`import "./a.nil" as A; let b = fn() { return A.a; };`), 0o644); err != nil {
		t.Fatal(err)
	}

	program := parseForMIR(t, `import "./a.nil" as A; A.a();`)
	_, err := CompileViaMirInDir(program, dir)
	if err == nil || !strings.Contains(err.Error(), "circular") {
		t.Fatalf("expected a circular dependency error, got %v", err)
	}
}

func TestMIRSupportsNativeModuleImports(t *testing.T) {
	program := parseForMIR(t, `import { format } from "money"; let result = 1;`)
	bc, err := CompileViaMirInDir(program, "")
	if err != nil {
		t.Fatalf("native module import refused: %v", err)
	}
	machine := vm.New(bc)
	if err := machine.Run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	value, ok := machine.GlobalByName("result")
	if !ok || value.Inspect() != "1" {
		t.Fatalf("result = %v, want 1", value)
	}
}

// astProgram is gone; the helper returns the concrete AST type.
