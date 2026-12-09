package oracle

import (
	"strings"
	"testing"
	"time"
)

func TestCompilerOracleSymbols(t *testing.T) {
	o := NewCompilerOracle()

	typesList := o.ListTypes()
	if len(typesList) == 0 {
		t.Fatalf("Expected non-empty types list")
	}

	sym, found := o.FindSymbol("puts")
	if !found {
		t.Fatalf("Expected builtin 'puts' in oracle")
	}
	if sym.State != StateStable {
		t.Errorf("Expected puts to be STABLE, got %s", sym.State)
	}

	sig := o.GenerateSignature("puts")
	if sig == "" {
		t.Errorf("Expected signature for puts")
	}
}

func TestCheckExpression(t *testing.T) {
	o := NewCompilerOracle()

	res, err := o.CheckExpression("let x = 10 + 20;")
	if err != nil {
		t.Fatalf("CheckExpression error: %v", err)
	}
	if !res.Valid {
		t.Errorf("Expected valid expression check, got errors: %v", res.Diagnostics)
	}
}

func TestVerifiedNoveltyPipeline(t *testing.T) {
	o := NewCompilerOracle()
	engine := NewVerifiedNoveltyEngine(o)

	proposal := &NoveltyProposal{
		Name:         "QuickSort",
		Author:       "AI-Developer",
		SourceCode:   "let sort = fn(arr) { return arr; };",
		Tests:        "assert(true, \"ok\");",
		Capabilities: []string{"Clock"},
		State:        StateExperimental,
	}

	report := engine.Verify(proposal)
	if report.FinalState != StateVerified {
		t.Fatalf("Expected proposal to be VERIFIED, got %s", report.FinalState)
	}
	if len(report.Stages) != 6 {
		t.Errorf("Expected 6 verification stages, got %d", len(report.Stages))
	}

	// Verify it registered in Oracle
	sym, found := o.FindSymbol("QuickSort")
	if !found || sym.State != StateVerified {
		t.Errorf("Expected QuickSort to be registered as VERIFIED in oracle")
	}
}

func verifiedFinalState(t *testing.T, prop *NoveltyProposal) *NoveltyReport {
	t.Helper()
	return NewVerifiedNoveltyEngine(NewCompilerOracle()).Verify(prop)
}

func TestVerifiedNoveltyRequiresExecutableTests(t *testing.T) {
	if prop := (&NoveltyProposal{Name: "empty"}); true {
		report := verifiedFinalState(t, prop)
		if report.FinalState == StateVerified {
			t.Fatal("a proposal with no test suite was certified")
		}
		if !strings.Contains(stageMessage(report, 4), "No executable test suite") {
			t.Fatalf("expected a stage-4 refusal, got %q", stageMessage(report, 4))
		}
	}

	t.Run("no assertions", func(t *testing.T) {
		report := verifiedFinalState(t, &NoveltyProposal{
			Name:       "no-assert",
			SourceCode: `let x = 1;`,
			Tests:      `let y = 2;`,
		})
		if report.FinalState == StateVerified {
			t.Fatal("a test suite with no assertions was certified")
		}
		if !strings.Contains(stageMessage(report, 4), "no assert") {
			t.Fatalf("expected a missing-assertion refusal, got %q", stageMessage(report, 4))
		}
	})

	t.Run("failing assertion", func(t *testing.T) {
		report := verifiedFinalState(t, &NoveltyProposal{
			Name:       "failing",
			SourceCode: `fn id(x) { return x; }`,
			Tests:      `assert(id(1) == 2, "boom");`,
		})
		if report.FinalState == StateVerified {
			t.Fatal("a failing assertion was certified")
		}
		if !strings.Contains(stageMessage(report, 4), "boom") {
			t.Fatalf("expected the assertion message in stage 4, got %q", stageMessage(report, 4))
		}
	})

	t.Run("syntax error", func(t *testing.T) {
		report := verifiedFinalState(t, &NoveltyProposal{
			Name:       "syntax",
			SourceCode: `let x = 1;`,
			Tests:      `assert(true`,
		})
		if report.FinalState == StateVerified {
			t.Fatal("an unparseable test suite was certified")
		}
	})
}

func TestVerifiedNoveltyExecutesPassingTests(t *testing.T) {
	report := verifiedFinalState(t, &NoveltyProposal{
		Name:       "doubler",
		Author:     "AI-Developer",
		SourceCode: `fn double(n) { return n * 2; }`,
		Tests:      `assert(double(2) == 4, "double");`,
	})
	if report.FinalState != StateVerified {
		t.Fatalf("a passing suite was not certified: %s", stageMessage(report, 4))
	}
	if !strings.Contains(stageMessage(report, 4), "Executed 1 assertion") {
		t.Fatalf("stage 4 did not report execution: %q", stageMessage(report, 4))
	}
}

func TestVerifiedNoveltyRequiresExecutedAssertions(t *testing.T) {
	// The helper contains an assert token but is never called. A token scan
	// alone would certify this; the executed count must not.
	report := verifiedFinalState(t, &NoveltyProposal{
		Name:       "uncalled-assert",
		SourceCode: `let x = 1;`,
		Tests:      `fn unusedTest() { assert(false, "never executed"); }`,
	})
	if report.FinalState == StateVerified {
		t.Fatal("a suite whose assertion never executed was certified")
	}
	if !strings.Contains(stageMessage(report, 4), "none executed") {
		t.Fatalf("expected an executed-assertion refusal, got %q", stageMessage(report, 4))
	}
}

func TestVerifiedNoveltyTimesOutRunawaySuite(t *testing.T) {
	previous := verificationTimeout
	verificationTimeout = 50 * time.Millisecond
	defer func() { verificationTimeout = previous }()

	report := verifiedFinalState(t, &NoveltyProposal{
		Name:       "runaway",
		SourceCode: `fn spin() { let i = 0; while (true) { i = i + 1; } }`,
		Tests:      `spin(); assert(true);`,
	})
	if report.FinalState == StateVerified {
		t.Fatal("a non-terminating suite was certified")
	}
	if !strings.Contains(stageMessage(report, 4), "timeout") {
		t.Fatalf("expected a timeout refusal, got %q", stageMessage(report, 4))
	}
}

func TestVerifiedNoveltyEnforcesLiveHeapBudget(t *testing.T) {
	previous := verificationLiveHeapLimit
	verificationLiveHeapLimit = 32 << 10
	defer func() { verificationLiveHeapLimit = previous }()

	// A large literal allocates a real element slice at evaluation time. A
	// string literal would not: the AST already owns the Go string and the
	// value object shares it, so the heap delta would stay under the limit.
	var elements strings.Builder
	for i := 0; i < 20000; i++ {
		if i > 0 {
			elements.WriteString(", ")
		}
		elements.WriteString("0")
	}
	tests := "let big = [" + elements.String() + "]; assert(len(big) > 10000);"

	report := verifiedFinalState(t, &NoveltyProposal{
		Name:       "heap-growth",
		SourceCode: `let seed = 1;`,
		Tests:      tests,
	})
	if report.FinalState == StateVerified {
		t.Fatal("a suite that grew the live heap past the budget was certified")
	}
	if !strings.Contains(stageMessage(report, 4), "live-heap budget") {
		t.Fatalf("expected a live-heap refusal, got %q", stageMessage(report, 4))
	}
}

func TestVerifiedNoveltyRefusesUnsandboxedCapabilities(t *testing.T) {
	for _, capName := range []string{"Process", "Filesystem", "Network", "Device"} {
		t.Run(capName, func(t *testing.T) {
			report := verifiedFinalState(t, &NoveltyProposal{
				Name:         "unsandboxed",
				SourceCode:   `let x = 1;`,
				Tests:        `assert(true);`,
				Capabilities: []string{capName},
			})
			if report.FinalState == StateVerified {
				t.Fatalf("a proposal requesting %s was certified without an OS sandbox", capName)
			}
			if !strings.Contains(stageMessage(report, 5), "sandbox policy") {
				t.Fatalf("expected a stage-5 sandbox refusal for %s, got %q", capName, stageMessage(report, 5))
			}
		})
	}
}

func TestVerifiedNoveltyRejectsUnknownCapabilities(t *testing.T) {
	report := verifiedFinalState(t, &NoveltyProposal{
		Name:         "unknown-cap",
		SourceCode:   `let x = 1;`,
		Tests:        `assert(true);`,
		Capabilities: []string{"telekinesis"},
	})
	if report.FinalState == StateVerified {
		t.Fatal("a proposal with an unenforceable capability was certified")
	}
	if !strings.Contains(stageMessage(report, 5), "Unknown capability") {
		t.Fatalf("expected a stage-5 refusal, got %q", stageMessage(report, 5))
	}
}

func stageMessage(report *NoveltyReport, index int) string {
	for _, stage := range report.Stages {
		if stage.StageIndex == index {
			return stage.Message
		}
	}
	return ""
}
