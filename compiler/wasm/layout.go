package wasm

import (
	"fmt"
	"sort"
	"strings"

	"github.com/joysriramsarkar/nilLang/compiler/mir"
)

// The WebAssembly host ABI.
//
// A Nilang value on the WASM side is the same tagged word the C runtime calls
// NilValue: three low bits name the kind and the rest is the payload. The tags
// below therefore mirror runtime/core/include/nil.h rather than inventing a
// second representation. The heap those pointer words name lives in the host
// (nil_runtime.js), which is what lets one emitter serve both the browser and a
// Node harness without a linear-memory allocator or a second collector.
//
// The import list is a contract: the names, order and signatures are also
// written in docs/spec/WASM.md and implemented by nil_runtime.js. Both emitters
// index this one table, so the WAT text and the binary cannot drift.
const (
	tagMask  = 7
	tagNil   = 0
	tagFalse = 1
	tagTrue  = 2
	tagInt   = 3
	tagPtr   = 4

	// wasmHostABIVersion is exported as __nil_abi so a host can refuse a module
	// whose import contract it does not implement.
	wasmHostABIVersion = 3

	// wasmMaxCallDepth is the shared frame limit: the VM's MaxFrames and the
	// evaluator's evalCallDepthLimit are both 1024, and every emitted function
	// increments a module counter on entry and decrements it on return so a
	// program that overflows in one engine overflows — with this message —
	// in all of them instead of crashing the host stack.
	wasmMaxCallDepth  = 1024
	depthExceededText = "call frame depth exceeded"
)

// wasmImport is one imported host function.
type wasmImport struct {
	name    string
	params  []byte
	results []byte
}

// wasmImports is the host contract, in import-index order. Index 0 is the old
// puts import, kept so a module built by an earlier compiler still instantiates
// against the current runtime. New code never calls it.
var wasmImports = []wasmImport{
	{"puts", []byte{vtI32}, nil},

	{"nil_int", []byte{vtI64}, []byte{vtI64}},
	{"nil_float", []byte{vtF64}, []byte{vtI64}},
	{"nil_string", []byte{vtI32, vtI32}, []byte{vtI64}},

	{"nil_add", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_sub", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_mul", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_div", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_mod", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_neg", []byte{vtI64}, []byte{vtI64}},
	{"nil_not", []byte{vtI64}, []byte{vtI64}},
	{"nil_and", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_or", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_eq", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_ne", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_lt", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_le", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_gt", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_ge", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_truthy", []byte{vtI64}, []byte{vtI64}},

	{"nil_index_get", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_index_set", []byte{vtI64, vtI64, vtI64}, []byte{vtI64}},

	{"nil_array_new", []byte{vtI32}, []byte{vtI64}},
	{"nil_array_push", []byte{vtI64, vtI64}, []byte{vtI64}},
	{"nil_array_at", []byte{vtI64, vtI32}, []byte{vtI64}},
	{"nil_map_new", []byte{vtI32}, []byte{vtI64}},
	{"nil_map_set", []byte{vtI64, vtI64, vtI64}, []byte{vtI64}},

	{"nil_builtin", []byte{vtI32, vtI32, vtI64}, []byte{vtI64}},

	{"nil_cell_new", []byte{vtI64}, []byte{vtI64}},
	{"nil_cell_get", []byte{vtI64}, []byte{vtI64}},
	{"nil_cell_set", []byte{vtI64, vtI64}, []byte{vtI64}},

	{"nil_closure_new", []byte{vtI32, vtI64}, []byte{vtI64}},
	{"nil_function", []byte{vtI32}, []byte{vtI64}},
	{"nil_closure_get", []byte{vtI64, vtI32}, []byte{vtI64}},
	{"nil_closure_set", []byte{vtI64, vtI32, vtI64}, []byte{vtI64}},
	{"nil_closure_cell", []byte{vtI64, vtI32}, []byte{vtI64}},
	{"nil_call", []byte{vtI64, vtI64}, []byte{vtI64}},

	{"nil_none", nil, []byte{vtI64}},
	{"nil_panic", []byte{vtI32, vtI32}, nil},
	{"nil_task_new", []byte{vtI64}, []byte{vtI64}},
	{"nil_await", []byte{vtI64}, []byte{vtI64}},
	{"nil_gc_point", nil, nil},
}

// importIndex resolves a host function by name.
func importIndex(name string) int {
	for i, imp := range wasmImports {
		if imp.name == name {
			return i
		}
	}
	panic("wasm: unknown host import " + name)
}

// hostImportCount is the number of imported functions, which is where user
// function indices start.
var hostImportCount = len(wasmImports)

// funcType is one entry in the binary type section.
type funcType struct {
	params  []byte
	results []byte
}

// key renders a function type uniquely for deduplication.
func (t funcType) key() string {
	return fmt.Sprintf("%v/%v", t.params, t.results)
}

// moduleLayout is the single source of truth both emitters read.
//
// WAT can name a function and binary must index it; the two used to compute
// those answers separately, which is exactly the kind of duplication that lets
// a `.wat` dump and a `.wasm` file disagree while both look plausible. Every
// ordering decision is here instead.
type moduleLayout struct {
	prog    *mir.Program
	strings *strTable

	userNames []string
	isClosure map[string]bool
	funcIndex map[string]int
	watNames  map[string]string
	mainIndex int
	invokeIdx int
	abiIdx    int

	globals    []string
	globalSet  map[string]bool
	globalWAT  map[string]string
	globalIdx  map[string]int
	importType []int

	types      []funcType
	typeIndex  map[string]int
	funcTypeOf map[string]int
	mainType   int
	invokeType int
	abiType    int

	// depthGlobal is the WASM global index of the call-depth counter, after
	// every user global. depthMsgOff locates the interned refusal message.
	depthGlobal int
	depthMsgOff uint32

	// boxedGlobals names top-level bindings main boxes for a closure. Their
	// WASM global then holds the cell, and every access goes through the
	// lenient cell get/set — the same protocol as AOT's nil_local_*.
	boxedGlobals map[string]bool

	// Linear-memory layout (ABI v3): string data at 0, then a 48-byte header
	// page holding the allocator and frame-stack state, then call frames,
	// then the collected heap. The host reads the header address from the
	// exported __nil_hdr global and the region bounds from the header
	// fields themselves; both sides compute the same addresses here.
	hdrAddr      uint32
	frameStart   uint32
	frameBytes   uint32
	heapStart    uint32
	initialPages uint32
	hdrGlobal    int
	frameMsgOff  uint32
}

// Header field offsets within the 56-byte header block.
const (
	hdrHeapBump   = 0
	hdrFreeHead   = 8
	hdrFrameBump  = 16
	hdrStackTop   = 24
	hdrHeapStartF = 32
	hdrFrameStart = 40
	hdrFrameLimit = 48
	hdrBlockBytes = 56
)

// wasmMinFrameBytes is the floor for the call-frame region. The region is
// sized from the largest frame the program contains, times the 1024-frame
// depth cap, clamped between this floor and wasmMaxFrameBytes — and every
// frame allocation is bounds-checked against it before it is taken, so a
// program whose frames cannot fit refuses cleanly instead of overwriting
// the heap.
const wasmMinFrameBytes = 4 * 1024 * 1024
const wasmMaxFrameBytes = 64 * 1024 * 1024

// wasmHeapInitBytes is the heap initially committed beyond the frame region;
// the host grows linear memory as the bump pointer needs it.
const wasmHeapInitBytes = 1024 * 1024

func alignUp(v, align uint32) uint32 {
	return (v + align - 1) &^ (align - 1)
}

// headerInitBytes renders the initial header block: the bump pointers start
// at their region bases and the frame stack is empty. The host resets the
// same fields on attach, so a second instantiation starts clean either way.
func (l *moduleLayout) headerInitBytes() []byte {
	fields := [7]uint64{
		uint64(l.heapStart),                 // heapBump
		0,                                   // freeHead
		uint64(l.frameStart),                // frameBump
		0,                                   // stackTop
		uint64(l.heapStart),                 // heapStart
		uint64(l.frameStart),                // frameStart
		uint64(l.frameStart + l.frameBytes), // frameLimit
	}
	out := make([]byte, hdrBlockBytes)
	for i, f := range fields {
		for j := 0; j < 8; j++ {
			out[i*8+j] = byte(f >> (8 * j))
		}
	}
	return out
}

// newLayout plans one program.
func newLayout(prog *mir.Program) *moduleLayout {
	l := &moduleLayout{
		prog:       prog,
		strings:    collectStrings(prog),
		isClosure:  map[string]bool{},
		funcIndex:  map[string]int{},
		watNames:   map[string]string{},
		globalSet:  map[string]bool{},
		globalWAT:  map[string]string{},
		globalIdx:  map[string]int{},
		typeIndex:  map[string]int{},
		funcTypeOf: map[string]int{},
	}

	l.userNames = sortedFunctionNames(prog)
	for _, name := range l.userNames {
		l.funcIndex[name] = hostImportCount + len(l.funcIndex)
	}

	// A closure function receives its own closure handle as an implicit first
	// parameter. The set is discovered from the instructions rather than
	// guessed from `Free`, because a zero-capture function literal is still
	// called through a value and still needs the ABI.
	walkFunctions(prog, func(fn *mir.Function) {
		for _, bb := range fn.Blocks {
			for _, inst := range bb.Instructions {
				if c, ok := inst.(mir.ClosureInst); ok {
					l.isClosure[c.Fn] = true
				}
			}
		}
	})

	l.mainIndex = -1
	if prog.Main != nil {
		l.mainIndex = hostImportCount + len(l.userNames)
	}
	l.invokeIdx = hostImportCount + len(l.userNames) + boolInt(prog.Main != nil)
	l.abiIdx = l.invokeIdx + 1

	// Globals, in declaration order. A map would make the layout depend on
	// iteration order, and two builds of one program would disagree.
	l.globals = append([]string(nil), prog.Globals...)
	for i, name := range l.globals {
		l.globalSet[name] = true
		l.globalIdx[name] = i
		l.globalWAT[name] = uniqueSymbol("g_"+sanitize(name), l.globalWAT)
	}

	// WAT function symbols. Sanitising is load-bearing: a trait method arrives
	// from the frontend as ` impl:Dog.greet`, which is not a WAT identifier.
	// Host imports are reserved first so a user function cannot take the
	// symbol an import already owns.
	used := map[string]string{"main": "main", "__nil_invoke": "__nil_invoke", "__nil_abi": "__nil_abi"}
	for _, imp := range wasmImports {
		used["__imp_"+imp.name] = imp.name
	}
	for _, name := range l.userNames {
		l.watNames[name] = uniqueSymbol(sanitize(name), used)
	}

	l.depthGlobal = len(l.globals)
	l.hdrGlobal = l.depthGlobal + 1
	l.depthMsgOff = l.strings.intern(depthExceededText)
	l.frameMsgOff = l.strings.intern("frame stack overflow")
	l.hdrAddr = alignUp(uint32(len(l.strings.bytes)), 8)
	l.frameStart = alignUp(l.hdrAddr+hdrBlockBytes+uint32(len(l.globals))*8, 4096)
	// Size the frame region for the largest frame this program contains,
	// times the depth cap, clamped to [wasmMinFrameBytes, wasmMaxFrameBytes].
	// Locals are allocated exactly as the emitters will, so the estimate is
	// the real slot count, scratch included.
	maxSlots := 0
	measure := func(fn *mir.Function) {
		if fn == nil {
			return
		}
		loc := newLocals(l.isClosure[fn.Name])
		loc.allocate(fn)
		if len(loc.index) > maxSlots {
			maxSlots = len(loc.index)
		}
	}
	for _, name := range l.userNames {
		measure(prog.Functions[name])
	}
	measure(prog.Main)
	want := uint32(wasmMaxCallDepth) * uint32(maxSlots*8+16)
	if want < wasmMinFrameBytes {
		want = wasmMinFrameBytes
	}
	if want > wasmMaxFrameBytes {
		want = wasmMaxFrameBytes
	}
	l.frameBytes = alignUp(want, 4096)
	l.heapStart = l.frameStart + l.frameBytes
	l.initialPages = (l.heapStart + wasmHeapInitBytes + 65535) / 65536
	if l.initialPages == 0 {
		l.initialPages = 1
	}
	l.boxedGlobals = map[string]bool{}
	if prog.Main != nil {
		for _, bb := range prog.Main.Blocks {
			if bb == nil {
				continue
			}
			for _, inst := range bb.Instructions {
				if box, ok := inst.(mir.BoxLocalInst); ok && l.globalSet[box.Name] {
					l.boxedGlobals[box.Name] = true
				}
			}
		}
	}

	l.buildTypes()
	return l
}

// buildTypes fills the binary type table in the order the sections reference it:
// the puts import first, then every host import, then user functions, main, the
// closure dispatcher and the ABI marker.
func (l *moduleLayout) buildTypes() {
	l.addType(funcType{params: wasmImports[0].params, results: wasmImports[0].results})
	for i := 1; i < len(wasmImports); i++ {
		l.importType = append(l.importType, l.addType(funcType{
			params:  wasmImports[i].params,
			results: wasmImports[i].results,
		}))
	}
	for _, name := range l.userNames {
		fn := l.prog.Functions[name]
		arity := len(fn.Params)
		if l.isClosure[name] {
			arity++
		}
		l.funcTypeOf[name] = l.addType(i64FuncType(arity))
	}
	if l.prog.Main != nil {
		l.mainType = l.addType(i64FuncType(len(l.prog.Main.Params)))
	}
	l.invokeType = l.addType(funcType{
		params:  []byte{vtI32, vtI64, vtI64},
		results: []byte{vtI64},
	})
	l.abiType = l.addType(funcType{results: []byte{vtI32}})
}

// addType interns a function type and returns its section index.
func (l *moduleLayout) addType(t funcType) int {
	if idx, ok := l.typeIndex[t.key()]; ok {
		return idx
	}
	idx := len(l.types)
	l.types = append(l.types, t)
	l.typeIndex[t.key()] = idx
	return idx
}

// i64FuncType is an n-argument Nilang function: every value is a tagged word.
func i64FuncType(arity int) funcType {
	params := make([]byte, arity)
	for i := range params {
		params[i] = vtI64
	}
	return funcType{params: params, results: []byte{vtI64}}
}

// walkFunctions visits every defined function and main deterministically.
func walkFunctions(prog *mir.Program, visit func(*mir.Function)) {
	for _, name := range sortedFunctionNames(prog) {
		visit(prog.Functions[name])
	}
	if prog.Main != nil {
		visit(prog.Main)
	}
}

// boolInt renders a presence flag as a count.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sanitize turns an arbitrary MIR name into a WAT identifier body.
func sanitize(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// uniqueSymbol reserves a WAT symbol, suffixing on collision. `used` maps a
// symbol to the name it already belongs to; a new name that collides gets a
// numeric suffix.
func uniqueSymbol(base string, used map[string]string) string {
	name := base
	for i := 1; ; i++ {
		if _, taken := used[name]; !taken {
			used[name] = base
			return name
		}
		name = fmt.Sprintf("%s_%d", base, i)
	}
}

// functionNames lists every defined function in index order.
func (l *moduleLayout) functionNames() []string {
	return l.userNames
}

// typeOf returns the binary type index of a user function.
func (l *moduleLayout) typeOf(name string) int { return l.funcTypeOf[name] }

// isUserFunction reports whether name is defined by this program.
func (l *moduleLayout) isUserFunction(name string) bool {
	_, ok := l.funcIndex[name]
	return ok
}

// closureID is the dispatcher's identifier for a function. It is the function's
// position among user functions, not its WASM function index: the dispatcher
// compares against a 0-based slot and a host closure stores that same number.
func (l *moduleLayout) closureID(name string) (int, bool) {
	for i, user := range l.userNames {
		if user == name {
			return i, true
		}
	}
	return 0, false
}

// sortedStrings returns a sorted copy of a map's keys, for deterministic
// emission.
func sortedStrings(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
