# NilLang Concurrency Model Specification
**Version:** 1.0.0-draft  
**Status:** Authoritative Normative Specification  
**Conformance Level:** Nilang 0.1 Core Freeze

---

## 1. Overview & Execution Model

NilLang concurrency is built upon lightweight asynchronous tasks and structured concurrency scopes. It eliminates manual thread management and data race hazards by ensuring deterministic lifecycle ownership.

### Core Constructs:
- `task { ... }`: Spawns an asynchronous concurrent computation returning a `Future<T>`.
  The body is type-checked like any other block, so an undefined name or a
  statically non-callable call is a compile-time error. Faults that only exist at
  run time (`1 / 0`, a call through an `Any` value) still reach the scheduler and
  surface to `await` as `TaskFaulted`.
- `await future`: Suspends the current execution frame until `future` resolves, yields its value, or propagates its failure.

### Compiled engines evaluate tasks eagerly

The AOT/LLVM and WASM engines have no worker threads to hand a body to (in
WASM's case the host is single-threaded by construction), and a panic inside
a C worker thread would take the whole process with it where the canonical
engines fault only the future. Compiled engines therefore evaluate the task
body at creation and carry the settled value in the future; `await` reads
that value, any number of times.

Two observable consequences, stated rather than hidden:

- **Scheduling:** the body runs to completion before the creating code
  continues. A program must not depend on interleaving — which concurrent
  tasks never promised either — and rendezvous patterns (a task blocked
  receiving while the creator sends) belong to the Go engines; the compiled
  engines have no channels.
- **Fault timing:** a faulting body stops the compiled program at creation
  instead of faulting the future at `await`. Fault isolation as described
  in §3.1 is a Go-engine guarantee.
- **Cancellation:** `cancel(f)` marks the future; a later `await` reports
  `TaskCancelled` (`task cancelled`) instead of the settled value. The body
  has already run to completion by then in compiled engines, so its side
  effects stand — cancellation there is deterministic (the mark always
  wins), where the Go engines race it against completion.

Value semantics for tasks that complete normally — captures, nested tasks,
repeated `await` — are identical across engines and pinned by corpus cases.

---

## 2. Task Lifecycle & Terminal States

A task progresses through well-defined lifecycle states:

```text
               ┌──────────┐
               │ Pending  │
               └────┬─────┘
                    │ schedule
                    ▼
               ┌──────────┐
               │ Running  │
               └────┬─────┘
         ┌──────────┼──────────┐
  resolve│     error│    cancel│
         ▼          ▼          ▼
   ┌───────────┐┌─────────┐┌───────────┐
   │ Fulfilled ││ Faulted ││ Cancelled │
   └───────────┘└─────────┘└───────────┘
```

1. **Fulfilled**: Computation completed successfully; value is available for `await`.
2. **Faulted**: Computation encountered an unhandled error or panic; error propagates to `await`.
3. **Cancelled**: Computation aborted before or during execution via cooperative cancellation.

**Single-Resolution Invariant**: A task's terminal state is immutable and observed by `await` exactly once. Observing it more than once yields the same terminal state; it never consumes the completion.

**Cause preservation**: a faulted task carries the error that faulted it, and
`await` reports it. This holds for a task whose body fails directly and for a
task that fails because a child task failed: the child's error reaches the
parent rather than being flattened to a generic cancellation.

---

## 3. Structured Concurrency Scope

Tasks must not outlive the scope that created them. All concurrent tasks belong to a hierarchical parent scope; a scope that finishes its own body waits for every child it spawned before it settles (§3.1.3):

```text
Parent Task Scope
├── Child Task 1 (fetching profile)
├── Child Task 2 (fetching orders)
└── Child Task 3 (fetching preferences)
```

### 3.1 Cancellation Trees & Cascading
1. If a **parent task is cancelled**, all unfinished child tasks are automatically signalled for cancellation.
2. If any **child task fails with an unhandled exception**, sibling child tasks are cancelled, and the parent task fails with the aggregated failure.
3. A scope does not exit until all child tasks have reached a terminal state (`Fulfilled`, `Faulted`, or `Cancelled`).
4. `cancel(future)` asks the task behind a future to stop and returns `Void`. It
   follows the same cascade as a timeout: the task's subtree is cancelled, and an
   `await` on the future observes `TaskCancelled` rather than a fault.

### 3.2 Timeouts
```nil
let result = withTimeout(5000, fn() {
    return await api.fetchData();
});
```
If the deadline expires before completion, the enclosed task tree is cleanly cancelled with `TaskCancelledError`.

---

## 4. Scheduler Isolation & Panic Safety

1. **Fault Isolation**: A panic or runtime exception occurring inside a task does not crash the host process, and does not reach tasks belonging to another evaluation. It **does** cancel sibling tasks in the same evaluation — that is §3.1.2, and the two clauses are about different boundaries.
2. The runtime scheduler intercepts the exception, wraps it in a typed `TaskFaultError`, and transitions the task to the `Faulted` state.

### 4.1 What "isolation" means, precisely

Earlier drafts of this section said a fault "does not crash … sibling tasks",
while §3.1.2 says a child that faults cancels its siblings. Both are true and
they contradict each other in wording, which made the clause untestable: an
implementation that cancels siblings passed §3.1.2 and failed §4.1, depending on
whether the sibling had already finished.

The boundary is **the cancellation tree, not the task**:

| Beyond the boundary | Inside it |
|---|---|
| Another evaluation's tasks are unaffected | Siblings are cancelled (§3.1.2) |
| The host process survives | The fault surfaces to `await` as `TaskFaulted` |
| The fault's cause is preserved | The cause is preserved at the faulting task |

So "isolation" means the damage stops at the tree's edge. Conformance is
`tests/concurrency_spec_test.go`, which asserts each clause separately and
records the unimplemented ones rather than leaving them to be discovered.

### 4.2 Known gaps

- **Cancellation is cooperative.** A task body that never reaches a yield point
  keeps running after its future reports `TaskCancelled`. The VM checks its
  scope every 256 instructions; the evaluator has no interrupt point inside a
  tight loop. Child join, explicit cancellation, the cascade and cause
  preservation are implemented.