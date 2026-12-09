package sandbox

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/capability"
	"github.com/joysriramsarkar/nilLang/compiler/evaluator"
	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/compiler/object"
	"github.com/joysriramsarkar/nilLang/compiler/vm"
	pkgcompiler "github.com/joysriramsarkar/nilLang/pkg/compiler"
	"github.com/joysriramsarkar/nilLang/runtime/concurrency"
)

func init() {
	if os.Getenv(childEnv) != "1" {
		return
	}
	verdict := childMain()
	if err := writeVerdict(os.Stdout, verdict); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func writeVerdict(out *os.File, response Response) error {
	encoded, err := json.Marshal(response)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	_, err = out.Write(encoded)
	return err
}

func childMain() Response {
	// stdout is the verdict channel. Everything the proposal prints goes to
	// stderr, so a program cannot forge or corrupt the parent's JSON by writing
	// to stdout.
	verdictOut := os.Stdout
	os.Stdout = os.Stderr
	defer func() { os.Stdout = verdictOut }()

	payload, err := io.ReadAll(io.LimitReader(os.Stdin, MaxRequestBytes+1))
	if err != nil {
		return Response{Message: "sandbox: read request: " + err.Error()}
	}
	if len(payload) > MaxRequestBytes {
		return Response{Message: fmt.Sprintf("sandbox: request exceeds %d bytes", MaxRequestBytes)}
	}
	var req Request
	if err := json.Unmarshal(payload, &req); err != nil {
		return Response{Message: "sandbox: decode request: " + err.Error()}
	}
	if err := applyChildLimits(req); err != nil {
		return Response{Message: "sandbox: apply resource limits: " + err.Error()}
	}
	return execute(req)
}

// execute is the stage-4 runner. It is deliberately the only place the child
// touches the proposal, and every limit is installed before the first Eval.
func execute(req Request) (response Response) {
	defer func() {
		if recovered := recover(); recovered != nil {
			response = Response{
				Panicked: true,
				Message:  fmt.Sprintf("Test suite panicked: %v", recovered),
			}
		}
	}()

	if strings.TrimSpace(req.Tests) == "" {
		return Response{Message: "No executable test suite: a proposal without tests cannot be Verified"}
	}

	combined := req.SourceCode + "\n" + req.Tests
	granted := capability.VerificationGranted(req.Capabilities)
	checked := frontend.Check(combined, frontend.Options{
		Filename:     "novelty-proposal.nil",
		Capabilities: granted,
	})
	if len(checked.ParseErrors) > 0 {
		return Response{Message: "Test suite syntax error: " + strings.Join(checked.ParseErrors, "; ")}
	}
	if !checked.OK {
		messages := make([]string, 0, len(checked.Diagnostics))
		for _, diagnostic := range checked.Diagnostics {
			messages = append(messages, diagnostic.Message)
		}
		return Response{Message: "Test suite does not type-check: " + strings.Join(messages, "; ")}
	}
	program := checked.Lowered

	env := object.NewEnvironment()
	for name, builtin := range evaluator.Builtins {
		env.Set(name, builtin)
	}

	var executed int64
	if original, ok := evaluator.GetBuiltin("assert"); ok {
		env.Set("assert", &object.Builtin{Fn: func(args ...object.Object) object.Object {
			atomic.AddInt64(&executed, 1)
			return original.Fn(args...)
		}})
	}

	scope := concurrency.NewTaskScope(nil)
	env.SetScope(scope)
	budget := object.NewExecutionBudget(req.StepLimit, req.MemoryLimit)
	env.SetBudget(budget)
	env.SetCapabilityGate(capability.GrantChecker(granted))

	timeout := time.Duration(req.TimeoutMillis) * time.Millisecond
	var timedOut atomic.Bool
	timer := time.AfterFunc(timeout, func() {
		timedOut.Store(true)
		scope.Cancel()
	})
	defer timer.Stop()

	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	var heapExceeded atomic.Bool
	stopHeapWatch := watchLiveHeap(baseline.HeapAlloc, req.LiveHeapLimit, 20*time.Millisecond,
		scope, &heapExceeded)
	defer stopHeapWatch()

	result := evaluator.Eval(program, env)
	if result != nil && result.Type() == object.ERROR_OBJ {
		switch {
		case timedOut.Load():
			return Response{TimedOut: true, Message: fmt.Sprintf("Test suite exceeded the %dms verification timeout", req.TimeoutMillis)}
		case heapExceeded.Load() || heapGrowthExceeded(baseline.HeapAlloc, req.LiveHeapLimit):
			return Response{HeapExceeded: true, Message: fmt.Sprintf("Test suite exceeded the %d-byte live-heap budget", req.LiveHeapLimit)}
		default:
			return Response{Message: "Test suite failed: " + result.Inspect()}
		}
	}
	if heapExceeded.Load() || heapGrowthExceeded(baseline.HeapAlloc, req.LiveHeapLimit) {
		return Response{HeapExceeded: true, Message: fmt.Sprintf("Test suite exceeded the %d-byte live-heap budget", req.LiveHeapLimit)}
	}
	if atomic.LoadInt64(&executed) == 0 {
		return Response{Message: "Test suite contains assert(...) calls but none executed"}
	}

	bytecode, err := pkgcompiler.CompileViaMir(program)
	if err != nil {
		return Response{Message: "canonical MIR backend rejected the test program: " + err.Error()}
	}
	machine := vm.New(bytecode)
	machine.SetCancellationScope(scope)
	machine.SetExecutionBudget(budget)
	if err := machine.Run(); err != nil {
		switch {
		case timedOut.Load():
			return Response{TimedOut: true, Message: fmt.Sprintf("Test suite exceeded the %dms verification timeout on the canonical VM", req.TimeoutMillis)}
		case heapExceeded.Load() || heapGrowthExceeded(baseline.HeapAlloc, req.LiveHeapLimit):
			return Response{HeapExceeded: true, Message: fmt.Sprintf("Test suite exceeded the %d-byte live-heap budget", req.LiveHeapLimit)}
		default:
			return Response{Message: "canonical VM disagrees with the evaluator on the test suite: " + err.Error()}
		}
	}
	if heapExceeded.Load() || heapGrowthExceeded(baseline.HeapAlloc, req.LiveHeapLimit) {
		return Response{HeapExceeded: true, Message: fmt.Sprintf("Test suite exceeded the %d-byte live-heap budget", req.LiveHeapLimit)}
	}

	return Response{
		Passed:   true,
		Executed: atomic.LoadInt64(&executed),
		Message:  "Executed assertions successfully on the evaluator and the canonical MIR/VM path",
	}
}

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
