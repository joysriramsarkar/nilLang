package conformance

import (
	"fmt"
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/tests/conformance/run"
)

// mirKnownMismatches is the work queue for making the canonical IR path
// authoritative.
//
// These programs run correctly on the evaluator and the AST compiler but MIR
// still answers differently. They are recorded rather than silently skipped so
// that the list is visible: reducing it is the remaining half of L3.4. A program
// not on this list must agree, and a listed program that starts agreeing fails
// the test so the entry is removed instead of rotting.
var mirKnownMismatches = map[string]bool{
	"Const Function Returns Value":                 true,
	"Function Sees Global Variable":                true,
	"Match Binding":                                true,
	"Match Enum Payload":                           true,
	"Match Err Payload":                            true,
	"Match Guard False":                            true,
	"Match Literal":                                true,
	"Match Nested":                                 true,
	"Match Ok":                                     true,
	"Match Or Pattern":                             true,
	"Match Struct Pattern":                         true,
	"Match Subject Evaluated Once":                 true,
	"Nested Closure Captures Nearest Shadow":       true,
	"Nested Function Accessing Outer Param":        true,
	"Nested Ternary Style If Expression In RValue": true,
	"Safe Access Guards The Whole Chain":           true,
	"Safe Access On Null Is Null":                  true,
	"Safe Access Then Coalesce":                    true,
	"Shadowing Function Parameter In Nested Function Preserves Outer Arg": true,
	"Three Level Nested Closure":                                          true,
	"Three Level Scope Variable Visibility":                               true,
	"While Let Empty Stops Immediately":                                   true,
	"While Let Enum Pattern":                                              true,
	"While Let Ok Result":                                                 true,
	"While Let Some":                                                      true,
	"While Let With Break":                                                true,
	"While Let With Continue":                                             true,
}

// TestMIRMatchesDirectVM measures the canonical IR path against the AST path
// over the whole conformance corpus, not only the MIR package's own cases.
//
// A construct MIR cannot lower is counted as skipped: CompileViaMir refuses it,
// which is the useful failure. A construct it does lower must produce the same
// answer as the long-tested compiler, unless it is in the recorded work queue
// above.
func TestMIRMatchesDirectVM(t *testing.T) {
	var (
		compared    int
		known       int
		unsupported int
		seenKnown   = make(map[string]bool)
		failures    []string
	)

	for _, tc := range conformanceCases {
		if tc.ExpectError != "" {
			continue
		}
		program, ok := run.Lower(tc.Source)
		if !ok {
			continue
		}

		direct := run.VM(program)
		viaMir := run.MIR(program)
		if viaMir.Skipped != "" {
			if strings.Contains(viaMir.Skipped, "does not support") {
				unsupported++
			}
			continue
		}

		compared++
		mismatch := direct.Failed || viaMir.Failed || direct.Text != viaMir.Text
		if !mismatch {
			continue
		}

		if mirKnownMismatches[tc.Name] {
			seenKnown[tc.Name] = true
			known++
			continue
		}

		failures = append(failures, fmt.Sprintf(
			"%s: direct VM %q (failed=%v), MIR %q (failed=%v)",
			tc.Name, direct.Text, direct.Failed, viaMir.Text, viaMir.Failed))
	}

	for _, failure := range failures {
		t.Error(failure)
	}
	for name := range mirKnownMismatches {
		if !seenKnown[name] {
			t.Errorf("MIR now agrees on %q; remove it from mirKnownMismatches", name)
		}
	}
	t.Logf("MIR compared %d programs (%d known mismatches); %d were refused as unsupported",
		compared, known, unsupported)

	if compared < 200 {
		t.Fatalf("MIR compared only %d programs; the corpus or the backend has regressed", compared)
	}
}
