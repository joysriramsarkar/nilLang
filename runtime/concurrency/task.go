package concurrency

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/object"
)

var (
	ErrTaskCancelled = errors.New("task cancelled")
	ErrTaskTimeout   = errors.New("task timeout exceeded")
)

type TaskStatus string

const (
	StatusPending   TaskStatus = "PENDING"
	StatusRunning   TaskStatus = "RUNNING"
	StatusFulfilled TaskStatus = "FULFILLED"
	StatusFaulted   TaskStatus = "FAULTED"
	StatusCancelled TaskStatus = "CANCELLED"
)

// Task represents a managed concurrent unit of execution in a structured tree
type Task struct {
	ID       string
	ctx      context.Context
	cancel   context.CancelFunc
	parent   *Task
	children []*Task
	mu       sync.Mutex
	status   TaskStatus
	future   *object.Future
}

// NewTaskScope creates a root or child task scope
func NewTaskScope(parent *Task) *Task {
	var ctx context.Context
	var cancel context.CancelFunc

	if parent != nil {
		ctx, cancel = context.WithCancel(parent.ctx)
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}

	t := &Task{
		ctx:      ctx,
		cancel:   cancel,
		parent:   parent,
		children: []*Task{},
		status:   StatusPending,
		future:   object.NewFuture(),
	}

	if parent != nil {
		parent.mu.Lock()
		parent.children = append(parent.children, t)
		parent.mu.Unlock()
	}

	return t
}

// Context returns the cancellation context this task and its descendants share.
func (t *Task) Context() context.Context { return t.ctx }

// Err reports why the context ended, or nil while it is still live. Evaluators
// that cannot be interrupted asynchronously poll it between units of work.
func (t *Task) Err() error { return t.ctx.Err() }

// Spawn executes a computation in a goroutine managed by this task scope
func (t *Task) Spawn(action func(ctx context.Context) (object.Object, error)) *Task {
	return t.SpawnWithScope(action, nil)
}

// SpawnWithScope is Spawn with a hook that runs after the child task exists but
// before its goroutine can execute.
//
// The evaluator uses it to bind the child to the environment its body will run
// in. Without that binding a nested `task` looked up the enclosing environment's
// scope and became a sibling of its parent, so a fault in the inner task
// cancelled the outer one and the parent reported TaskCancelled instead of the
// child's cause.
func (t *Task) SpawnWithScope(action func(ctx context.Context) (object.Object, error), bind func(*Task)) *Task {
	child := NewTaskScope(t)
	child.mu.Lock()
	child.status = StatusRunning
	child.mu.Unlock()

	if bind != nil {
		bind(child)
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				child.Fail(fmt.Errorf("task panicked: %v", r))
			}
		}()

		// Check if already cancelled
		select {
		case <-child.ctx.Done():
			child.Cancel()
			return
		default:
		}

		result, err := action(child.ctx)
		if err != nil {
			// An action that reports cancellation, or that finished after
			// its scope was cancelled, is cancelled rather than faulted:
			// the distinction is whether the work failed or the tree did.
			if errors.Is(err, ErrTaskCancelled) || child.ctx.Err() != nil {
				child.Cancel()
			} else {
				child.Fail(err)
			}
			return
		}

		// The scope does not exit while a task it created is still running.
		// This is the join half of structured concurrency: a parent that
		// returns without awaiting a child still observes that child's
		// completion, and a fault in an unawaited child fails the parent.
		if joinErr := child.JoinChildren(); joinErr != nil {
			if errors.Is(joinErr, ErrTaskCancelled) || child.ctx.Err() != nil {
				child.Cancel()
			} else {
				child.Fail(joinErr)
			}
			return
		}

		if child.ctx.Err() != nil {
			child.Cancel()
			return
		}

		// Idempotent: a concurrent Cancel (e.g. a sibling fault) may already
		// have settled this task, and the status must not disagree with the
		// future it already completed.
		child.Fulfill(result)
	}()

	return child
}

// Fulfill marks the task successful and completes its future.
//
// It is idempotent: a task that was already cancelled or faulted keeps that
// terminal state. The VM uses it so every scope it creates has a settled
// future, which is what makes a parent's JoinChildren able to wait on it.
func (t *Task) Fulfill(value object.Object) {
	t.mu.Lock()
	if t.status == StatusFulfilled || t.status == StatusFaulted || t.status == StatusCancelled {
		t.mu.Unlock()
		return
	}
	t.status = StatusFulfilled
	t.mu.Unlock()

	t.future.Complete(value, nil)
}

// JoinChildren waits for every child task created by t to reach a terminal
// state, and returns the first fault it finds.
//
// A cancelled child is recorded as a fallback rather than as the primary error:
// when a sibling fault cancels the rest of the tree, the cancellation is a
// consequence, and the cause is the fault.
func (t *Task) JoinChildren() error {
	t.mu.Lock()
	children := append([]*Task(nil), t.children...)
	t.mu.Unlock()

	var firstFault error
	var cancellation error
	for _, child := range children {
		_, err := child.future.Await()
		if err == nil {
			continue
		}
		if errors.Is(err, ErrTaskCancelled) {
			if cancellation == nil {
				cancellation = err
			}
			continue
		}
		if firstFault == nil {
			firstFault = err
		}
	}
	if firstFault != nil {
		return firstFault
	}
	return cancellation
}

// Cancel cancels this task and cascades the cancellation to all descendants.
//
// CollectFutures returns the futures of this scope and all descendants.
//
// The VM's root set includes them so an in-flight task's future — and through
// it, a completed result not yet awaited — survives collection (MEMORY_MODEL.md
// §2.1 item 4). Children are snapshotted under lock and walked without holding
// it, the same discipline as Cancel: a collection must never deadlock against
// a task completing concurrently.
func (t *Task) CollectFutures() []*object.Future {
	t.mu.Lock()
	out := []*object.Future{t.future}
	children := append([]*Task(nil), t.children...)
	t.mu.Unlock()

	for _, child := range children {
		out = append(out, child.CollectFutures()...)
	}
	return out
}

// Cancellation flows strictly downward: a parent cancels its children, never
// the reverse. An earlier version propagated a child's Cancel to its parent,
// which re-cancelled the child, which re-cancelled the parent — unbounded
// mutual recursion that exhausted the goroutine stack and crashed the host.
// A faulted child cancels its siblings through Fail, not through Cancel.
func (t *Task) Cancel() {
	t.mu.Lock()
	switch t.status {
	case StatusFulfilled, StatusFaulted, StatusCancelled:
		t.mu.Unlock()
		return
	}
	t.status = StatusCancelled
	children := append([]*Task(nil), t.children...)
	t.mu.Unlock()

	t.cancel()

	for _, child := range children {
		child.Cancel()
	}

	t.future.Complete(nil, ErrTaskCancelled)
}

// Fail marks the task faulted, cancels its own subtree and its siblings, and
// completes the future with err.
//
// This is the sibling-cancel-on-fault half of the structured-concurrency
// contract (CONCURRENCY.md §3.1): a fault in one branch must not leave the
// others running. Unlike Cancel it does not mark the parent itself — the
// parent observes the failure through its children's terminal states.
func (t *Task) Fail(err error) {
	if err == nil {
		err = fmt.Errorf("task failed")
	}
	t.mu.Lock()
	switch t.status {
	case StatusFaulted, StatusCancelled, StatusFulfilled:
		t.mu.Unlock()
		return
	}
	t.status = StatusFaulted
	children := append([]*Task(nil), t.children...)
	parent := t.parent
	t.mu.Unlock()

	t.cancel()

	for _, child := range children {
		child.Cancel()
	}
	if parent != nil {
		parent.cancelSiblings(t)
	}

	t.future.Complete(nil, err)
}

// cancelSiblings cancels every child except the faulted one, without marking
// the scope itself. It is what keeps one branch's failure from leaving the
// other branches running while leaving the parent's own state to its owner.
func (t *Task) cancelSiblings(except *Task) {
	t.mu.Lock()
	siblings := append([]*Task(nil), t.children...)
	t.mu.Unlock()
	for _, sibling := range siblings {
		if sibling != except {
			sibling.Cancel()
		}
	}
}

// Done exposes the task's cancellation signal for hosts that manage their
// own goroutine, such as the VM's OpTask, instead of using Spawn.
func (t *Task) Done() <-chan struct{} {
	return t.ctx.Done()
}

// Await waits for this task to resolve, return its result, or propagate error
func (t *Task) Await() (object.Object, error) {
	return t.future.Await()
}

// Status returns the current lifecycle status
func (t *Task) Status() TaskStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

// WithTimeout runs a task with a deadline; cancels if deadline expires
//
// On expiry the enclosing scope is cancelled, not just the child: a timeout
// that left the parent running would let siblings outlive the deadline that
// was supposed to bound them. The caller observes ErrTaskTimeout; work that
// was already cancelled for another reason keeps its own error.
func WithTimeout(parent *Task, timeout time.Duration, action func(ctx context.Context) (object.Object, error)) (object.Object, error) {
	scope := NewTaskScope(parent)
	var fired atomic.Bool
	timer := time.AfterFunc(timeout, func() {
		fired.Store(true)
		if parent != nil {
			parent.Cancel()
		} else {
			scope.Cancel()
		}
	})
	defer timer.Stop()

	child := scope.Spawn(action)
	val, err := child.Await()
	if errors.Is(err, ErrTaskCancelled) && fired.Load() {
		return nil, ErrTaskTimeout
	}
	return val, err
}
