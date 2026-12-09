package object

import "sync/atomic"

// ExecutionBudget is a shared step and allocation budget for one evaluation.
//
// A nil budget means unlimited, which is the historical behaviour. The verifier
// and any embedder running untrusted code can install one on the environment;
// enclosed environments and task bodies inherit the same pointer, so the budget
// is per evaluation rather than per frame or per goroutine.
//
// Step counting is exact: the evaluator charges one step per AST node and the VM
// one per instruction. The memory figure is an accounted lower bound for the
// allocations the engines can see (literals, concatenation), not a measurement
// of Go's heap: a builtin that allocates internally without reporting is outside
// the count. The purpose is to stop a runaway program deterministically, not to
// replace the host allocator.
type ExecutionBudget struct {
	stepLimit uint64
	steps     atomic.Uint64

	memoryLimit uint64
	memoryUsed  atomic.Uint64
}

// NewExecutionBudget builds a budget. A zero limit means "no limit" for that
// dimension, so a caller can bound CPU without bounding memory, or the reverse.
func NewExecutionBudget(stepLimit, memoryLimit uint64) *ExecutionBudget {
	return &ExecutionBudget{stepLimit: stepLimit, memoryLimit: memoryLimit}
}

// Step charges one unit and reports whether the step limit is now exceeded.
func (b *ExecutionBudget) Step() bool {
	if b == nil || b.stepLimit == 0 {
		return false
	}
	return b.steps.Add(1) > b.stepLimit
}

// AccountMemory charges bytes against the memory limit and reports whether it is
// now exceeded.
func (b *ExecutionBudget) AccountMemory(bytes uint64) bool {
	if b == nil || b.memoryLimit == 0 || bytes == 0 {
		return false
	}
	return b.memoryUsed.Add(bytes) > b.memoryLimit
}

// ReleaseMemory returns bytes to the budget. Only engines that know a value was
// discarded should call it; the accounting is deliberately approximate.
func (b *ExecutionBudget) ReleaseMemory(bytes uint64) {
	if b == nil || b.memoryLimit == 0 || bytes == 0 {
		return
	}
	b.memoryUsed.Add(^bytes + 1)
}

// Steps reports how many steps have been charged.
func (b *ExecutionBudget) Steps() uint64 {
	if b == nil {
		return 0
	}
	return b.steps.Load()
}

// StepLimit reports the configured step limit, or zero for unlimited.
func (b *ExecutionBudget) StepLimit() uint64 {
	if b == nil {
		return 0
	}
	return b.stepLimit
}

// MemoryUsed reports the accounted allocation bytes.
func (b *ExecutionBudget) MemoryUsed() uint64 {
	if b == nil {
		return 0
	}
	return b.memoryUsed.Load()
}

// MemoryLimit reports the configured memory limit, or zero for unlimited.
func (b *ExecutionBudget) MemoryLimit() uint64 {
	if b == nil {
		return 0
	}
	return b.memoryLimit
}
