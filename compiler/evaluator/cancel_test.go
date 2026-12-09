package evaluator

import (
	"errors"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/object"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
	"github.com/joysriramsarkar/nilLang/runtime/concurrency"
)

// A cancelled scope must stop an evaluator loop between iterations. Before
// this, a body with no yield ignored Cancel() until the loop finished, while the
// VM polled its scope every 256 instructions.
func TestCancelledScopeInterruptsLoops(t *testing.T) {
	for _, source := range []string{
		`let i = 0; while (i < 100000000) { i = i + 1; }`,
		`for i in 0..100000000 { let x = i; }`,
		`for x in [1, 2, 3] { let y = x; }`,
	} {
		scope := concurrency.NewTaskScope(nil)
		scope.Cancel()

		env := object.NewEnvironment()
		env.SetScope(scope)
		for name, builtin := range Builtins {
			env.Set(name, builtin)
		}

		p := parser.New(lexer.New(source))
		program := p.ParseProgram()
		if len(p.Errors()) > 0 {
			t.Fatalf("%s: parse errors: %v", source, p.Errors())
		}

		got := Eval(program, env)
		var runtimeErr *object.RuntimeError
		if !errors.As(errorOf(got), &runtimeErr) {
			t.Fatalf("%s: got %#v, want a runtime error", source, got)
		}
		if runtimeErr.Category != object.CategoryTaskCancelled {
			t.Fatalf("%s: got category %s, want TaskCancelled", source, runtimeErr.Category)
		}
	}
}

// errorOf adapts an evaluator error object to Go's error interface.
func errorOf(obj object.Object) error {
	if errObj, ok := obj.(*object.Error); ok {
		return errors.New(errObj.Message)
	}
	if runtimeErr, ok := obj.(*object.RuntimeError); ok {
		return runtimeErr
	}
	return nil
}
