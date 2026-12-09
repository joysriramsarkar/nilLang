package evaluator

import (
	"sync"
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

	if got, ok := testEval(`len({"a": 1, "b": 2});`).(*object.Integer); !ok || got.Value != 2 {
		t.Fatalf("len(hash) returned %#v, want 2", got)
	}
}

func TestSortRejectsUnsupportedSingleElement(t *testing.T) {
	got := testEval(`sort([true]);`)
	if got.Type() != object.ERROR_OBJ {
		t.Fatalf("sort([true]) returned %#v, want an error", got)
	}

	empty, ok := testEval(`sort([]);`).(*object.Array)
	if !ok || len(empty.Elements) != 0 {
		t.Fatalf("sort([]) returned %#v", empty)
	}
}

func TestCheckedIndexing(t *testing.T) {
	present, ok := testEval(`get([10, 20], 1);`).(*object.Optional)
	if !ok || !present.HasValue || present.Value.(*object.Integer).Value != 20 {
		t.Fatalf("get present returned %#v", present)
	}

	missing, ok := testEval(`get([10, 20], 9);`).(*object.Optional)
	if !ok || missing.HasValue {
		t.Fatalf("get out-of-range returned %#v", missing)
	}

	hashHit, ok := testEval(`get({"a": 1}, "a");`).(*object.Optional)
	if !ok || !hashHit.HasValue || hashHit.Value.(*object.Integer).Value != 1 {
		t.Fatalf("get hash hit returned %#v", hashHit)
	}
	hashMiss, ok := testEval(`get({"a": 1}, "b");`).(*object.Optional)
	if !ok || hashMiss.HasValue {
		t.Fatalf("get hash miss returned %#v", hashMiss)
	}

	if got := testEval(`get(1, 0);`); got.Type() != object.ERROR_OBJ {
		t.Fatalf("get on an integer returned %#v, want an error", got)
	}
}

// TestCollectionHelpersRaceWithWriters runs the helpers while another goroutine
// appends. The helpers used to read Elements directly; under -race this test
// reports the unsynchronised access instead of the helpers' own locking.
func TestCollectionHelpersRaceWithWriters(t *testing.T) {
	items := &object.Array{Elements: []object.Object{&object.Integer{Value: 1}}}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			builtinReverse(items)
			builtinSort(items)
			items.Snapshot()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			items.Append(&object.Integer{Value: int64(i)})
		}
	}()
	wg.Wait()
}
