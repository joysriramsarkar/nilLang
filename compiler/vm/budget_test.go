package vm

import (
	"errors"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/object"
)

func TestExecutionBudgetStopsRunawayVM(t *testing.T) {
	machine := New(compileSource(t, `let i = 0; while (true) { i = i + 1; }`))
	budget := object.NewExecutionBudget(500, 0)
	machine.SetExecutionBudget(budget)

	err := machine.Run()
	if err == nil {
		t.Fatal("a runaway program ran without error")
	}
	var runtimeErr *object.RuntimeError
	if !errors.As(err, &runtimeErr) {
		t.Fatalf("got %T %v, want a RuntimeError", err, err)
	}
	if runtimeErr.Category != object.CategoryResourceLimit {
		t.Fatalf("got category %s, want ResourceLimit", runtimeErr.Category)
	}
	if budget.Steps() <= budget.StepLimit() {
		t.Fatalf("budget reported exhaustion after only %d of %d instructions", budget.Steps(), budget.StepLimit())
	}
}
