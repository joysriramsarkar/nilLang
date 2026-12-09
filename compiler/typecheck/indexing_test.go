package typecheck

import (
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/types"
)

// TestIndexExpressionTypes covers the element type of a read.
//
// The checker used to answer Any for every index expression, so a declared
// Array<Int> or Hash<String, Int> lost its element type at the first subscript.
func TestIndexExpressionTypes(t *testing.T) {
	t.Run("array element", func(t *testing.T) {
		const src = `let numbers: Array<Int> = [1, 2]; let probe = numbers[0];`
		c, ok := checkSource(t, src)
		if !ok {
			t.Fatalf("valid source rejected: %v", c.Diagnostics)
		}
		if got := probeVar(t, c, src); !got.Equals(types.Int) {
			t.Fatalf("got %s, want Int", got.String())
		}
	})

	t.Run("hash value", func(t *testing.T) {
		const src = `let user: Hash<String, Int> = {"age": 25}; let probe = user["age"];`
		c, ok := checkSource(t, src)
		if !ok {
			t.Fatalf("valid source rejected: %v", c.Diagnostics)
		}
		if got := probeVar(t, c, src); !got.Equals(types.Int) {
			t.Fatalf("got %s, want Int", got.String())
		}
	})

	t.Run("string element", func(t *testing.T) {
		const src = `let probe = "abc"[0];`
		c, ok := checkSource(t, src)
		if !ok {
			t.Fatalf("valid source rejected: %v", c.Diagnostics)
		}
		if got := probeVar(t, c, src); !got.Equals(types.String) {
			t.Fatalf("got %s, want String", got.String())
		}
	})
}

func TestIndexAssignmentChecksElementType(t *testing.T) {
	t.Run("array value mismatch", func(t *testing.T) {
		requireDiagnostic(t, `let numbers: Array<Int> = [1]; numbers[0] = "x";`, "E0101")
	})

	t.Run("array value accepted", func(t *testing.T) {
		c, ok := checkSource(t, `let numbers: Array<Int> = [1]; numbers[0] = 2;`)
		if !ok {
			t.Fatalf("valid assignment rejected: %v", c.Diagnostics)
		}
	})

	t.Run("hash value mismatch", func(t *testing.T) {
		requireDiagnostic(t, `let user: Hash<String, Int> = {"age": 1}; user["age"] = "x";`, "E0101")
	})

	t.Run("hash key mismatch", func(t *testing.T) {
		requireDiagnostic(t, `let user: Hash<String, Int> = {"age": 1}; user[1] = 2;`, "E0101")
	})

	t.Run("non-collection target", func(t *testing.T) {
		requireDiagnostic(t, `let n = 1; n[0] = 2;`, "E0101")
	})
}

func TestMutableCollectionsAreInvariant(t *testing.T) {
	// Aliasing a concrete array through an Array<Any> name would let a String
	// be written into storage every other holder believes is Array<Int>.
	requireDiagnostic(t, `let numbers: Array<Int> = [1]; let values: Array<Any> = numbers; values[0] = "x";`, "E0101")

	// The reverse alias is just as unsound: a variable already typed
	// Array<Any> must not be renamed to Array<Int>, or a String written
	// through the Any name is read back as an Int through the Int name.
	requireDiagnostic(t, `let mixed: Array<Any> = [1]; let numbers: Array<Int> = mixed;`, "E0101")

	// The same invariance holds for a mutable hash.
	requireDiagnostic(t, `let mixed: Hash<String, Any> = {"a": 1}; let numbers: Hash<String, Int> = mixed;`, "E0101")

	// A literal has no identity to alias, so widening it is safe.
	c, ok := checkSource(t, `let values: Array<Any> = [1, 2];`)
	if !ok {
		t.Fatalf("literal widening rejected: %v", c.Diagnostics)
	}

	// ... and an element that does not fit the declaration is still refused.
	requireDiagnostic(t, `let values: Array<Int> = ["x"];`, "E0101")
}

func TestInvalidContainerIndexingIsRejected(t *testing.T) {
	// A definitely non-indexable receiver used to fall through to Any, which
	// let the error surface only at run time (or not at all, if the value was
	// never read).
	requireDiagnostic(t, `let n = 1; let probe = n[0];`, "E0101")
	requireDiagnostic(t, `let b = true; let probe = b[0];`, "E0101")

	// An unknown receiver is still allowed: it may hold a collection.
	c, ok := checkSource(t, `let x: Any = 1; let probe = x[0];`)
	if !ok {
		t.Fatalf("unknown receiver rejected: %v", c.Diagnostics)
	}
}

func TestStructMemberAssignmentChecksFieldType(t *testing.T) {
	requireDiagnostic(t, `struct P { x: Int } let p = P { x: 1 }; p.x = "s";`, "E0101")
	requireDiagnostic(t, `struct P { x: Int } let p = P { x: 1 }; p.y = 2;`, "E0111")

	c, ok := checkSource(t, `struct P { x: Int } let p = P { x: 1 }; p.x = 2;`)
	if !ok {
		t.Fatalf("valid field assignment rejected: %v", c.Diagnostics)
	}
}

func requireDiagnostic(t *testing.T, src, code string) {
	t.Helper()

	c, ok := checkSource(t, src)
	if ok {
		t.Fatalf("expected the checker to reject %q", src)
	}
	for _, d := range c.Diagnostics {
		if d.Code == code {
			return
		}
	}
	t.Fatalf("expected %s, got %v", code, c.Diagnostics)
}
