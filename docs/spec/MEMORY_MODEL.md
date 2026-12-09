# NilLang Memory Model Specification
**Version:** 1.0.0-draft  
**Status:** Draft Normative Specification
**Conformance Level:** Nilang 0.1 GC design contract

---

## 0. Implementation Boundary

The repository contains a tracing mark-and-sweep collector with cycle tests
(`runtime/gc`). The stack VM can be attached to it with `VM.EnableGC`: heap
allocations (arrays, hashes, closures and cells, futures, tasks) are then
registered, and `GCRoots` rebuilds the root set from the live operand stack,
globals and active frames. No shipped CLI execution path attaches the collector
by default, and the tree-walking evaluator does not route its allocations
through it.

The collector reclaims bookkeeping entries only. It does not free memory that
Go's allocator owns; that remains Go's GC's job. Its purpose is reachability
instrumentation and heap statistics, not a standalone allocator and not a
Nilang 0.1 memory-reclamation guarantee. Integration of every VM value, closure,
task, component, and native handle into one managed heap is not yet a Nilang 0.1
guarantee. Root kinds below are the required integration checklist; a root is
conforming only when backed by a GC test.

## 1. Managed Execution & Memory Safety Guarantee

NilLang provides strict memory safety for all user-level code:
- **No Uninitialized Memory**: Every variable and struct field is guaranteed to be initialized before read access.
- **No Use-After-Free**: Object lifetimes are managed automatically; dangling pointers cannot be created in safe code.
- **No Buffer Overruns**: Array access is bounds-checked at runtime.

Reclamation in Nilang 0.1 is delegated to the host Go garbage collector. The
language does not currently promise its own heap reclamation, deterministic
destruction, or a finalizer; the `runtime/gc` collector described below is an
optional instrumentation layer. This is a deliberate 0.1 boundary, not an
implementation detail: a Nilang program that depends on its own collector
reclaiming a value is depending on something the runtime does not provide.

---

## 2. Tracing Garbage Collection Architecture (instrumentation)

The optional `runtime/gc` collector performs exact tracing over the object graph
it is given (arrays, hashes, closures, strings, components, and tasks) so the VM
can report reachability and heap statistics. It does not own the allocator and
does not free Go heap memory; see §0.

### 2.1 Root Set
The garbage collector identifies live objects by traversing all references originating from the root set:
1. **VM Stacks**: All active values in the operand stack (`vm.stack[0:vm.sp]`).
2. **Call Frame Closures**: The active closure contexts and local variables in each frame (`vm.frames[0:vm.framesIndex]`).
3. **Global Symbol Registry**: All allocated entries in the global symbol array (`vm.globals`).
4. **Task & Concurrency Scheduler**: Active asynchronous tasks, pending futures, and queued microtasks.
5. **Component Trees**: Active reactive UI component state nodes in the Alap runtime.
6. **Native Handle Registry**: External host references explicitly anchored across the FFI boundary.

### 2.2 Heap Objects
Objects allocated on the managed heap:
- `Array`: Contiguous, dynamically resizable slice of object references.
- `Hash`: Hash map with open-addressing or chained buckets.
- `Closure`: Function bytecode pointer paired with an array of captured environment cells.
- `String`: Immutable UTF-8 byte buffer.

---

## 3. Native Interoperability & FFI Handle Retention

The future native-handle boundary must obey these rules when Nilang objects
cross into host code (Go runtime, C bridge, or Rust FFI):
1. **Explicit Retention (`RetainHandle`)**: Prevents the GC from reclaiming the target object while held by external foreign code.
2. **Explicit Release (`ReleaseHandle`)**: Unregisters the foreign root, making the object eligible for future garbage collection cycles.
3. Unmanaged pointer manipulation is strictly sequestered inside `unsafe` blocks.