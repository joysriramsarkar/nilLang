package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/capability"
)

func TestCompileSourceAcceptsAnnotatedLet(t *testing.T) {
	bytecode, err := compileSource(`let count: i32 = 0; count;`, nil)
	if err != nil {
		t.Fatalf("expected annotated let to compile: %v", err)
	}
	if bytecode == nil || len(bytecode.Instructions) == 0 {
		t.Fatal("expected annotated let to produce bytecode")
	}
}

func TestCompileSourceRejectsTypeErrors(t *testing.T) {
	bytecode, err := compileSource(`let count: i32 = "zero";`, nil)
	if err == nil || !strings.Contains(err.Error(), "type checking failed") {
		t.Fatalf("expected type checking error, got bytecode=%v err=%v", bytecode, err)
	}
	if bytecode != nil {
		t.Fatal("type errors must not produce bytecode")
	}
}

func TestCompileSourceRejectsSyntaxErrors(t *testing.T) {
	bytecode, err := compileSource(`let x = ;`, nil)
	if err == nil || !strings.Contains(err.Error(), "parser errors") {
		t.Fatalf("expected parser error, got %v", err)
	}
	if bytecode != nil {
		t.Fatal("syntax errors must not produce bytecode")
	}
}

func TestCompileSourceRejectsUndefinedVariableAssignment(t *testing.T) {
	bytecode, err := compileSource(`undeclared = 42;`, nil)
	if err == nil {
		t.Fatal("expected undefined variable assignment to be rejected")
	}
	if bytecode != nil {
		t.Fatal("undefined variable must not produce bytecode")
	}
}

func TestCompileSourceRejectsConstantReassignment(t *testing.T) {
	bytecode, err := compileSource(`const PI = 3; PI = 4;`, nil)
	if err == nil {
		t.Fatal("expected constant reassignment to be rejected")
	}
	if bytecode != nil {
		t.Fatal("constant reassignment must not produce bytecode")
	}
}

func TestNilcEnforcesCapabilities(t *testing.T) {
	bytecode, err := compileSource(`puts("hello");`, nil)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	err = newMachine(bytecode, nil).Run()
	if err == nil {
		t.Fatal("expected a gated native call to be refused without grants")
	}
	if _, denied := capability.AsDenied(err); !denied {
		t.Fatalf("expected a capability denial, got: %v", err)
	}

	bytecode, err = compileSource(`puts("hello");`, []string{"stdout"})
	if err != nil {
		t.Fatalf("compile with grant: %v", err)
	}
	if err := newMachine(bytecode, []string{"stdout"}).Run(); err != nil {
		t.Fatalf("declared grant still denied: %v", err)
	}
}

func TestDeclaredCapabilitiesForFindsManifest(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"name": "probe", "entry": "main.nil", "capabilities": ["stdout"]}`
	if err := os.WriteFile(filepath.Join(dir, "nil.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	sub := filepath.Join(dir, "src")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	nilFile := filepath.Join(sub, "main.nil")
	if err := os.WriteFile(nilFile, []byte(`let x = 1;`), 0o644); err != nil {
		t.Fatal(err)
	}

	got := declaredCapabilitiesFor(nilFile)
	if len(got) != 1 || got[0] != "stdout" {
		t.Fatalf("expected [stdout], got %v", got)
	}
}

func TestDeclaredCapabilitiesForDeniesWithoutManifest(t *testing.T) {
	dir := t.TempDir()
	nilFile := filepath.Join(dir, "standalone.nil")
	if err := os.WriteFile(nilFile, []byte(`let x = 1;`), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := declaredCapabilitiesFor(nilFile); len(got) != 0 {
		t.Fatalf("a file with no manifest must grant nothing, got %v", got)
	}
}
