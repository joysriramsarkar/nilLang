package evaluator

import (
	"errors"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/object"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
)

func evalWithBudget(t *testing.T, source string, budget *object.ExecutionBudget) object.Object {
	t.Helper()
	p := parser.New(lexer.New(source))
	program := p.ParseProgram()
	if len(p.Errors()) > 0 {
		t.Fatalf("%s: parse errors: %v", source, p.Errors())
	}
	env := object.NewEnvironment()
	env.SetBudget(budget)
	for name, builtin := range Builtins {
		env.Set(name, builtin)
	}
	return Eval(program, env)
}

func TestExecutionBudgetStopsRunawayLoop(t *testing.T) {
	budget := object.NewExecutionBudget(500, 0)
	got := evalWithBudget(t, `let i = 0; while (true) { i = i + 1; }`, budget)

	var runtimeErr *object.RuntimeError
	if !errors.As(errorOf(got), &runtimeErr) {
		t.Fatalf("got %#v, want a runtime error", got)
	}
	if runtimeErr.Category != object.CategoryResourceLimit {
		t.Fatalf("got category %s, want ResourceLimit", runtimeErr.Category)
	}
	if budget.Steps() <= budget.StepLimit() {
		t.Fatalf("budget reported exhaustion after only %d of %d steps", budget.Steps(), budget.StepLimit())
	}
}

func TestExecutionBudgetAccountsAllocations(t *testing.T) {
	budget := object.NewExecutionBudget(0, 8)
	got := evalWithBudget(t, `[1, 2, 3];`, budget)
	var runtimeErr *object.RuntimeError
	if !errors.As(errorOf(got), &runtimeErr) {
		t.Fatalf("got %#v, want a runtime error", got)
	}
	if runtimeErr.Category != object.CategoryResourceLimit {
		t.Fatalf("got category %s, want ResourceLimit", runtimeErr.Category)
	}
}

func TestExecutionBudgetAccountsBuiltinResults(t *testing.T) {
	// The literal alone fits; the array push produces a larger fresh list and
	// must be charged too, or a loop that only calls push escapes the budget.
	budget := object.NewExecutionBudget(0, 12)
	got := evalWithBudget(t, `push([1], 2);`, budget)
	var runtimeErr *object.RuntimeError
	if !errors.As(errorOf(got), &runtimeErr) {
		t.Fatalf("got %#v, want a runtime error", got)
	}
	if runtimeErr.Category != object.CategoryResourceLimit {
		t.Fatalf("got category %s, want ResourceLimit", runtimeErr.Category)
	}
}

func TestExecutionBudgetIsInheritedByChildEnvironments(t *testing.T) {
	budget := object.NewExecutionBudget(10, 0)
	outer := object.NewEnvironment()
	outer.SetBudget(budget)
	child := object.NewEnclosedEnvironment(outer)
	if child.BudgetValue() != budget {
		t.Fatal("child environment did not inherit the budget")
	}
}

func TestExecutionBudgetUnlimitedWhenNil(t *testing.T) {
	got := evalWithBudget(t, `let total = 0; for i in 0..10 { total = total + i; } total;`, nil)
	integer, ok := got.(*object.Integer)
	if !ok || integer.Value != 45 {
		t.Fatalf("got %#v, want 45", got)
	}
}
