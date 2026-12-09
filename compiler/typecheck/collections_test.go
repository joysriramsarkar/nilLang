package typecheck

import (
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/types"
)

// Checked indexing and the collection helpers answer a type that carries the
// container's element type. Registered as `Any` they would erase it, and an
// invalid receiver would be accepted until run time.

func TestCheckedIndexingReturnsOptional(t *testing.T) {
	src := `let numbers: Array<Int> = [1]; let probe = get(numbers, 0);`
	c, ok := checkSource(t, src)
	if !ok {
		t.Fatalf("checked array read rejected: %v", c.Diagnostics)
	}
	if got := probeVar(t, c, src); !got.Equals(&types.OptionalType{Base: types.Int}) {
		t.Fatalf("got %s, want ?Int", got.String())
	}

	hashSrc := `let user: Hash<String, Int> = {"a": 1}; let probe = get(user, "a");`
	c, ok = checkSource(t, hashSrc)
	if !ok {
		t.Fatalf("checked hash read rejected: %v", c.Diagnostics)
	}
	if got := probeVar(t, c, hashSrc); !got.Equals(&types.OptionalType{Base: types.Int}) {
		t.Fatalf("got %s, want ?Int", got.String())
	}

	// The optional cannot be read as a bare element; unwrapping is required.
	requireDiagnostic(t, `let numbers: Array<Int> = [1]; let x: Int = get(numbers, 0);`, "E0101")
	requireDiagnostic(t, `let n = 1; let probe = get(n, 0);`, "E0112")
}

func TestSleepAndRandomAreTyped(t *testing.T) {
	c, ok := checkSource(t, `sleep(1); let probe = random();`)
	if !ok {
		t.Fatalf("sleep/random rejected: %v", c.Diagnostics)
	}
	if got := probeVar(t, c, `sleep(1); let probe = random();`); !got.Equals(types.Float) {
		t.Fatalf("random inferred %s, want Float", got.String())
	}
	requireDiagnostic(t, `sleep("later");`, "E0101")
	requireDiagnostic(t, `let probe: Int = random();`, "E0101")
}

func TestCollectionHelpersAreTypeAware(t *testing.T) {
	requireDiagnostic(t, `let n = 1; let probe = sort(n);`, "E0112")
	requireDiagnostic(t, `let n = 1; let probe = reverse(n);`, "E0112")
	requireDiagnostic(t, `let n = 1; let probe = keys(n);`, "E0112")
	requireDiagnostic(t, `let xs: Array<Int> = [1]; let probe = hasKey(xs, 1);`, "E0112")

	sortSrc := `let xs: Array<Int> = [1]; let probe = sort(xs);`
	c, ok := checkSource(t, sortSrc)
	if !ok {
		t.Fatalf("sort(Array<Int>) rejected: %v", c.Diagnostics)
	}
	if got := probeVar(t, c, sortSrc); !got.Equals(&types.GenericType{Base: "Array", Parameters: []types.Type{types.Int}}) {
		t.Fatalf("got %s, want Array<Int>", got.String())
	}

	keysSrc := `let user: Hash<String, Int> = {"a": 1}; let probe = keys(user);`
	c, ok = checkSource(t, keysSrc)
	if !ok {
		t.Fatalf("keys(Hash<String,Int>) rejected: %v", c.Diagnostics)
	}
	if got := probeVar(t, c, keysSrc); !got.Equals(&types.GenericType{Base: "Array", Parameters: []types.Type{types.String}}) {
		t.Fatalf("got %s, want Array<String>", got.String())
	}
}
