# WebAssembly Host ABI

**Status:** experimental, version 3.

NilLang compiles MIR directly to a standard WebAssembly module. The module
contains the program's control flow, functions, globals and string data; the
dynamic value operations call a small host runtime (`compiler/wasm/nil_runtime.js`).
This document is the contract between the two halves. A different host — Node,
a browser, a test harness — can implement the table below and run the same
module.

## 1. One tagged word

Every Nilang value crosses the boundary as one `i64` tagged word, the same
representation `runtime/core/include/nil.h` calls `NilValue`:

| tag (low 3 bits) | value | payload |
|---|---|---|
| `0` | nil | none |
| `1` | false | none |
| `2` | true | none |
| `3` | integer | the integer, when its low three bits are clear |
| `4` | pointer | byte offset of an object in linear memory |

An integer whose low three bits are not clear is boxed: the word is a pointer
to an integer box. This is `nil_int_new`'s rule in the C runtime, kept rather
than re-invented so the two runtimes agree about what an inline integer is.
Floats are always boxed.

### The collected heap

Objects live in the module's linear memory, in the same layout family as the
C runtime's (a 16-byte header — kind, length, total size, flags — then the
payload; kind numbers mirror `NIL_OBJ_*`, plus two internal buffer kinds the
growable array/map indirection needs). Growable structures point at buffer
objects, so growing one never moves the object a program holds.

Memory regions, set up by an initial header block the emitter writes after
the string data (its address is the exported `__nil_hdr` global): the header
itself (bump pointer, free-list head, frame bump, stack top, region bases),
the user globals' mirrors as exported WASM globals, a fixed call-frame
region, then the heap, which grows memory on demand.

Locals live in call-frame slots in that frame region, linked through the
header's stack chain — which is what makes precise collection possible.
The host collects at safe points the module calls at block boundaries
(`nil_gc_point`, where the operand stack is empty and every live word is in
a frame slot, an exported global, the literal cache, or reachable from
those through the heap graph): mark from those roots, sweep the bump range
onto a free list the allocator reuses first-fit. A long-running program's
memory is bounded by its live data, not its allocation history — pinned by
`TestWasmHeapCollectsGarbage`. Replacing the previous host-side arena is an
ABI break: this is version 3, and hosts refuse earlier modules by version.

## 2. Exports

| export | signature | meaning |
|---|---|---|
| `memory` | linear memory | string data, allocator header, call frames and the heap |
| `main` | `() -> i64` | program entry; the value is a tagged word |
| `__nil_invoke` | `(i32, i64, i64) -> i64` | closure dispatcher: function id, closure handle, argument array |
| `__nil_abi` | `() -> i32` | host ABI version, currently `3` |
| `__nil_hdr` | `i32` global | byte address of the allocator/frame header |
| `__nil_depth` | `i64` global | call-depth counter (a GC root) |
| `__nil_g<i>` | `i64` global per top-level binding | GC roots, read by the collector |

A host must call `__nil_abi` and refuse a module whose version it does not
implement. `nil_runtime.js` does this in `attach`.

## 3. Imports

All imports are in module `env`, in this order. The order is not semantic, but
the emitters and the runtime share it through one table
(`compiler/wasm/layout.go`), so the WAT text and binary cannot disagree.

| name | signature | meaning |
|---|---|---|
| `puts` | `(i32) -> ()` | pre-ABI stdout, kept for older modules; new code does not call it |
| `nil_int` | `(i64) -> i64` | encode an integer |
| `nil_float` | `(f64) -> i64` | box a float |
| `nil_string` | `(i32, i32) -> i64` | string literal from `(offset, length)` |
| `nil_add` … `nil_mod` | `(i64, i64) -> i64` | arithmetic, with string concatenation for `+` |
| `nil_neg` | `(i64) -> i64` | unary minus |
| `nil_not` | `(i64) -> i64` | truthiness negation |
| `nil_and`, `nil_or` | `(i64, i64) -> i64` | logical operators |
| `nil_eq` … `nil_ge` | `(i64, i64) -> i64` | comparisons |
| `nil_truthy` | `(i64) -> i64` | raw `0`/`1`, for branches |
| `nil_index_get` | `(i64, i64) -> i64` | `a[i]` and `a.field` |
| `nil_index_set` | `(i64, i64, i64) -> i64` | `a[i] = v`, returns `v` |
| `nil_array_new` | `(i32) -> i64` | empty array (capacity hint) |
| `nil_array_push` | `(i64, i64) -> i64` | append, returns the array |
| `nil_array_at` | `(i64, i32) -> i64` | positional read, for the dispatcher |
| `nil_map_new` | `(i32) -> i64` | empty map (capacity hint) |
| `nil_map_set` | `(i64, i64, i64) -> i64` | insert or update |
| `nil_builtin` | `(i32, i32, i64) -> i64` | builtin name and argument array |
| `nil_cell_new` | `(i64) -> i64` | a shared cell |
| `nil_cell_get`, `nil_cell_set` | `(i64) -> i64`, `(i64, i64) -> i64` | read/write a cell |
| `nil_closure_new` | `(i32, i64) -> i64` | closure over a function id and capture cells |
| `nil_function` | `(i32) -> i64` | function value with no captures |
| `nil_closure_get/set/cell` | `(i64, i32[, i64]) -> i64` | captured cell access |
| `nil_call` | `(i64, i64) -> i64` | call a closure with an argument array |
| `nil_none` | `() -> i64` | the absent Optional |
| `nil_task_new` | `(i64) -> i64` | evaluate a task closure eagerly; the settled value in a future (ABI v2) |
| `nil_await` | `(i64) -> i64` | read a future's settled value |
| `nil_panic` | `(i32, i32) -> ()` | abort with a message |
| `nil_gc_point` | `() -> ()` | collection safe point at block boundaries (ABI v3) |

`nil_builtin` dispatches by name so adding a builtin does not change the import
list. The emitter refuses an unknown builtin at compile time; the runtime never
receives a name it cannot answer.

## 4. Builtins

The host implements the pure builtins the language documents for both Go
engines: `len`, `first`, `last`, `rest`, `push`, `append`, `reverse`, `sort`,
`keys`, `values`, `hasKey`, `indexOf`, `set`, `get`, `substr`, `str`, `int`,
`type`, `lower`, `upper`, `trim`, `split`, `join`, `contains`, `hasPrefix`,
`hasSuffix`, `replace`, `assert`, `isNull`, `isSome`, `isNone`, `isOk`, `isErr`,
`unwrap`, `unwrapOr`, `errValue`, `Some`, `None`, `Ok`, `Err`, `print`,
`println`, `puts`, `unreachable`, `time`, `random`, and the reactive surface
`signal`, `sget`, `sset`, `sver`, `store`, `store_get`, `store_set`,
`reactiveArray`, `ra_push`, `ra_len`, `ra_get`, `ra_set`, `batch_begin`,
`batch_end`.

`sleep` advances a virtual clock instead of blocking — a single-threaded
host cannot wait without stalling the page. Once `sleep` has been called,
`time()` reads that virtual clock (whole seconds, as in every engine), so a
program measuring elapsed time observes the slept duration
deterministically. For real asynchronous waiting, host code uses the timer
bridge (`NilRuntime.delay`) outside the module.

## 5. Control flow

The emitter lowers a function's MIR graph to a dispatch loop: one `loop` whose
body is a `block` containing one `if` per basic block. The program counter is a
local; a jump writes it and branches back to the loop. A branch writes one of
two block indices. This is total for reducible and irreducible graphs, and it
replaced a region emitter that had to answer some break/continue edges with
`unreachable`.

## 6. Closures

A function literal is a host closure object carrying a dispatcher id and a list
of capture cells. Calling one goes through `nil_call`, which re-enters the
module's `__nil_invoke`; the dispatcher reads the arguments with
`nil_array_at` and calls the function. Captured variables are shared cells, so
the enclosing frame and every closure see one value — the same rule the AOT
backend implements with `nil_cell_*`.

## 7. Errors

A runtime type error, division by zero, index out of bounds, or `unreachable`
throws in the host, which traps the module. The conformance suite skips the
corpus's expected-error programs because the three engines have three error
delivery models; the error-model suite covers those separately. A WASM caller
sees the trap.

## 8. Verification

`tests/conformance/wasm_test.go` instantiates every non-error program in the
shared corpus under Node and compares the inspected value with the same
expectation the interpreter and VM use: **291 of 291** at the time of writing.
`compiler/wasm/execute_test.go` adds targeted cases for closures, collections,
Optionals, Results, enums and reactivity. Both skip when Node is absent, so a
machine without a WASM host still builds the project.

## 9. Known limits

- `task` bodies evaluate eagerly at creation and carry their settled value in a future (ABI v2); `cancel(f)` marks the future and a later `await` reports `task cancelled`. See `CONCURRENCY.md` for the scheduling and fault-timing differences from the Go engines.
- Component declarations lower to the evaluator's hash shape (state snapshot, render/build and event closures sharing state cells), including generated `emit`/`dispatch` helper closures capturing the component hash — `dispatch(name, payload)` in compiled engines (the evaluator also accepts the one-argument form). The direct AST compiler path does not build those helpers yet; the MIR pipeline does.
- FFI crossings are not part of the WASM ABI; a WASM module cannot call C.
- The heap is collected at block-boundary safe points (§1), so allocation
  inside one long-running block grows memory until the next safe point.
  The frame region is sized from the program's largest frame times the
  depth cap (4 MiB floor, 64 MiB ceiling), and every frame allocation is
  bounds-checked against it (`frame stack overflow`).
- `sleep` is virtual (see §4): it advances the host clock rather than
  blocking the thread, and `time()` follows it once called.
- Call depth is capped at 1024 frames, as in every other engine: each
  emitted function increments a module counter on entry and decrements it
  on return, and crossing the limit panics with
  `call frame depth exceeded` instead of exhausting the host stack.
- Hash keys are `Int`/`Bool`/`String` only, as in the canonical engines:
  construction and indexing refuse other kinds by name, while `get` and
  `hasKey` answer absent. Store keys must be strings.
