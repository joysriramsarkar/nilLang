package typecheck

import "testing"

// TestTaskBodiesAreTypeChecked pins the PR4 contract: a task body is ordinary
// code as far as the checker is concerned.
//
// Runtime faults stay runtime faults — division by zero is not a static error —
// but an undefined name or a statically non-callable call is now reported
// before the scheduler ever sees it.
func TestTaskBodiesAreTypeChecked(t *testing.T) {
	requireDiagnostic(t, `let f = task { let v = missing; return v; };`, "E0102")
	requireDiagnostic(t, `let f = task { let n = 5; return n(); };`, "E0106")

	accepted := []string{
		`let x = 40; let f = task { return x + 2; };`,
		`let f = task { return 1 / 0; };`,
		`let f = task { let xs = [1, 2]; xs[0] = 3; return xs[0]; };`,
	}
	for _, src := range accepted {
		if c, ok := checkSource(t, src); !ok {
			t.Errorf("valid task body rejected: %s\n%v", src, c.Diagnostics)
		}
	}
}
