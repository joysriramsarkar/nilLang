package compiler

import (
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/frontend"
)

// TestCompileViaMirRefusesUnsupportedConstructs makes the MIR backend honest
// about what it cannot represent.
//
// Lowering used to answer a null constant for an unknown expression, so a task
// compiled to `null` and the program printed the wrong answer. A refusal is not
// support, but it is the difference between "this backend cannot run the
// program" and "this backend ran it and lied".
func TestCompileViaMirSupportsClosureCapture(t *testing.T) {
	res := frontend.Check(`fn outer() { let x = 1; let f = fn() { x = x + 1; return x; }; return f() + f(); } outer();`, frontend.Options{Filename: "closure.nil"})
	if !res.OK {
		t.Fatalf("source was rejected: %s", res.ErrSummary())
	}

	if _, err := CompileViaMir(res.Lowered); err != nil {
		t.Fatalf("mutable capture was refused by MIR: %v", err)
	}
}

func TestCompileViaMirRunsSupportedCore(t *testing.T) {
	res := frontend.Check(`let xs = [1, 2]; xs[0] = 9; let result = xs[0];`, frontend.Options{Filename: "core.nil"})
	if !res.OK {
		t.Fatalf("source was rejected: %s", res.ErrSummary())
	}

	if _, err := CompileViaMir(res.Lowered); err != nil {
		t.Fatalf("valid core program was refused by MIR: %v", err)
	}
}
