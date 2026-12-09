package oracle

import (
	"fmt"
	"strings"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/capability"
	"github.com/joysriramsarkar/nilLang/compiler/hir"
	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/mir"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
	"github.com/joysriramsarkar/nilLang/compiler/token"
	"github.com/joysriramsarkar/nilLang/compiler/typecheck"
	"github.com/joysriramsarkar/nilLang/pkg/sandbox"
)

// verificationTimeout bounds one proposal's test execution. The sandbox child
// enforces it internally; the parent adds a grace period and kills the process
// tree if the child ignores it.
var verificationTimeout = 30 * time.Second

// Per-proposal execution budget, shared by the evaluator and the VM inside the
// sandbox child. A step is one AST node in the evaluator and one instruction in
// the VM.
var (
	verificationStepLimit   uint64 = 50_000_000
	verificationMemoryLimit uint64 = 256 << 20

	// verificationLiveHeapLimit samples the child's heap as a backstop to the
	// accounted allocation budget.
	verificationLiveHeapLimit uint64 = 512 << 20
)

type NoveltyProposal struct {
	Name         string   `json:"name"`
	Author       string   `json:"author"`
	SourceCode   string   `json:"source_code"`
	Tests        string   `json:"tests,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	State        State    `json:"state"`
}

type StageResult struct {
	StageIndex int    `json:"stage_index"`
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	Message    string `json:"message"`
}

type NoveltyReport struct {
	ProposalName string        `json:"proposal_name"`
	FinalState   State         `json:"final_state"`
	Stages       []StageResult `json:"stages"`
}

type VerifiedNoveltyEngine struct {
	oracle *CompilerOracle
}

func NewVerifiedNoveltyEngine(o *CompilerOracle) *VerifiedNoveltyEngine {
	if o == nil {
		o = NewCompilerOracle()
	}
	return &VerifiedNoveltyEngine{oracle: o}
}

// Verify executes the 6-stage verification pipeline on an AI proposal
func (e *VerifiedNoveltyEngine) Verify(prop *NoveltyProposal) *NoveltyReport {
	report := &NoveltyReport{
		ProposalName: prop.Name,
		FinalState:   StateExperimental,
		Stages:       []StageResult{},
	}

	// ── STAGE 1: Lexical & AST Parse Check ──
	l := lexer.New(prop.SourceCode)
	p := parser.New(l)
	prog := p.ParseProgram()
	if len(p.Errors()) > 0 {
		report.Stages = append(report.Stages, StageResult{
			StageIndex: 1,
			Name:       "Lexical & AST Parse Check",
			Passed:     false,
			Message:    fmt.Sprintf("Parse errors: %s", strings.Join(p.Errors(), "; ")),
		})
		return report
	}
	report.Stages = append(report.Stages, StageResult{
		StageIndex: 1,
		Name:       "Lexical & AST Parse Check",
		Passed:     true,
		Message:    "Source code conforms to strict canonical grammar",
	})

	// ── STAGE 2: Static Type & Capability Safety Validation ──
	checker := typecheck.NewChecker()
	for _, cap := range prop.Capabilities {
		checker.EnableCapability(cap)
	}
	typeOk := checker.CheckProgram(prog)
	if !typeOk && len(checker.Diagnostics) > 0 {
		var msgs []string
		for _, d := range checker.Diagnostics {
			msgs = append(msgs, d.Message)
		}
		report.Stages = append(report.Stages, StageResult{
			StageIndex: 2,
			Name:       "Type & Capability Safety Validation",
			Passed:     false,
			Message:    fmt.Sprintf("Type/Capability violations: %s", strings.Join(msgs, "; ")),
		})
		return report
	}
	report.Stages = append(report.Stages, StageResult{
		StageIndex: 2,
		Name:       "Type & Capability Safety Validation",
		Passed:     true,
		Message:    "Type safety and declared capabilities verified",
	})

	// ── STAGE 3: HIR/MIR Compilation & IR Optimization ──
	lowerer := hir.NewLowerer()
	hProg := lowerer.LowerProgram(prog)
	opt := hir.NewOptimizer()
	optProg := opt.Optimize(hProg)

	mirLowerer := mir.NewLowerer()
	mirProg := mirLowerer.LowerHIR(optProg)
	if mirProg.Main == nil && len(mirProg.Functions) == 0 {
		report.Stages = append(report.Stages, StageResult{
			StageIndex: 3,
			Name:       "HIR/MIR Compilation & Optimization",
			Passed:     false,
			Message:    "Failed to lower into valid MIR control flow graph",
		})
		return report
	}
	report.Stages = append(report.Stages, StageResult{
		StageIndex: 3,
		Name:       "HIR/MIR Compilation & Optimization",
		Passed:     true,
		Message:    "Successfully lowered to optimized MIR control flow graph",
	})

	// ── STAGE 4: Unit & Property Assertion Test Suite ──
	//
	// The suite is executed, not merely parsed. A proposal with no tests, no
	// assertions, a failing assertion, or a test that does not compile cannot
	// reach Verified: parsing a file proves only that it is a file.
	testPassed, testMsg := runTestSuite(prop)
	report.Stages = append(report.Stages, StageResult{
		StageIndex: 4,
		Name:       "Unit & Property Assertion Suite",
		Passed:     testPassed,
		Message:    testMsg,
	})
	if !testPassed {
		return report
	}

	// ── STAGE 5: Sandbox Capability & Security Audit ──
	//
	// A proposal's declaration is a request, not a grant. The sandbox bounds
	// the process (rlimits/seccomp on Unix, a Job Object on Windows), but the
	// language policy is still defence in depth: capabilities whose effects
	// cross the host boundary are refused rather than merely sandboxed.
	secPassed := true
	secMsg := "Capability sandbox audit clean"
	for _, c := range prop.Capabilities {
		normalized := capability.NormalizeName(c)
		if normalized == "rawroot" || normalized == "directhardwarewrite" {
			secPassed = false
			secMsg = fmt.Sprintf("Illegal un-sandboxed capability requested: %s", c)
			break
		}
		if !knownCapability(normalized) {
			secPassed = false
			secMsg = fmt.Sprintf("Unknown capability %q is not part of the runtime capability set", c)
			break
		}
		if !capability.VerificationAllowed(normalized) {
			secPassed = false
			secMsg = fmt.Sprintf("Capability %q is refused by the verifier's sandbox policy", c)
			break
		}
	}
	report.Stages = append(report.Stages, StageResult{
		StageIndex: 5,
		Name:       "Sandbox Capability & Security Audit",
		Passed:     secPassed,
		Message:    secMsg,
	})
	if !secPassed {
		return report
	}

	// ── STAGE 6: Verified Certification & Registration ──
	prop.State = StateVerified
	report.FinalState = StateVerified
	report.Stages = append(report.Stages, StageResult{
		StageIndex: 6,
		Name:       "Certification & Promotion",
		Passed:     true,
		Message:    fmt.Sprintf("Novelty successfully certified as %s in Language Oracle", StateVerified),
	})

	// Register in oracle
	e.oracle.RegisterSymbol(Symbol{
		Name:         prop.Name,
		Kind:         "FUNCTION",
		TypeSig:      fmt.Sprintf("novelty %s", prop.Name),
		Doc:          fmt.Sprintf("Verified novelty by %s", prop.Author),
		State:        StateVerified,
		Capabilities: prop.Capabilities,
	})

	return report
}

// runTestSuite parses, type-checks and executes a proposal's tests against its
// source, in one program so the tests can call what the source declares.
//
// It deliberately refuses to certify a suite that has nothing to run. The
// previous implementation only parsed the tests; an empty suite and a suite
// whose assertions were never evaluated both reached Verified.
func runTestSuite(prop *NoveltyProposal) (passed bool, message string) {
	// A proposal is untrusted input. The evaluator is not a sandbox and a
	// malformed dynamic value can panic it; a verifier that dies with the
	// process has turned a rejected proposal into a denial of service.
	defer func() {
		if recovered := recover(); recovered != nil {
			passed = false
			message = fmt.Sprintf("Test suite panicked: %v", recovered)
		}
	}()

	if strings.TrimSpace(prop.Tests) == "" {
		return false, "No executable test suite: a proposal without tests cannot be Verified"
	}
	assertions := countAssertions(prop.Tests)
	if assertions == 0 {
		return false, "Test suite contains no assert(...) calls"
	}

	response, err := sandbox.Run(sandbox.Request{
		SourceCode:    prop.SourceCode,
		Tests:         prop.Tests,
		Capabilities:  capability.VerificationGranted(prop.Capabilities),
		TimeoutMillis: int64(verificationTimeout / time.Millisecond),
		StepLimit:     verificationStepLimit,
		MemoryLimit:   verificationMemoryLimit,
		LiveHeapLimit: verificationLiveHeapLimit,
	})
	if err != nil {
		return false, fmt.Sprintf("Sandboxed test execution failed: %s", err)
	}
	if !response.Passed {
		message := response.Message
		if message == "" {
			message = "Sandboxed test execution produced no verdict"
		}
		return false, message
	}
	return true, fmt.Sprintf("Executed %d assertion(s) successfully in the sandbox on the evaluator and the canonical MIR/VM path", response.Executed)
}

// countAssertions counts `assert(` tokens in a source fragment. A token scan is
// enough here: the fragment is about to be parsed and type-checked anyway, and
// the scan only answers whether there is anything to execute.
func countAssertions(source string) int {
	l := lexer.New(source)
	count := 0
	previousWasAssert := false
	for {
		tok := l.NextToken()
		if tok.Type == token.EOF {
			return count
		}
		if previousWasAssert && tok.Type == token.LPAREN {
			count++
		}
		previousWasAssert = tok.Type == token.IDENT && tok.Literal == "assert"
	}
}

// knownCapability is the runtime's capability vocabulary. A verifier should not
// certify a proposal that asks for a name the host cannot enforce.
func knownCapability(name string) bool {
	switch name {
	case capability.Core, capability.Stdout, capability.Stderr, capability.Stdin,
		capability.Clock, capability.Environment, capability.Filesystem,
		capability.Process, capability.Network, capability.Database,
		capability.Crypto, capability.Random, capability.Clipboard,
		capability.Device, capability.Sensors, capability.Camera,
		capability.Location, capability.Notifications, capability.UI,
		capability.Async:
		return true
	default:
		return false
	}
}
