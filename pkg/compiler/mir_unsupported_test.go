package compiler

import (
	"strings"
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
func TestCompileViaMirRefusesUnsupportedConstructs(t *testing.T) {
	res := frontend.Check(`let f = task { return 1; }; let result = await f;`, frontend.Options{Filename: "task.nil"})
	if !res.OK {
		t.Fatalf("source was rejected: %s", res.ErrSummary())
	}

	_, err := CompileViaMir(res.Lowered)
	if err == nil {
		t.Fatal("a task compiled through MIR without an error")
	}
	if !strings.Contains(err.Error(), "task") {
		t.Fatalf("error does not name the unsupported construct: %v", err)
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
