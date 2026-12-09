# Verified-Novelty Sandbox

**Status:** implemented for the Verified-Novelty test stage
**Evidence:** `pkg/sandbox/sandbox_test.go`, `compiler/oracle/oracle_test.go`

## 1. Threat model

The verifier accepts source, tests and a capability list from an untrusted
proposal. The properties the sandbox must preserve are:

1. A proposal cannot take the verifier process down with a panic, a fatal
   runtime error, a signal or an out-of-memory kill.
2. A proposal cannot run forever or spend the host's CPU without a bound.
3. A proposal cannot reach a process, network, filesystem-write or device effect
   even if it finds a builtin the language gate missed.
4. A proposal cannot inherit the verifier's environment variables, working
   directory or open file descriptors.

A kernel exploit, a side channel, or a memory-safety bug in the Go runtime is
outside this boundary. The sandbox reduces the attack surface; it is not a
virtual-machine guarantee.

## 2. Re-exec architecture

The verifier does not start a second binary. `sandbox.Run` executes
`os.Executable()` again with `NILLANG_SANDBOX_CHILD=1`; an `init` hook in
`pkg/sandbox` sees the marker, reads a JSON request from stdin, runs the suite
and writes one JSON verdict to stdout.

This has two consequences:

- The sandbox ships with every binary that embeds the oracle — the CLI, a test
  binary, an Alap server — so there is no helper to install and no "sandbox
  missing" fallback.
- The child skips the host's `main`. Package initialisation below the sandbox
  still runs, which is why the child uses the compiler packages directly rather
  than the CLI.

The child gets:

| Input | Value |
|---|---|
| Working directory | a fresh empty temporary directory, removed by the parent |
| Environment | `HOME`/`TMPDIR` inside that directory, `LANG=C`, empty `PATH`, and on Windows only `SystemRoot` |
| Standard input | the JSON request |
| Standard output | the JSON verdict; `os.Stdout` is redirected to stderr before the suite runs |
| Standard error | whatever the proposal prints, captured with a 16 KiB cap |

The parent enforces `request timeout + 5s` and kills the child's process group
if the in-child deadline did not settle it.

## 3. Platform enforcement

### Unix

`applyChildLimits` sets:

- `PR_SET_NO_NEW_PRIVS`
- `RLIMIT_CPU` = timeout + 2 seconds
- `RLIMIT_CORE` = 0
- `RLIMIT_FSIZE` = 0 (no regular-file writes)
- `RLIMIT_NOFILE` = 64
- `RLIMIT_AS` = max(2 GiB, memory + live-heap + 1 GiB)

`RLIMIT_AS` is a ceiling, not the primary memory budget: Go reserves address
space eagerly and a very low limit breaks startup. The accounted and live-heap
budgets remain the precise limits.

### Linux seccomp

After setup, the child installs a BPF filter. It checks `seccomp_data.arch`
against the compiled ABI, refuses the x32 range on amd64, and returns `EPERM`
for:

- `execve`, `execveat`
- `socket`, `socketpair` (where present), `connect`, `bind`, `listen`,
  `accept`, `accept4`, `sendto`, `recvfrom`, `sendmsg`, `recvmsg`, `shutdown`
- `ptrace`, `process_vm_readv`, `process_vm_writev`
- `mount`, `umount2`, `pivot_root`, `chroot`, `setns`, `unshare`
- `keyctl`, `add_key`, `request_key`
- `init_module`, `finit_module`, `delete_module`, `kexec_load`
- `bpf`, `perf_event_open`, `userfaultfd`
- `io_uring_setup`, `io_uring_enter`, `io_uring_register`

Open/read/write are not denied: the Go runtime uses them lazily, and the
language's filesystem builtins are already behind a capability that is never
granted. `RLIMIT_FSIZE=0` refuses file writes regardless.

### Windows

The child assigns itself to a Job Object with:

- one active process (`JOB_OBJECT_LIMIT_ACTIVE_PROCESS`)
- process and job memory ceilings
- a per-process user-time limit
- `KILL_ON_JOB_CLOSE` and `DIE_ON_UNHANDLED_EXCEPTION`

A host that already runs in a non-nestable job can refuse the assignment. The
language capability gate and the parent's process-tree kill remain in force; the
failure is not turned into a verification outage.

### macOS

No base-system seccomp equivalent is used. The child still gets rlimits, its own
process group, the temporary working directory and the capability gate.

## 4. Language-level defence in depth

The sandbox still refuses Process, Filesystem, Network, Database, Device,
Camera, Location, Clipboard, Environment and UI capabilities. The process
boundary blocks most of their effects, but the language gate is the part the
compiler can state and the conformance suite can test.

Allowed: core, stdout/stderr, clock, random, crypto, async.

## 5. Limits

| Limit | Value |
|---|---|
| Wall clock | 30 s (parent adds 5 s grace) |
| Steps / instructions | 50,000,000 |
| Accounted allocation | 256 MiB |
| Sampled live heap | 512 MiB |
| Request size | 4 MiB |

The step and memory counters are shared by the evaluator and the VM, so a
proposal cannot spend the allowance on one engine and start over on the other.
The live-heap ceiling samples `runtime.MemStats`; it is a backstop for
allocations the accounting cannot see, not an allocator guarantee.

## 6. Evidence

- `pkg/sandbox/sandbox_test.go`: passing suite, denied filesystem read, denied
  process execution, runaway timeout, oversized request.
- `compiler/oracle/oracle_test.go`: executed assertions, MIR/VM agreement,
  live-heap refusal, capability refusals, runaway timeout.
- The full suite and the concurrency subset run under `-race` in CI, including
  the re-executed child.
