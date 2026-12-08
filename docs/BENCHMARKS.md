# Benchmarks

The suite lives in `bench/`. It measures the same programs through the
tree-walking evaluator, the VM and — for two cases — the canonical MIR path, so a
backend change can be compared rather than assumed.

```bash
make bench
# equivalent to: go test -bench . -benchmem ./bench
```

`-benchmem` is part of the target on purpose: execution time alone hides the
allocation cost a closure or collection change introduces.

| Benchmark | What it exercises |
|---|---|
| `BenchmarkVMFibonacci` / `BenchmarkMIRFibonacci` | recursive calls, integer arithmetic |
| `BenchmarkEvaluatorFibonacci` | the reference interpreter on the same program |
| `BenchmarkVMPrimeSieve` | loops, arrays, comparison |
| `BenchmarkVMClosureCounter` / `BenchmarkMIRClosureCounter` | closure creation and captured-cell writes |
| `BenchmarkVMMatrixMul` | nested loops and indexing |
| `BenchmarkEvaluator*` | interpreter comparison for every program |

Numbers are host-dependent; compare runs on the same machine and the same
`GOMAXPROCS`. The repository does not publish a "faster than X" claim until a
published run exists for that host.
