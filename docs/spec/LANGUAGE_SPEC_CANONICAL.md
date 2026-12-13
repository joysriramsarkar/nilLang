# NilLang Canonical Language Specification

**Version:** 1.0.6-draft
**Status:** Compatibility Matrix Reference
**Purpose:** Authoritative cross-implementation compatibility reference

---

## 1. Introduction

This document is the canonical compatibility matrix for NilLang. It records which
language features each implementation in the Onuron ecosystem actually supports,
with the canonical Go implementation as the reference.

### Implementations compared

| Implementation | Location | Maturity |
|----------------|----------|----------|
| **nilLang (Go)** — canonical | `nilLang/` | Production: 4 engines (evaluator, VM, AOT/LLVM, WASM), full type checker, conformance suites under `nilLang/tests/conformance/` and `nilLang/tests/crossruntime/` |
| **Rust runtime** | `onuronOS/runtime/nillang/` | Prototype: parser + JSON bytecode + UI-oriented VM |
| **alap-framework (Go)** | `alap-framework/` | Early-alpha: separate lexer/parser/NABC VM, non-fatal type checker |

### Legend

| Symbol | Meaning |
|--------|---------|
| ✅ | Implemented and executable |
| ⚠️ | Partial, syntax-only, or a non-functional stub (see Notes) |
| ❌ | Absent / not found in that implementation |

Every value below was checked against the implementation's source. Where a cell is
⚠️ or ❌ the Notes column names the reason. See `alap-framework/RELATIONSHIP.md`
and `onuronOS/runtime/nillang/README.md` for the maturity discussion.

---

## 1a. Dialect rule and the portable subset

There is one canonical grammar, and it is the Go implementation's. Two
spellings in the wild are not it:

- The function keyword is **`fn`**. The Rust subset runtime accepts `fn` and,
  for existing packages, its legacy `func` spelling as an alias. A portable
  program writes `fn`.
- `for <name> in <expr> { ... }` and the ternary `<cond> ? <a> : <b>` are
  canonical (Go ✅ in §4). A runtime that cannot execute them must refuse them
  **by name** — a parse error that names the construct — and must not parse-and-
  ignore, stub, or approximate them. That is the rule `contracts/compatibility/matrix.json`
  records for `onuronOS/runtime`, stated here so a reader does not have to find
  it in a JSON file.

### The portable subset (Level 1)

A program may claim portability across the canonical engines when it uses only:

| Area | Constructs |
|---|---|
| Functions | `fn name(a, b) { ... }`, recursion, higher-order calls, closures |
| Bindings | `let`, assignment, compound assignment |
| Control flow | `if`/`else if`/`else`, `while` with `break`/`continue`, `for ... in` (array, string, range), ternary `?:` |
| Data | array and hash literals, indexing `a[i]`, member access and mutation `a.field`, nested mutation `a[i].field = v` |
| Hash keys | `Int`, `Bool` and `String` only. Construction and indexing refuse any other kind by name (`unusable as hash key`); the checked operations `get`/`hasKey` answer absent instead |
| Strings | `+` concatenation (including string + number), interpolation `\(expr)` |
| Operators | arithmetic, comparison, `&&`/`\|\|`/`!`, unary `-` |
| Builtins | `len`, `push`, `first`, `last`, `rest`, `str`, `print`, `println`, `puts` |

The reference program for this subset is
`tests/crossruntime/programs/cart_engine.nil` — the nilbazar cart logic as one
self-contained program (coupon percentages, the `ONURON500` ternary cap, the
free-shipping threshold). `TestCartEngineAcrossEveryEngine` runs it through the
evaluator, the VM, AOT/LLVM and WASM and compares the printed output in all
four. The value corpus (`tests/conformance/`, 291 non-error programs) is the
wider gate; the cart program is the realistic-application gate.

A subset runtime earns a construct only by running that program (or the corpus
subset it claims) with the same output. Until the Rust runtime can execute
arrays and hashes at all, it cannot run the cart program regardless of `for`
or the ternary — which is why §16 lists the value model first and the keywords
second.

Two resource rules are part of the subset, in every canonical engine:

- **Call depth is capped at 1024 frames.** The VM's `MaxFrames`, the
  evaluator's limit, the AOT emitter's guard and the WASM emitter's guard
  are the same number, and exceeding it is the `FrameOverflow` error
  (`call frame depth exceeded`), never a host stack crash. A program that
  needs deeper recursion must use a loop.
- **Store keys are strings.** `store_get`/`store_set` refuse a non-string
  key by name in every engine, as the reactive handle has always required
  in the Go engines.

---

## 2. Types

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `Int` (64-bit signed) | ✅ | ⚠️ | ✅ | |
| `Float` (64-bit IEEE) | ✅ | ⚠️ | ✅ | |
| `String` (UTF-8) | ✅ | ⚠️ | ✅ | |
| `Bool` | ✅ | ⚠️ | ✅ | |
| `Byte` | ✅ | ❌ | ❌ | alap: `ValBytes` defined but never constructed |
| `Null` | ✅ | ⚠️ | ✅ | |
| `Void` | ✅ | ❌ | ⚠️ | alap: type-level only, no void value |
| `Any` | ✅ | ❌ | ⚠️ | alap: checker fallback type |
| `?T` (Optional) | ✅ | ❌ | ⚠️ | alap: checker only, runtime unenforced |
| `Result<T,E>` | ✅ | ❌ | ❌ | alap: type kind only; no constructors |
| `A \| B` (Union) | ✅ | ❌ | ⚠️ | alap: parsed + checker, no runtime |
| `Array<T>` | ✅ | ❌ | ✅ | |
| `Map<K,V>` | ✅ | ❌ | ⚠️ | alap: object-backed; no map literal/type |
| Numeric widths (`i8`..`u64`, `f32`/`f64`) | ✅ | ❌ | ⚠️ | alap: checker only; int64/float64 at runtime |

---

## 3. Operators

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| Arithmetic `+` `-` `*` `/` `%` | ✅ | ⚠️ | ✅ | |
| Comparison `==` `!=` `<` `<=` `>` `>=` | ✅ | ⚠️ | ✅ | |
| Logical `&&` `\|\|` `!` | ✅ | ⚠️ | ✅ | |
| Bitwise `&` `\|` `^` `<<` `>>` | ✅ | ❌ | ❌ | alap: lexed but parser has no bitwise level |
| Unary `-` `!` | ✅ | ⚠️ | ✅ | alap: unary `+`/`~` not parsed |
| Range `..` `..=` | ✅ | ❌ | ❌ | alap: `..` lexed, never parsed |
| Coalesce `??` | ✅ | ❌ | ⚠️ | alap: compiles to truthy OR, so coalesces `0`/`""` |
| Safe access `?.` | ✅ | ❌ | ⚠️ | alap: parsed, codegen ignores the optional flag |
| String concatenation `+` | ✅ | ⚠️ | ✅ | |
| String interpolation `\(expr)` | ✅ | ❌ | ❌ | alap: template strings treated as plain text |
| Assignment `=` | ✅ | ⚠️ | ✅ | |
| Compound `+=` `-=` `*=` `/=` `%=` | ✅ | ❌ | ✅ | alap: bitwise compound ops are broken |

---

## 4. Control Flow

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `if` / `else if` / `else` | ✅ | ⚠️ | ✅ | |
| `while` loop | ✅ | ⚠️ | ✅ | |
| `while let` | ✅ | ❌ | ❌ | |
| `for` loop (range) | ✅ | ⚠️ | ❌ | Rust: desugared to `while`, inclusive form included; alap: no range syntax |
| `for` loop (array) | ✅ | ❌ | ✅ | Rust: no array values yet; refused by name at run time |
| `for` loop (string) | ✅ | ⚠️ | ✅ | Rust: characters by index |
| C-style `for (;;)` | ✅ | ❌ | ✅ | |
| `break` | ✅ | ⚠️ | ✅ | |
| `continue` | ✅ | ⚠️ | ✅ | |
| `match` expression | ✅ | ❌ | ⚠️ | alap: statement, literal-equality only, no exhaustiveness |
| Match guards | ✅ | ❌ | ❌ | |
| Match or-patterns `\|` | ✅ | ❌ | ❌ | |
| Match exhaustiveness | ✅ | ❌ | ❌ | |
| Ternary `?:` | ✅ | ✅ | ✅ | Rust: only the taken arm evaluates |

---

## 5. Functions

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `fn` declaration | ✅ | ✅ | ✅ | Rust accepts canonical `fn` and legacy `func` (§1a); alap keyword is `function` |
| Anonymous functions | ✅ | ❌ | ✅ | |
| Closures | ✅ | ❌ | ❌ | alap: capture set never populated |
| Recursion | ✅ | ⚠️ | ✅ | |
| Higher-order functions | ✅ | ❌ | ✅ | |
| Default parameters | ✅ | ❌ | ⚠️ | alap: parsed, ignored by codegen |
| Variadic parameters | ✅ | ❌ | ❌ | alap: `Rest` parsed, ignored |
| `return` statement | ✅ | ⚠️ | ✅ | |
| `pure fn` modifier | ✅ | ❌ | ❌ | |
| `unsafe fn` modifier | ✅ | ❌ | ❌ | |
| `requires` clause | ✅ | ❌ | ❌ | |
| Generic functions `fn f<T>` | ✅ | ❌ | ⚠️ | alap: syntactic only, ignored by checker/codegen |
| Function types `fn(A) -> B` | ✅ | ❌ | ⚠️ | alap: parsed + checked, no runtime |

---

## 6. Structs

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `struct` declaration | ✅ | ⚠️ | ⚠️ | alap: parsed; codegen emits nothing |
| Struct literal `T { field: val }` | ✅ | ⚠️ | ✅ | alap: object literal |
| Field access `.field` | ✅ | ⚠️ | ✅ | |
| Field mutation | ✅ | ❌ | ✅ | |
| Nested structs | ✅ | ⚠️ | ✅ | |
| Struct methods | ✅ | ❌ | ❌ | alap: members ignored by codegen |
| Static methods `T::new()` | ✅ | ❌ | ❌ | |

---

## 7. Enums

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `enum` declaration | ✅ | ❌ | ⚠️ | alap: parsed; codegen emits nothing |
| Unit variants | ✅ | ❌ | ❌ | alap: members not registered as globals |
| Payload variants `A(T)` | ✅ | ❌ | ❌ | |
| Enum pattern matching | ✅ | ❌ | ❌ | |

---

## 8. Traits

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `trait` declaration | ✅ | ❌ | ❌ | alap: no `trait` keyword (has `interface`) |
| `impl Trait for Type` | ✅ | ❌ | ❌ | alap: no `impl` keyword |
| Method calls on traits | ✅ | ❌ | ❌ | |
| Generic traits | ✅ | ❌ | ❌ | |

---

## 9. Modules

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `import` statement | ✅ | ⚠️ | ⚠️ | alap: parsed; no linking emitted |
| `export` visibility | ✅ | ❌ | ⚠️ | alap: parsed only |
| `private` visibility | ✅ | ❌ | ⚠️ | alap: token exists, not enforced |
| Module re-export | ✅ | ❌ | ⚠️ | alap: parsed only |

---

## 10. Error Handling

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `Result<T,E>` type | ✅ | ❌ | ❌ | |
| `Ok()` / `Err()` constructors | ✅ | ❌ | ❌ | |
| `unwrap()` | ✅ | ❌ | ❌ | |
| `unwrapOr()` | ✅ | ❌ | ❌ | |
| `isOk()` / `isErr()` | ✅ | ❌ | ❌ | |
| `?T` optional type | ✅ | ❌ | ⚠️ | alap: checker only |
| `Some()` / `None()` | ✅ | ❌ | ❌ | |
| `isSome()` / `isNone()` | ✅ | ❌ | ❌ | |
| Runtime error categories | ✅ | ❌ | ❌ | |
| `try` / `catch` | ❌ | ❌ | ⚠️ | alap: opcodes emitted, VM treats them as no-ops; not in nilLang yet |

---

## 11. Concurrency

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `async` / `await` | ✅ | ❌ | ⚠️ | alap: `OP_AWAIT` is a synchronous no-op |
| `task` spawning | ✅ | ❌ | ⚠️ | alap: emits a Go goroutine |
| Channels | ✅ | ❌ | ⚠️ | alap: send/recv exist but no channel constructor |
| Select statement | ✅ | ❌ | ❌ | |
| Structured concurrency | ✅ | ❌ | ❌ | |

---

## 12. Capabilities

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `requires` clause | ✅ | ❌ | ❌ | |
| Capability enforcement | ✅ | ❌ | ❌ | alap: Go-side permission map only, not the language |
| `pure` modifier | ✅ | ❌ | ❌ | |
| `unsafe` modifier | ✅ | ❌ | ❌ | |

---

## 13. Standard Library

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `println` / `print` | ✅ | ❌ | ⚠️ | alap: `print` only |
| `len` | ✅ | ❌ | ⚠️ | alap: `.length` property instead |
| `first` / `last` | ✅ | ❌ | ❌ | |
| `push` / `rest` | ✅ | ❌ | ⚠️ | alap: `push` only |
| `str` | ✅ | ❌ | ❌ | alap: `.toString()` |
| `isNull` | ✅ | ❌ | ❌ | |
| Math module | ✅ | ❌ | ⚠️ | alap: partial (`abs/sqrt/floor/ceil/round/random/min/max`) |
| String module | ✅ | ❌ | ✅ | |
| Array module | ✅ | ❌ | ✅ | |
| Map module | ✅ | ❌ | ⚠️ | alap: object-backed |
| JSON module | ✅ | ❌ | ⚠️ | alap: parse real, stringify stubbed |
| HTTP module | ✅ | ❌ | ⚠️ | alap: in VM, missing from type checker |
| File system | ✅ | ❌ | ✅ | |
| Time module | ✅ | ❌ | ✅ | |
| Crypto module | ✅ | ❌ | ✅ | |

---

## 14. UI / Alap Framework

| Feature | Go | Rust | alap | Notes |
|---------|-----|------|------|-------|
| `component` declaration | ✅ | ⚠️ | ✅ | |
| `state` declaration | ✅ | ⚠️ | ⚠️ | alap: fields parsed, no reactive wiring |
| `render` method | ✅ | ⚠️ | ❌ | alap: uses `build()` |
| `build` method | ✅ | ❌ | ✅ | |
| `on` event handler | ✅ | ❌ | ⚠️ | alap: works, but handlers cannot capture state |
| `emit` event | ✅ | ❌ | ❌ | |
| `app` declaration | ✅ | ⚠️ | ❌ | alap: root is a `@Entry` component |
| Declarative UI tree | ✅ | ⚠️ | ✅ | |
| Reactive signals | ✅ | ❌ | ⚠️ | alap: Go-only library, not wired into the VM |

---

## 15. Summary Matrix

| Category | Go | Rust | alap |
|----------|-----|------|------|
| **Types** | ✅ Full | ⚠️ Partial | ⚠️ Partial |
| **Operators** | ✅ Full | ⚠️ Partial | ⚠️ Partial |
| **Control Flow** | ✅ Full | ⚠️ Partial | ⚠️ Partial |
| **Functions** | ✅ Full | ⚠️ Partial | ⚠️ Partial |
| **Structs** | ✅ Full | ⚠️ Partial | ⚠️ Partial |
| **Enums** | ✅ Full | ❌ None | ❌ None |
| **Traits** | ✅ Full | ❌ None | ❌ None |
| **Modules** | ✅ Full | ⚠️ Partial | ⚠️ Partial |
| **Error Handling** | ✅ Full | ❌ None | ❌ None |
| **Concurrency** | ✅ Full | ❌ None | ⚠️ Stub |
| **Capabilities** | ✅ Full | ❌ None | ❌ None |
| **Standard Library** | ✅ Full | ❌ None | ⚠️ Partial |
| **UI Framework** | ✅ Full | ⚠️ Partial | ⚠️ Partial |

---

## 16. Rust Runtime Limitations

The Rust runtime (`onuronOS/runtime/nillang`) is a **prototype** that supports a
subset of NilLang syntax focused on UI app definitions. Verified against its
README and parser/VM source:

- ✅ Parser for basic syntax; JSON bytecode serialization (`NILB`/v1)
- ✅ Basic VM for app/state management, struct/app/component definitions
- ✅ Scalar expressions (`Str`/`Int`/`Bool` values only), `if`/`else`, `while`
  with `break`/`continue`, block-scoped `let`, bounded statement budget
- ✅ User functions — canonical `fn` accepted, legacy `func` kept as an
  alias (§1a); ternary expressions with lazy arms
- ✅ `@Native` capability declarations, honoured only with a granted capability
  and a registered host binding
- ⚠️ Scene rendering — XML strings only, no render pipeline
- ⚠️ `for ... in` iterates ranges and strings only (desugared to `while`);
  iterating anything else is refused by name at run time
- ❌ No array/hash values, no indexing or member access, no nested mutation —
  so the Level-1 reference program (`cart_engine.nil`) cannot run there yet.
  Array/hash literals, indexing, member access and string interpolation are
  refused by name at parse time
- ❌ No modules linking, no `Result`/`Option`
- ❌ No standard library beyond `len/int/str/upper/lower/now` on scalars;
  `push` and the collection/string helpers do not exist

**This is NOT a drop-in replacement for nilLang.** Adding the `for` keyword or
the ternary alone would not change that verdict: the missing value model
(arrays and hashes) is what stands between the subset runtime and one shared
reference program. The honest intermediate step is a refusal that names the
construct, per §1a.

---

## 17. Alap-Framework Relationship

The alap-framework is an **early-alpha prototype** of the Alap UI framework. It
has a separate lexer/parser/NABC VM and a non-fatal type checker (type errors are
collected but do not block compilation).

- It is **NOT** the canonical implementation
- nilLang is the canonical implementation
- alap-framework's value: platform adapters (Android/iOS/Linux generators), web server, ORM
- Future direction: alap-framework should either import nilLang packages or be merged

See `alap-framework/RELATIONSHIP.md` for details.

---

## 18. Version History

| Version | Date | Changes |
|---------|------|---------|
| 1.0.0-draft | 2026-10-12 | Initial canonical specification |
| 1.0.1-draft | 2026-10-12 | Corrected the alap-framework column to source-verified support; legacy all-✅ column conflated nilLang's internal `pkg/alap` layer with the separate alap-framework repo |
| 1.0.2-draft | 2026-12-12 | Added the dialect rule and Level-1 portable subset (§1a) with `tests/crossruntime/programs/cart_engine.nil` as the four-engine reference program; re-verified the Rust column against `onuronOS/runtime/nillang` (scalar values, `func` spelling, `if`/`while`/locals/`@Native` present; `fn`, ternary, `for`, arrays/hashes absent); recorded that the Go implementation now has a fourth engine (WASM, 259/259 corpus programs) |
| 1.0.3-draft | 2026-12-12 | Engine-divergence fixes from a four-engine probe: Go truthiness aligned with SEMANTICS §4.1 and the C runtime (empty string/container and 0.0 falsy through `&&`/`||`), C float division by zero made IEEE-754 (§5.1) and float remainder implemented, INT64_MIN/-1 answered instead of trapping, WASM infinity rendering aligned to Go %g spelling, AOT wiring for upper/lower/append/trim builtins whose C functions already existed; nine corpus cases added (268 non-error programs) |
| 1.0.4-draft | 2026-12-12 | Two resource/key decisions applied in every engine: hash keys restricted to Int/Bool/String (construction and indexing refuse other kinds by name in the C runtime and the WASM host, matching canonical Go; `get`/`hasKey` answer absent), store keys enforced STRING, and the 1024-frame call-depth limit given guards in AOT and WASM so overflow is `call frame depth exceeded` everywhere instead of a host stack crash. Pinned by `tests/conformance/limits_test.go` (270 non-error corpus programs) |
| 1.0.5-draft | 2026-12-13 | Rust subset runtime aligned where its value model allows, verified in `onuronOS/runtime/nillang`: canonical `fn` accepted beside legacy `func`, ternary expressions with lazy arms, and `for` over ranges/strings desugared to `while` (arrays refused by name). Array/hash literals, indexing, member access and string interpolation are parse-time refusals naming the construct. The cart reference program still cannot run there — arrays and hashes remain the gap — and bytecode moves to v2 with v1 still loadable |
| 1.0.6-draft | 2026-12-13 | Component declarations lower in every engine: HIR carries them as expressions, MIR emits the evaluator's hash shape (state snapshot with render/build/event closures capturing shared state cells), and the AST compiler leaves the hash on the stack for let-bindings. The three-engine ratchet is now empty (291 non-error corpus programs, including component state/handler/render cases) |
