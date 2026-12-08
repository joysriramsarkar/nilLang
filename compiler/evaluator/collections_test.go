package evaluator

import (
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/object"
)

func TestCollectionBuiltins(t *testing.T) {
	reversed, ok := testEval(`reverse([1, 2, 3]);`).(*object.Array)
	if !ok || len(reversed.Elements) != 3 || reversed.Elements[0].(*object.Integer).Value != 3 {
		t.Fatalf("reverse returned %#v", reversed)
	}

	sorted, ok := testEval(`sort([3, 1, 2]);`).(*object.Array)
	if !ok || sorted.Elements[0].(*object.Integer).Value != 1 || sorted.Elements[2].(*object.Integer).Value != 3 {
		t.Fatalf("sort returned %#v", sorted)
	}

	keys, ok := testEval(`keys({"b": 2, "a": 1});`).(*object.Array)
	if !ok || len(keys.Elements) != 2 || keys.Elements[0].(*object.String).Value != "b" {
		t.Fatalf("keys returned %#v", keys)
	}

	if got, ok := testEval(`hasKey({"a": 1}, "a");`).(*object.Boolean); !ok || !got.Value {
		t.Fatalf("hasKey(a) returned %#v", got)
	}
	if got, ok := testEval(`hasKey({"a": 1}, "b");`).(*object.Boolean); !ok || got.Value {
		t.Fatalf("hasKey(b) returned %#v", got)
	}

	if got, ok := testEval(`indexOf([10, 20], 20);`).(*object.Integer); !ok || got.Value != 1 {
		t.Fatalf("indexOf returned %#v", got)
	}
	if got, ok := testEval(`indexOf([10, 20], 99);`).(*object.Integer); !ok || got.Value != -1 {
		t.Fatalf("indexOf missing returned %#v", got)
	}
}
