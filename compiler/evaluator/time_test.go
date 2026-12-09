package evaluator

import (
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/object"
)

func TestSleepAndRandomBuiltins(t *testing.T) {
	if got := testEval(`sleep(1);`); got.Type() != object.NULL_OBJ {
		t.Fatalf("sleep returned %#v, want null", got)
	}
	if got := testEval(`sleep(-1);`); got.Type() != object.ERROR_OBJ {
		t.Fatalf("sleep(-1) returned %#v, want an error", got)
	}
	if got := testEval(`sleep("later");`); got.Type() != object.ERROR_OBJ {
		t.Fatalf("sleep with a string returned %#v, want an error", got)
	}

	value, ok := testEval(`random();`).(*object.Float)
	if !ok {
		t.Fatalf("random did not return a float")
	}
	if value.Value < 0 || value.Value >= 1 {
		t.Fatalf("random returned %v, want [0, 1)", value.Value)
	}
	if got := testEval(`random(1);`); got.Type() != object.ERROR_OBJ {
		t.Fatalf("random with an argument returned %#v, want an error", got)
	}
}
