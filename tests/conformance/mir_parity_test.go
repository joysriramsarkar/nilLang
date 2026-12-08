package conformance

import (
	"fmt"
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/tests/conformance/run"
)

// TestMIRMatchesDirectVM measures the canonical IR path against the AST path
// over the whole conformance corpus, not only the MIR package's own cases.
//
// A construct MIR cannot lower is counted as skipped: CompileViaMir refuses it,
// which is the useful failure. A construct it does lower must produce the same
// answer as the long-tested compiler — there is no allow-list of known
// mismatches left.
func TestMIRMatchesDirectVM(t *testing.T) {
	var (
		compared    int
		unsupported int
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
		if direct.Failed || viaMir.Failed || direct.Text != viaMir.Text {
			failures = append(failures, fmt.Sprintf(
				"%s: direct VM %q (failed=%v), MIR %q (failed=%v)",
				tc.Name, direct.Text, direct.Failed, viaMir.Text, viaMir.Failed))
		}
	}

	for _, failure := range failures {
		t.Error(failure)
	}
	t.Logf("MIR compared %d programs; %d were refused as unsupported", compared, unsupported)

	if compared < 200 {
		t.Fatalf("MIR compared only %d programs; the corpus or the backend has regressed", compared)
	}
}
