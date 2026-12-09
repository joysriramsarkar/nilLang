package oracle

import (
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/capability"
	"github.com/joysriramsarkar/nilLang/compiler/evaluator"
	"github.com/joysriramsarkar/nilLang/compiler/hir"
	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/mir"
	"github.com/joysriramsarkar/nilLang/compiler/object"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
	"github.com/joysriramsarkar/nilLang/compiler/token"
	"github.com/joysriramsarkar/nilLang/compiler/typecheck"
	"github.com/joysriramsarkar/nilLang/compiler/vm"
	pkgcompiler "github.com/joysriramsarkar/nilLang/pkg/compiler"
	"github.com/joysriramsarkar/nilLang/runtime/concurrency"
)

// verificationTimeout bounds one proposal's test execution. Both engines poll
// their cancellation scope, so this stops a runaway loop or recursion between
// instructions; it cannot interrupt a blocking host builtin, which is why those
// capabilities are refused at stage 5.
var verificationTimeout = 30 * time.Second

// Per-proposal execution budget, shared by the evaluator and the VM. A step is
// one AST node in the evaluator and one instruction in the VM; the memory figure
// is the accounted allocation lower bound described on object.ExecutionBudget.
var (
	verificationStepLimit   uint64 = 50_000_000
	verificationMemoryLimit uint64 = 256 << 20

	// verificationLiveHeapLimit samples the process heap as a backstop to the
	// accounted allocation budget. It answers the case the accounting cannot
	// see: a value that is genuinely live but was never charged, such as an
	// allocation inside a host builtin. Zero disables the sample.
	verificationLiveHeapLimit uint64 = 512 << 20
	verificationHeapPoll             = 20 * time.Millisecond
)

// watchLiveHeap cancels the run if process heap growth crosses the limit. It is
// a sampler, not an allocator: a short burst can finish between ticks, which is
// why the evaluator and VM paths also take a final reading after they return.
func watchLiveHeap(baseline, limit uint64, poll time.Duration, scope *concurrency.Task,
	exceeded *atomic.Bool) func() {
	if limit == 0 {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(poll)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if heapGrowthExceeded(baseline, limit) {
					exceeded.Store(true)
					scope.Cancel()
					return
				}
			}
		}
	}()
	return func() { close(done) }
}

func heapGrowthExceeded(baseline, limit uint64) bool {
	if limit == 0 {
		return false
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc > baseline && stats.HeapAlloc-baseline > limit
}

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
	// A proposal's declaration is a request, not a grant. The verifier has no
	// OS-level sandbox, so it can only certify proposals whose reach is
	// bounded by what the process itself can enforce. Process, filesystem,
	// network and device access are refused here rather than pretended to be
	// contained.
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
		if !verificationCapability(normalized) {
			secPassed = false
			secMsg = fmt.Sprintf("Capability %q cannot be granted to an untrusted proposal: the verifier has no OS sandbox for it", c)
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

	combined := prop.SourceCode + "\n" + prop.Tests
	l := lexer.New(combined)
	p := parser.New(l)
	prog := p.ParseProgram()
	if errs := p.Errors(); len(errs) > 0 {
		return false, fmt.Sprintf("Test suite syntax error: %s", strings.Join(errs, "; "))
	}

	checker := typecheck.NewChecker()
	for _, c := range prop.Capabilities {
		checker.EnableCapability(c)
	}
	if !checker.CheckProgram(prog) {
		var msgs []string
		for _, d := range checker.Diagnostics {
			msgs = append(msgs, d.Message)
		}
		return false, fmt.Sprintf("Test suite does not type-check: %s", strings.Join(msgs, "; "))
	}

	env := object.NewEnvironment()
	for name, builtin := range evaluator.Builtins {
		env.Set(name, builtin)
	}

	// One cancellation scope bounds this proposal's run. Both engines poll it,
	// so a runaway loop stops between iterations instead of holding the
	// verifier until a human notices.
	scope := concurrency.NewTaskScope(nil)
	env.SetScope(scope)
	budget := object.NewExecutionBudget(verificationStepLimit, verificationMemoryLimit)
	env.SetBudget(budget)
	var timedOut atomic.Bool
	timer := time.AfterFunc(verificationTimeout, func() {
		timedOut.Store(true)
		scope.Cancel()
	})
	defer timer.Stop()

	liveHeapLimit := verificationLiveHeapLimit
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	var heapExceeded atomic.Bool
	stopHeapWatch := watchLiveHeap(baseline.HeapAlloc, liveHeapLimit, verificationHeapPoll, scope, &heapExceeded)
	defer stopHeapWatch()

	// Count assertions that actually ran. Counting `assert(` tokens only
	// answers whether one was written; an uncalled helper function contains
	// the token but never evaluates it, and that must not certify anything.
	var executed int64
	if original, ok := evaluator.GetBuiltin("assert"); ok {
		env.Set("assert", &object.Builtin{Fn: func(args ...object.Object) object.Object {
			atomic.AddInt64(&executed, 1)
			return original.Fn(args...)
		}})
	}

	// The gate lives on this evaluation's environment. Mutating the
	// process-wide checker would let two proposals being verified at the same
	// time run under whichever grant was installed last.
	env.SetCapabilityGate(capability.GrantChecker(sandboxGranted(prop.Capabilities)))

	result := evaluator.Eval(prog, env)
	if result != nil && result.Type() == object.ERROR_OBJ {
		if timedOut.Load() {
			return false, fmt.Sprintf("Test suite exceeded the %s verification timeout", verificationTimeout)
		}
		return false, fmt.Sprintf("Test suite failed: %s", result.Inspect())
	}

	if heapExceeded.Load() || heapGrowthExceeded(baseline.HeapAlloc, liveHeapLimit) {
		return false, fmt.Sprintf("Test suite exceeded the %d-byte live-heap budget", liveHeapLimit)
	}

	if atomic.LoadInt64(&executed) == 0 {
		return false, "Test suite contains assert(...) calls but none executed"
	}

	// Stage 3 lowered the candidate to MIR; the tests must also pass on the
	// canonical bytecode/VM path. The evaluator agreeing with itself proves
	// nothing about the backend that ships.
	bytecode, err := pkgcompiler.CompileViaMir(prog)
	if err != nil {
		return false, fmt.Sprintf("canonical MIR backend rejected the test program: %v", err)
	}
	machine := vm.New(bytecode)
	machine.SetCancellationScope(scope)
	machine.SetExecutionBudget(budget)
	if err := machine.Run(); err != nil {
		if timedOut.Load() {
			return false, fmt.Sprintf("Test suite exceeded the %s verification timeout on the canonical VM", verificationTimeout)
		}
		return false, fmt.Sprintf("canonical VM disagrees with the evaluator on the test suite: %v", err)
	}

	if heapExceeded.Load() || heapGrowthExceeded(baseline.HeapAlloc, liveHeapLimit) {
		return false, fmt.Sprintf("Test suite exceeded the %d-byte live-heap budget", liveHeapLimit)
	}

	return true, fmt.Sprintf("Executed %d assertion(s) successfully on the evaluator and the canonical MIR/VM path", executed)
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

// verificationCapability reports whether an untrusted proposal may run with this
// capability. The list is deliberately short: the verifier executes in-process,
// so it may only grant what the process boundary itself bounds. Filesystem,
// Process, Network, Database, Device, Camera, Location, Clipboard, Environment
// and UI all cross that boundary and are refused at stage 5.
func verificationCapability(name string) bool {
	switch name {
	case capability.Core, capability.Stdout, capability.Stderr,
		capability.Clock, capability.Random, capability.Crypto, capability.Async:
		return true
	default:
		return false
	}
}

// sandboxGranted filters a proposal's requested capabilities down to the ones
// the verifier may actually grant. Stage 4 still runs even when the proposal
// asks for more: the test body is then executed with the safe subset, so a test
// that needs a refused capability fails honestly instead of inheriting it.
func sandboxGranted(requested []string) []string {
	out := make([]string, 0, len(requested))
	for _, name := range capability.NormalizeList(requested) {
		if verificationCapability(name) {
			out = append(out, name)
		}
	}
	return out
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
