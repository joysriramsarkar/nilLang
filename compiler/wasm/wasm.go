package wasm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/joysriramsarkar/nilLang/compiler/mir"
)

// WebAssembly value types.
const (
	vtI32 byte = 0x7f
	vtI64 byte = 0x7e
	vtF32 byte = 0x7d
	vtF64 byte = 0x7c
)

// Binary opcodes used by the emitter.
const (
	opUnreachable       = 0x00
	opBlock             = 0x02
	opLoop              = 0x03
	opIf                = 0x04
	opElse              = 0x05
	opEnd               = 0x0b
	opBr                = 0x0c
	opBrIf              = 0x0d
	opReturn            = 0x0f
	opCall              = 0x10
	opDrop              = 0x1a
	opLocalGet          = 0x20
	opLocalSet          = 0x21
	opLocalTee          = 0x22
	opGlobalGet         = 0x23
	opGlobalSet         = 0x24
	opI32Load           = 0x28
	opI64Load           = 0x29
	opI64Store          = 0x37
	opI32Const          = 0x41
	opI64Const          = 0x42
	opF64Const          = 0x44
	opI32Eq             = 0x46
	opI64Eqz            = 0x50
	opI64Eq             = 0x51
	opI64Ne             = 0x52
	opI64LtS            = 0x53
	opI64GtS            = 0x55
	opI64LeS            = 0x57
	opI64GeS            = 0x59
	opF64Eq             = 0x61
	opF64Ne             = 0x62
	opF64Lt             = 0x63
	opF64Gt             = 0x64
	opF64Le             = 0x65
	opF64Ge             = 0x66
	opI64Add            = 0x7c
	opI64Sub            = 0x7d
	opI64Mul            = 0x7e
	opI64DivS           = 0x7f
	opI64RemS           = 0x80
	opI64And            = 0x83
	opI64Or             = 0x84
	opF64Add            = 0xa0
	opF64Sub            = 0xa1
	opF64Mul            = 0xa2
	opF64Div            = 0xa3
	opF64Neg            = 0x9a
	opF64ConvertI64S    = 0xb9
	opI32WrapI64        = 0xa7
	opI64ExtendI32U     = 0xad
	opI64ReinterpretF64 = 0xbd
	opF64ReinterpretI64 = 0xbf
)

// Block types used by the emitter: empty, or a single result value.
const (
	btEmpty = 0x40
)

// WasmModule represents a compiled WebAssembly module.
type WasmModule struct {
	WAT    string
	Binary []byte
}

// Compiler translates MIR programs to WebAssembly.
type Compiler struct{}

func NewCompiler() *Compiler {
	return &Compiler{}
}

// WasmValType maps a Nilang-level type name to its WebAssembly value type.
//
// Dynamic values are uniformly i64 tagged words (see layout.go), so this is
// what host signatures and any future static specialization use instead of
// guessing a byte.
func WasmValType(name string) byte {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "i32", "int32", "bool", "boolean", "string", "byte":
		return vtI32
	case "f32", "float32":
		return vtF32
	case "f64", "float64", "float", "double":
		return vtF64
	default:
		return vtI64
	}
}

// watValTypeName renders a value-type byte for WAT text.
func watValTypeName(t byte) string {
	switch t {
	case vtI32:
		return "i32"
	case vtF32:
		return "f32"
	case vtF64:
		return "f64"
	default:
		return "i64"
	}
}

// strTable deduplicates string constants into one data segment.
type strTable struct {
	offsets map[string]uint32
	bytes   []byte
}

func newStrTable() *strTable {
	return &strTable{offsets: map[string]uint32{}}
}

// intern records s and returns its offset in the segment.
func (t *strTable) intern(s string) uint32 {
	if off, ok := t.offsets[s]; ok {
		return off
	}
	off := uint32(len(t.bytes))
	t.offsets[s] = off
	t.bytes = append(t.bytes, s...)
	return off
}

// collectStrings walks every function so data offsets are final before any
// code is emitted. Builtin names are interned here too: the generic
// `nil_builtin` import carries its name as a (pointer, length) pair.
func collectStrings(prog *mir.Program) *strTable {
	table := newStrTable()
	user := map[string]bool{}
	for name, fn := range prog.Functions {
		if fn != nil && !fn.Foreign {
			user[name] = true
		}
	}
	visit := func(fn *mir.Function) {
		if fn == nil {
			return
		}
		for _, bb := range fn.Blocks {
			for _, inst := range bb.Instructions {
				for _, op := range instructionOperands(inst) {
					if c, ok := op.(mir.ConstOperand); ok {
						if s, ok := c.Value.(string); ok {
							table.intern(s)
						}
					}
				}
				if call, ok := inst.(mir.CallInst); ok && !user[call.Callee] {
					table.intern(call.Callee)
				}
			}
			if ret, ok := bb.Terminator.(mir.ReturnTerminator); ok && ret.Value != nil {
				if c, ok := ret.Value.(mir.ConstOperand); ok {
					if s, ok := c.Value.(string); ok {
						table.intern(s)
					}
				}
			}
			if br, ok := bb.Terminator.(mir.BranchTerminator); ok {
				if c, ok := br.Cond.(mir.ConstOperand); ok {
					if s, ok := c.Value.(string); ok {
						table.intern(s)
					}
				}
			}
		}
	}
	for _, name := range sortedFunctionNames(prog) {
		visit(prog.Functions[name])
	}
	visit(prog.Main)
	return table
}

// instructionOperands lists the value operands an instruction reads, for the
// string-collection pass.
func instructionOperands(inst mir.Instruction) []mir.Operand {
	switch i := inst.(type) {
	case mir.BinaryOpInst:
		return []mir.Operand{i.Left, i.Right}
	case mir.UnaryOpInst:
		return []mir.Operand{i.Right}
	case mir.AssignInst:
		return []mir.Operand{i.Src}
	case mir.SelectInst:
		return []mir.Operand{i.Cond, i.True, i.False}
	case mir.LoadVarInst:
		return nil
	case mir.StoreVarInst:
		return []mir.Operand{i.Src}
	case mir.CallInst:
		return i.Args
	case mir.AggregateInst:
		return i.Elems
	case mir.SetIndexInst:
		return []mir.Operand{i.Container, i.Key, i.Value}
	case mir.LoadFreeInst:
		return nil
	case mir.StoreFreeInst:
		return []mir.Operand{i.Src}
	case mir.BoxLocalInst:
		return nil
	case mir.LoadFreeCellInst:
		return nil
	case mir.ClosureInst:
		return i.Free
	case mir.TaskInst:
		return []mir.Operand{i.Closure}
	case mir.AwaitInst:
		return []mir.Operand{i.Future}
	case mir.CallValueInst:
		return append([]mir.Operand{i.Callee}, i.Args...)
	default:
		return nil
	}
}

// sortedFunctionNames lists user functions deterministically. The program map
// iterates randomly, and a function index that moved between builds would make
// every call edge point somewhere else.
func sortedFunctionNames(prog *mir.Program) []string {
	var names []string
	for name, fn := range prog.Functions {
		if fn == nil || fn.Foreign {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// locals assigns every parameter, variable and temporary a dense local index.
// Parameters come first in declaration order, then every other name in
// first-appearance order over the block layout, so both emitters agree without
// sharing mutable state.
type locals struct {
	index   map[string]int
	params  int
	isParam map[string]bool
	boxed   map[string]bool // slot name -> the slot holds a cell
	closure bool
	wat     map[string]string
	usedWat map[string]string

	// scratchSeq numbers scratch locals per prefix in emission order.
	// allocate() pre-creates them by walking the same order, so the frame
	// size is final before the prologue is emitted.
	scratchSeq map[string]int
}

func newLocals(closure bool) *locals {
	return &locals{
		index:   map[string]int{},
		isParam: map[string]bool{},
		boxed:   map[string]bool{},
		closure: closure,
		wat:     map[string]string{},
		usedWat: map[string]string{},
	}
}

// varSlot resolves a source variable to its slot name. A parameter and the
// variable of the same name are one slot.
func (l *locals) varSlot(name string) string {
	if l.isParam[name] {
		return "p_" + name
	}
	return "v_" + name
}

// slotOf canonicalises an operand to its slot name.
func (l *locals) slotOf(op mir.Operand) (string, bool) {
	switch o := op.(type) {
	case mir.VarOperand:
		return l.varSlot(o.Name), true
	case mir.TempOperand:
		return fmt.Sprintf("t_%d", o.ID), true
	default:
		return "", false
	}
}

// allocate walks one function and numbers its slots.
func (l *locals) allocate(fn *mir.Function) {
	if l.closure {
		l.index["p___closure"] = len(l.index)
		l.isParam["__closure"] = true
	}
	for _, p := range fn.Params {
		name := "p_" + p
		if _, ok := l.index[name]; !ok {
			l.index[name] = len(l.index)
		}
		l.isParam[p] = true
	}
	l.params = len(l.index)

	// Frame-management locals, allocated after the parameters so parameter
	// indices (which are the WASM param indices) do not move: __fp is the
	// frame slots base address, __frame the current frame's address, and
	// __spill the transient holder local stores pass through. Locals live
	// in the frame slots themselves (see localGetSlot), which is what makes
	// them GC roots the host can scan.
	l.index["__fp"] = len(l.index)
	l.index["__frame"] = len(l.index)
	l.index["__spill"] = len(l.index)
	// The dispatch PC slot too: pc() would otherwise allocate it lazily
	// during emission, after emitFrameAlloc has already written the frame
	// size — an off-by-one frame overflow that corrupts the next frame.
	l.index["__pc"] = len(l.index)

	declare := func(op mir.Operand) {
		if name, ok := l.slotOf(op); ok {
			if _, exists := l.index[name]; !exists {
				l.index[name] = len(l.index)
			}
		}
	}
	for _, bb := range fn.Blocks {
		for _, inst := range bb.Instructions {
			switch i := inst.(type) {
			case mir.BinaryOpInst:
				declare(i.Dest)
				declare(i.Left)
				declare(i.Right)
			case mir.UnaryOpInst:
				declare(i.Dest)
				declare(i.Right)
			case mir.AssignInst:
				declare(i.Dest)
				declare(i.Src)
			case mir.SelectInst:
				declare(i.Dest)
				declare(i.Cond)
				declare(i.True)
				declare(i.False)
			case mir.LoadVarInst:
				declare(i.Dest)
				l.declareVar(i.Name)
			case mir.StoreVarInst:
				declare(i.Src)
				l.declareVar(i.Name)
			case mir.CallInst:
				if i.Dest != nil {
					declare(i.Dest)
				}
				for _, a := range i.Args {
					declare(a)
				}
				l.scratch("args")
			case mir.CallValueInst:
				declare(i.Dest)
				declare(i.Callee)
				for _, a := range i.Args {
					declare(a)
				}
				l.scratch("args")
			case mir.AggregateInst:
				declare(i.Dest)
				for _, e := range i.Elems {
					declare(e)
				}
			case mir.SetIndexInst:
				if i.Dest != nil {
					declare(i.Dest)
				}
				declare(i.Container)
				declare(i.Key)
				declare(i.Value)
			case mir.LoadFreeInst:
				declare(i.Dest)
			case mir.StoreFreeInst:
				declare(i.Src)
			case mir.BoxLocalInst:
				declare(i.Dest)
				l.declareVar(i.Name)
			case mir.LoadFreeCellInst:
				declare(i.Dest)
			case mir.ClosureInst:
				declare(i.Dest)
				for _, f := range i.Free {
					declare(f)
				}
				l.scratch("caps")
			case mir.TaskInst:
				declare(i.Dest)
				declare(i.Closure)
			case mir.AwaitInst:
				declare(i.Dest)
				declare(i.Future)
			}
		}
		if ret, ok := bb.Terminator.(mir.ReturnTerminator); ok && ret.Value != nil {
			declare(ret.Value)
		}
		if br, ok := bb.Terminator.(mir.BranchTerminator); ok {
			declare(br.Cond)
		}
	}
}

// declareVar numbers the slot for a source variable name.
func (l *locals) declareVar(name string) {
	slot := l.varSlot(name)
	if _, ok := l.index[slot]; !ok {
		l.index[slot] = len(l.index)
	}
}

// pc returns the dispatch program-counter local, allocating it once.
func (l *locals) pc() string {
	if _, ok := l.index["__pc"]; !ok {
		l.index["__pc"] = len(l.index)
	}
	return "__pc"
}

// scratch allocates a hidden local for an argument or capture array. Emission
// calls this in the same order in both emitters, so the two layouts agree.
func (l *locals) scratch(prefix string) string {
	if l.scratchSeq == nil {
		l.scratchSeq = map[string]int{}
	}
	name := fmt.Sprintf("__%s_%d", prefix, l.scratchSeq[prefix])
	l.scratchSeq[prefix]++
	if _, exists := l.index[name]; !exists {
		l.index[name] = len(l.index)
	}
	return name
}

// count returns the number of locals beyond the parameters.
func (l *locals) count() int {
	return len(l.index) - l.params
}

// watLocal renders a slot name as a WAT identifier, replacing characters WAT
// does not allow and suffixing on collision.
func (l *locals) watLocal(slot string) string {
	if name, ok := l.wat[slot]; ok {
		return name
	}
	name := uniqueSymbol(sanitize(slot), l.usedWat)
	l.wat[slot] = name
	return name
}

// watName renders an operand's slot for WAT text.
func (l *locals) watName(op mir.Operand) string {
	if name, ok := l.slotOf(op); ok {
		return "$" + l.watLocal(name)
	}
	return "$_"
}

// paramSlots returns the slot names occupied by parameters.
func (l *locals) paramSlots(fn *mir.Function) map[string]bool {
	out := map[string]bool{}
	if l.closure {
		out["p___closure"] = true
	}
	for _, p := range fn.Params {
		out["p_"+p] = true
	}
	return out
}

// ─── WAT ─────────────────────────────────────────────────────────────────

// CompileToWAT compiles a MIR program to WebAssembly Text (WAT) format.
func (c *Compiler) CompileToWAT(prog *mir.Program) (string, error) {
	layout := newLayout(prog)
	var b strings.Builder
	b.WriteString("(module\n")
	for _, imp := range wasmImports {
		fmt.Fprintf(&b, "  (import \"env\" %q (func $__imp_%s", imp.name, imp.name)
		for _, p := range imp.params {
			fmt.Fprintf(&b, " (param %s)", watValTypeName(p))
		}
		if len(imp.results) > 0 {
			b.WriteString(" (result")
			for _, r := range imp.results {
				fmt.Fprintf(&b, " %s", watValTypeName(r))
			}
			b.WriteString(")")
		}
		b.WriteString("))\n")
	}

	fmt.Fprintf(&b, "  (memory (export \"memory\") %d)\n", layout.initialPages)
	if len(layout.strings.bytes) > 0 {
		fmt.Fprintf(&b, "  (data (i32.const 0) \"%s\")\n", watEscape(string(layout.strings.bytes)))
	}
	fmt.Fprintf(&b, "  (data (i32.const %d) \"%s\")\n", layout.hdrAddr, watEscape(string(layout.headerInitBytes())))
	// User globals and the depth counter are exported so the host's GC can
	// read them as roots; __nil_hdr tells the host where its header lives.
	for i, name := range layout.globals {
		fmt.Fprintf(&b, "  (global $%s (export \"__nil_g%d\") (mut i64) (i64.const 0))\n", layout.globalWAT[name], i)
	}
	b.WriteString("  (global $__nil_depth (export \"__nil_depth\") (mut i64) (i64.const 0))\n")
	fmt.Fprintf(&b, "  (global $__nil_hdr (export \"__nil_hdr\") i32 (i32.const %d))\n", layout.hdrAddr)
	b.WriteByte('\n')

	for _, name := range layout.userNames {
		body, err := compileFuncWAT(layout.prog.Functions[name], layout, name, false)
		if err != nil {
			return "", err
		}
		b.WriteString(body)
	}
	if layout.prog.Main != nil {
		body, err := compileFuncWAT(layout.prog.Main, layout, "main", true)
		if err != nil {
			return "", err
		}
		b.WriteString(body)
	}

	b.WriteString(emitInvokeWAT(layout))
	b.WriteString(fmt.Sprintf("  (func $__nil_abi (export \"__nil_abi\") (result i32)\n    i32.const %d\n  )\n\n", wasmHostABIVersion))
	b.WriteString(")\n")
	return b.String(), nil
}

// compileFuncWAT renders one MIR function. The body is emitted first so hidden
// scratch locals are known before the header is written.
func compileFuncWAT(fn *mir.Function, layout *moduleLayout, watName string, isMain bool) (string, error) {
	closure := !isMain && layout.isClosure[fn.Name]
	loc := newLocals(closure)
	loc.allocate(fn)
	e := &watEmitter{
		layout: layout,
		loc:    loc,
	}
	if len(fn.Blocks) > 0 {
		e.emitBody(fn)
		if e.err != nil {
			return "", e.err
		}
	}

	var b strings.Builder
	symbol := "$" + watName
	if isMain {
		fmt.Fprintf(&b, "  (func %s (export \"main\")", symbol)
	} else {
		fmt.Fprintf(&b, "  (func %s", symbol)
	}
	if closure {
		fmt.Fprintf(&b, " (param $%s i64)", loc.watLocal("p___closure"))
	}
	for _, p := range fn.Params {
		fmt.Fprintf(&b, " (param $%s i64)", loc.watLocal("p_"+p))
	}
	b.WriteString(" (result i64)\n")

	paramSlots := loc.paramSlots(fn)
	names := make([]string, 0, len(loc.index))
	for name := range loc.index {
		if !paramSlots[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&b, "    (local $%s i64)\n", loc.watLocal(name))
	}
	if len(fn.Blocks) > 0 {
		b.WriteString(e.out.String())
	}
	b.WriteString("    i64.const 0\n")
	b.WriteString("  )\n\n")
	return b.String(), nil
}

// watEmitter lowers one function into WAT text.
type watEmitter struct {
	layout *moduleLayout
	loc    *locals
	out    strings.Builder
	err    error
}

func (e *watEmitter) fail(format string, args ...interface{}) {
	if e.err == nil {
		e.err = fmt.Errorf(format, args...)
	}
}

func (e *watEmitter) callHost(name string) {
	fmt.Fprintf(&e.out, "    call $__imp_%s\n", name)
}

func (e *watEmitter) callUser(name string) {
	fmt.Fprintf(&e.out, "    call $%s\n", e.layout.watNames[name])
}

func (e *watEmitter) i32Const(v int64) {
	fmt.Fprintf(&e.out, "    i32.const %d\n", v)
}

func (e *watEmitter) i64Const(v int64) {
	fmt.Fprintf(&e.out, "    i64.const %d\n", v)
}

// Locals live in call-frame slots in linear memory (see emitFrameAlloc):
// the slot index is the address offset divided by 8 from $__fp. Reading a
// local loads its slot; writing one spills the value through $__spill and
// stores it, because the address must be pushed before the value and the
// value arrives first. The WASM locals of the same names still exist (they
// carry the parameters in and hold $__fp/$__frame/$__spill), but slot reads
// never consult them after the prologue has mirrored the parameters.
func (e *watEmitter) localGetSlot(slot string) {
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__fp"))
	fmt.Fprintf(&e.out, "    i64.const %d\n", e.loc.index[slot]*8)
	e.out.WriteString("    i64.add\n")
	e.out.WriteString("    i32.wrap_i64\n")
	e.out.WriteString("    i64.load\n")
}

func (e *watEmitter) localSetSlot(slot string) {
	fmt.Fprintf(&e.out, "    local.set $%s\n", e.loc.watLocal("__spill"))
	e.storeSpillToSlot(slot)
}

// storeSpillToSlot writes $__spill into a frame slot; stack-neutral.
func (e *watEmitter) storeSpillToSlot(slot string) {
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__fp"))
	fmt.Fprintf(&e.out, "    i64.const %d\n", e.loc.index[slot]*8)
	e.out.WriteString("    i64.add\n")
	e.out.WriteString("    i32.wrap_i64\n")
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__spill"))
	e.out.WriteString("    i64.store\n")
}

func (e *watEmitter) drop() { e.out.WriteString("    drop\n") }

func (e *watEmitter) emitCond(op mir.Operand) {
	e.emitOperand(op)
	e.callHost("nil_truthy")
}

// emitDepthGuard increments the module call-depth counter and refuses past
// the shared limit (see layout.go). It runs once per invocation, before the
// dispatch loop; emitDepthDecrement on return paths balances it.
func (e *watEmitter) emitDepthGuard() {
	e.out.WriteString("    global.get $__nil_depth\n")
	e.out.WriteString("    i64.const 1\n")
	e.out.WriteString("    i64.add\n")
	e.out.WriteString("    global.set $__nil_depth\n")
	e.out.WriteString("    global.get $__nil_depth\n")
	fmt.Fprintf(&e.out, "    i64.const %d\n", wasmMaxCallDepth)
	e.out.WriteString("    i64.gt_s\n")
	e.out.WriteString("    if\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", e.layout.depthMsgOff)
	fmt.Fprintf(&e.out, "    i32.const %d\n", len(depthExceededText))
	e.out.WriteString("    call $__imp_nil_panic\n")
	e.out.WriteString("    unreachable\n")
	e.out.WriteString("    end\n")
}

func (e *watEmitter) emitDepthDecrement() {
	e.out.WriteString("    global.get $__nil_depth\n")
	e.out.WriteString("    i64.const 1\n")
	e.out.WriteString("    i64.sub\n")
	e.out.WriteString("    global.set $__nil_depth\n")
}

// emitFrameAlloc bumps a call frame out of the frame region, zeroes it,
// links it into the header's stack chain, mirrors the WASM parameters into
// their slots, and leaves $__fp at the slots base. Frame layout:
// [savedFP i64][nSlots i64][slot0...]. The chain is what the host's GC
// scans for roots; frames are never collected, only popped.
func (e *watEmitter) emitFrameAlloc() {
	slots := len(e.loc.index)
	hdr := e.layout.hdrAddr
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrFrameBump)
	e.out.WriteString("    i32.load\n")
	e.out.WriteString("    i64.extend_i32_u\n")
	fmt.Fprintf(&e.out, "    local.set $%s\n", e.loc.watLocal("__frame"))
	// Bounds check: the frame must fit before the region limit.
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	fmt.Fprintf(&e.out, "    i64.const %d\n", 16+slots*8)
	e.out.WriteString("    i64.add\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrFrameLimit)
	e.out.WriteString("    i32.load\n")
	e.out.WriteString("    i64.extend_i32_u\n")
	e.out.WriteString("    i64.gt_s\n")
	e.out.WriteString("    if\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", e.layout.frameMsgOff)
	fmt.Fprintf(&e.out, "    i32.const %d\n", len("frame stack overflow"))
	e.out.WriteString("    call $__imp_nil_panic\n")
	e.out.WriteString("    unreachable\n")
	e.out.WriteString("    end\n")
	// savedFP = stackTop
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	e.out.WriteString("    i32.wrap_i64\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrStackTop)
	e.out.WriteString("    i32.load\n")
	e.out.WriteString("    i64.extend_i32_u\n")
	e.out.WriteString("    i64.store\n")
	// nSlots at frame+8
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	e.out.WriteString("    i64.const 8\n")
	e.out.WriteString("    i64.add\n")
	e.out.WriteString("    i32.wrap_i64\n")
	fmt.Fprintf(&e.out, "    i64.const %d\n", slots)
	e.out.WriteString("    i64.store\n")
	// zero the slots (recycled frame memory holds stale words)
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	e.out.WriteString("    i64.const 16\n")
	e.out.WriteString("    i64.add\n")
	e.out.WriteString("    i32.wrap_i64\n")
	e.out.WriteString("    i32.const 0\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", slots*8)
	e.out.WriteString("    memory.fill\n")
	// frameBump advance; stackTop = frame; fp = frame+16
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrFrameBump)
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	fmt.Fprintf(&e.out, "    i64.const %d\n", 16+slots*8)
	e.out.WriteString("    i64.add\n")
	e.out.WriteString("    i64.store\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrStackTop)
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	e.out.WriteString("    i64.store\n")
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__frame"))
	e.out.WriteString("    i64.const 16\n")
	e.out.WriteString("    i64.add\n")
	fmt.Fprintf(&e.out, "    local.set $%s\n", e.loc.watLocal("__fp"))
	// Mirror parameters into their slots.
	byIndex := make([]string, len(e.loc.index))
	for name, idx := range e.loc.index {
		byIndex[idx] = name
	}
	for idx := 0; idx < e.loc.params; idx++ {
		fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__fp"))
		fmt.Fprintf(&e.out, "    i64.const %d\n", idx*8)
		e.out.WriteString("    i64.add\n")
		e.out.WriteString("    i32.wrap_i64\n")
		fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal(byIndex[idx]))
		e.out.WriteString("    i64.store\n")
	}
}

// emitFramePop unlinks the current frame: stackTop returns to the saved
// frame and the bump pointer reclaims the region. Stack-neutral.
func (e *watEmitter) emitFramePop() {
	hdr := e.layout.hdrAddr
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrStackTop)
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__fp"))
	e.out.WriteString("    i64.const 16\n")
	e.out.WriteString("    i64.sub\n")
	e.out.WriteString("    i32.wrap_i64\n")
	e.out.WriteString("    i64.load\n")
	e.out.WriteString("    i64.store\n")
	fmt.Fprintf(&e.out, "    i32.const %d\n", hdr+hdrFrameBump)
	fmt.Fprintf(&e.out, "    local.get $%s\n", e.loc.watLocal("__fp"))
	e.out.WriteString("    i64.const 16\n")
	e.out.WriteString("    i64.sub\n")
	e.out.WriteString("    i64.store\n")
}

func (e *watEmitter) emitBody(fn *mir.Function) {
	e.emitDepthGuard()
	e.emitFrameAlloc()
	pc := e.loc.pc()
	index := make(map[string]int, len(fn.Blocks))
	for i, bb := range fn.Blocks {
		index[bb.ID] = i
	}
	e.i64Const(0)
	e.localSetSlot(pc)
	e.out.WriteString("    (loop $dispatch\n")
	// GC safe point: at a block boundary the operand stack is empty and
	// every live value is in a frame slot, a global, or the heap graph.
	e.callHost("nil_gc_point")
	e.out.WriteString("      (block $exit\n")
	for i, bb := range fn.Blocks {
		e.localGetSlot(pc)
		e.i64Const(int64(i))
		e.out.WriteString("      i64.eq\n")
		e.out.WriteString("      if\n")
		e.emitInstructions(bb)
		e.emitTerminator(fn, i, index, pc)
		e.out.WriteString("      end\n")
	}
	e.out.WriteString("        br $exit\n")
	e.out.WriteString("      )\n")
	e.out.WriteString("    )\n")
	// Falling out of the dispatch loop is a return of the caller's zero.
	e.emitFramePop()
	e.emitDepthDecrement()
}

// emitTerminator writes the edge (or return) that ends one dispatch case.
func (e *watEmitter) emitTerminator(fn *mir.Function, position int, index map[string]int, pc string) {
	setPC := func(block string) {
		target, ok := index[block]
		if !ok {
			e.fail("wasm: jump to unknown block %q", block)
			return
		}
		e.i64Const(int64(target))
		e.localSetSlot(pc)
	}
	switch term := fn.Blocks[position].Terminator.(type) {
	case mir.ReturnTerminator:
		e.emitFramePop()
		e.emitDepthDecrement()
		if term.Value != nil {
			e.emitOperand(term.Value)
		} else {
			e.i64Const(0)
		}
		e.out.WriteString("        return\n")
	case mir.JumpTerminator:
		setPC(term.Target)
		e.out.WriteString("        br $dispatch\n")
	case mir.BranchTerminator:
		e.emitCond(term.Cond)
		e.out.WriteString("        i32.wrap_i64\n")
		e.out.WriteString("        if\n")
		setPC(term.TrueTarget)
		e.out.WriteString("        else\n")
		setPC(term.FalseTarget)
		e.out.WriteString("        end\n")
		e.out.WriteString("        br $dispatch\n")
	default:
		if position+1 < len(fn.Blocks) {
			e.i64Const(int64(position + 1))
			e.localSetSlot(pc)
			e.out.WriteString("        br $dispatch\n")
		} else {
			e.out.WriteString("        br $exit\n")
		}
	}
}

func (e *watEmitter) emitInstructions(bb *mir.BasicBlock) {
	if bb == nil {
		return
	}
	fmt.Fprintf(&e.out, "    ;; block %s\n", bb.ID)
	for _, inst := range bb.Instructions {
		e.emitInstruction(inst)
	}
}

func (e *watEmitter) emitInstruction(inst mir.Instruction) {
	switch i := inst.(type) {
	case mir.StoreVarInst:
		e.emitStoreVar(i)
	case mir.LoadVarInst:
		e.emitLoadVar(i)
	case mir.AssignInst:
		e.emitOperand(i.Src)
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	case mir.BinaryOpInst:
		e.emitBinaryOp(i)
	case mir.UnaryOpInst:
		e.emitUnaryOp(i)
	case mir.SelectInst:
		e.emitCond(i.Cond)
		e.out.WriteString("    i32.wrap_i64\n")
		e.out.WriteString("    if (result i64)\n")
		e.emitOperand(i.True)
		e.out.WriteString("    else\n")
		e.emitOperand(i.False)
		e.out.WriteString("    end\n")
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	case mir.CallInst:
		e.emitCall(i)
	case mir.CallValueInst:
		e.emitCallValue(i)
	case mir.AggregateInst:
		e.emitAggregate(i)
	case mir.SetIndexInst:
		e.emitSetIndex(i)
	case mir.LoadFreeInst:
		if !e.loc.closure {
			e.fail("wasm: getfree in a function with no closure")
			return
		}
		e.localGetSlot("p___closure")
		e.i32Const(int64(i.Index))
		e.callHost("nil_closure_get")
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	case mir.StoreFreeInst:
		if !e.loc.closure {
			e.fail("wasm: setfree in a function with no closure")
			return
		}
		e.localGetSlot("p___closure")
		e.i32Const(int64(i.Index))
		e.emitOperand(i.Src)
		e.callHost("nil_closure_set")
		e.drop()
	case mir.LoadFreeCellInst:
		if !e.loc.closure {
			e.fail("wasm: getfreecell in a function with no closure")
			return
		}
		e.localGetSlot("p___closure")
		e.i32Const(int64(i.Index))
		e.callHost("nil_closure_cell")
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	case mir.BoxLocalInst:
		e.emitBoxLocal(i)
	case mir.ClosureInst:
		e.emitClosure(i)
	case mir.TaskInst:
		// The host evaluates the closure eagerly and carries the settled
		// value in a future (collectively ABI v2): one synchronous call,
		// with the scheduling note in docs/spec/CONCURRENCY.md.
		e.emitOperand(i.Closure)
		e.callHost("nil_task_new")
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	case mir.AwaitInst:
		e.emitOperand(i.Future)
		e.callHost("nil_await")
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	default:
		e.fail("wasm: unsupported MIR instruction %T (experimental backend)", inst)
	}
}

// mustSlot resolves an operand known to be a temp or variable.
func mustSlot(loc *locals, op mir.Operand) string {
	name, ok := loc.slotOf(op)
	if !ok {
		return "__bad"
	}
	return name
}

func (e *watEmitter) emitLoadVar(i mir.LoadVarInst) {
	if !i.Local && e.layout.boxedGlobals[i.Name] {
		fmt.Fprintf(&e.out, "    global.get $%s\n", e.layout.globalWAT[i.Name])
		e.callHost("nil_cell_get")
		e.localSetSlot(mustSlot(e.loc, i.Dest))
		return
	}
	if !i.Local && e.layout.globalSet[i.Name] {
		fmt.Fprintf(&e.out, "    global.get $%s\n", e.layout.globalWAT[i.Name])
		e.localSetSlot(mustSlot(e.loc, i.Dest))
		return
	}
	slot := e.loc.varSlot(i.Name)
	if _, ok := e.loc.index[slot]; !ok {
		if i.Name == "None" {
			e.callHost("nil_none")
			e.localSetSlot(mustSlot(e.loc, i.Dest))
			return
		}
		e.i64Const(0)
		e.localSetSlot(mustSlot(e.loc, i.Dest))
		return
	}
	e.localGetSlot(slot)
	if e.loc.boxed[slot] {
		e.callHost("nil_cell_get")
	}
	e.localSetSlot(mustSlot(e.loc, i.Dest))
}

func (e *watEmitter) emitStoreVar(i mir.StoreVarInst) {
	if !i.Local && e.layout.boxedGlobals[i.Name] {
		fmt.Fprintf(&e.out, "    global.get $%s\n", e.layout.globalWAT[i.Name])
		e.emitOperand(i.Src)
		e.callHost("nil_cell_set")
		fmt.Fprintf(&e.out, "    global.set $%s\n", e.layout.globalWAT[i.Name])
		return
	}
	if !i.Local && e.layout.globalSet[i.Name] {
		e.emitOperand(i.Src)
		fmt.Fprintf(&e.out, "    global.set $%s\n", e.layout.globalWAT[i.Name])
		return
	}
	slot := e.loc.varSlot(i.Name)
	if _, ok := e.loc.index[slot]; !ok {
		e.loc.index[slot] = len(e.loc.index)
	}
	if e.loc.boxed[slot] {
		e.localGetSlot(slot)
		e.emitOperand(i.Src)
		e.callHost("nil_cell_set")
		e.drop()
		return
	}
	e.emitOperand(i.Src)
	e.localSetSlot(slot)
}

func (e *watEmitter) emitBoxLocal(i mir.BoxLocalInst) {
	if e.layout.boxedGlobals[i.Name] && e.loc.boxed[e.loc.varSlot(i.Name)] {
		// Already boxed by an earlier capture (render, then a handler):
		// the global already holds the cell — hand it on unchanged rather
		// than wrapping the cell in a second cell.
		fmt.Fprintf(&e.out, "    global.get $%s\n", e.layout.globalWAT[i.Name])
		fmt.Fprintf(&e.out, "    local.set $%s\n", e.loc.watLocal("__spill"))
		e.storeSpillToSlot(mustSlot(e.loc, i.Dest))
		return
	}
	if e.layout.boxedGlobals[i.Name] {
		// The cell replaces the global's contents; every later access to
		// the name goes through it (see boxedGlobals in layout.go).
		fmt.Fprintf(&e.out, "    global.get $%s\n", e.layout.globalWAT[i.Name])
		e.callHost("nil_cell_new")
		fmt.Fprintf(&e.out, "    local.set $%s\n", e.loc.watLocal("__spill"))
		e.storeSpillToSlot(mustSlot(e.loc, i.Dest))
		e.localGetSlot(mustSlot(e.loc, i.Dest))
		fmt.Fprintf(&e.out, "    global.set $%s\n", e.layout.globalWAT[i.Name])
		e.loc.boxed[e.loc.varSlot(i.Name)] = true
		return
	}
	slot := e.loc.varSlot(i.Name)
	if e.loc.boxed[slot] {
		e.localGetSlot(slot)
		e.localSetSlot(mustSlot(e.loc, i.Dest))
		return
	}
	e.localGetSlot(slot)
	e.callHost("nil_cell_new")
	fmt.Fprintf(&e.out, "    local.set $%s\n", e.loc.watLocal("__spill"))
	e.storeSpillToSlot(mustSlot(e.loc, i.Dest))
	e.localGetSlot(mustSlot(e.loc, i.Dest))
	e.localSetSlot(slot)
	e.loc.boxed[slot] = true
}

func (e *watEmitter) emitAggregate(i mir.AggregateInst) {
	dest := mustSlot(e.loc, i.Dest)
	if i.Hash {
		if len(i.Elems)%2 != 0 {
			e.fail("wasm: hash literal has an odd number of elements")
			return
		}
		e.i32Const(int64(len(i.Elems) / 2))
		e.callHost("nil_map_new")
		e.localSetSlot(dest)
		for j := 0; j+1 < len(i.Elems); j += 2 {
			e.localGetSlot(dest)
			e.emitOperand(i.Elems[j])
			e.emitOperand(i.Elems[j+1])
			e.callHost("nil_map_set")
			e.drop()
		}
		return
	}
	e.i32Const(int64(len(i.Elems)))
	e.callHost("nil_array_new")
	e.localSetSlot(dest)
	for _, elem := range i.Elems {
		e.localGetSlot(dest)
		e.emitOperand(elem)
		e.callHost("nil_array_push")
		e.drop()
	}
}

func (e *watEmitter) emitSetIndex(i mir.SetIndexInst) {
	e.emitOperand(i.Container)
	e.emitOperand(i.Key)
	e.emitOperand(i.Value)
	e.callHost("nil_index_set")
	if i.Dest != nil {
		e.localSetSlot(mustSlot(e.loc, i.Dest))
	} else {
		e.drop()
	}
}

func (e *watEmitter) emitClosure(i mir.ClosureInst) {
	caps := e.loc.scratch("caps")
	e.i32Const(int64(len(i.Free)))
	e.callHost("nil_array_new")
	e.localSetSlot(caps)
	for _, free := range i.Free {
		e.localGetSlot(caps)
		e.emitOperand(free)
		e.callHost("nil_array_push")
		e.drop()
	}
	fnIdx, ok := e.layout.closureID(i.Fn)
	if !ok {
		e.fail("wasm: closure over undefined function %q", i.Fn)
		return
	}
	e.i32Const(int64(fnIdx))
	e.localGetSlot(caps)
	e.callHost("nil_closure_new")
	e.localSetSlot(mustSlot(e.loc, i.Dest))
}

func (e *watEmitter) emitArgsArray(args []mir.Operand) string {
	scratch := e.loc.scratch("args")
	e.i32Const(int64(len(args)))
	e.callHost("nil_array_new")
	e.localSetSlot(scratch)
	for _, arg := range args {
		e.localGetSlot(scratch)
		e.emitOperand(arg)
		e.callHost("nil_array_push")
		e.drop()
	}
	return scratch
}

func (e *watEmitter) emitCall(i mir.CallInst) {
	if fnIdx, ok := e.layout.funcIndex[i.Callee]; ok {
		fn := e.layout.prog.Functions[i.Callee]
		if e.layout.isClosure[i.Callee] {
			if len(fn.Free) > 0 {
				e.fail("wasm: direct call to closure %q with captured variables", i.Callee)
				return
			}
			e.i64Const(0)
		}
		for _, arg := range i.Args {
			e.emitOperand(arg)
		}
		fmt.Fprintf(&e.out, "    call $%s ;; funcidx %d\n", e.layout.watNames[i.Callee], fnIdx)
		e.finishCallValue(i.Dest)
		return
	}
	if !isKnownBuiltin(i.Callee) {
		e.fail("wasm: unimplemented builtin %q (experimental backend)", i.Callee)
		return
	}
	args := e.emitArgsArray(i.Args)
	off := e.layout.strings.intern(i.Callee)
	e.i32Const(int64(off))
	e.i32Const(int64(len(i.Callee)))
	e.localGetSlot(args)
	e.callHost("nil_builtin")
	e.finishCallValue(i.Dest)
}

func (e *watEmitter) emitCallValue(i mir.CallValueInst) {
	args := e.emitArgsArray(i.Args)
	e.emitOperand(i.Callee)
	e.localGetSlot(args)
	e.callHost("nil_call")
	e.finishCallValue(i.Dest)
}

func (e *watEmitter) finishCallValue(dest mir.Operand) {
	if dest != nil {
		e.localSetSlot(mustSlot(e.loc, dest))
	} else {
		e.drop()
	}
}

func (e *watEmitter) emitBinaryOp(i mir.BinaryOpInst) {
	name, ok := binaryHostOp(i.Op)
	if !ok {
		e.fail("wasm: unsupported binary operator %q", i.Op)
		return
	}
	e.emitOperand(i.Left)
	e.emitOperand(i.Right)
	e.callHost(name)
	e.localSetSlot(mustSlot(e.loc, i.Dest))
}

func (e *watEmitter) emitUnaryOp(i mir.UnaryOpInst) {
	name := "nil_not"
	if i.Op == "-" {
		name = "nil_neg"
	} else if i.Op != "!" {
		e.fail("wasm: unsupported unary operator %q", i.Op)
		return
	}
	e.emitOperand(i.Right)
	e.callHost(name)
	e.localSetSlot(mustSlot(e.loc, i.Dest))
}

func (e *watEmitter) emitOperand(op mir.Operand) {
	switch o := op.(type) {
	case mir.ConstOperand:
		e.emitConst(o.Value)
	case mir.VarOperand:
		if idx, ok := e.layout.closureID(o.Name); ok {
			e.i32Const(int64(idx))
			e.callHost("nil_function")
			return
		}
		if o.Name == "None" && !e.layout.globalSet[o.Name] {
			e.callHost("nil_none")
			return
		}
		slot := e.loc.varSlot(o.Name)
		if _, ok := e.loc.index[slot]; !ok {
			e.i64Const(0)
			return
		}
		e.localGetSlot(slot)
		if e.loc.boxed[slot] {
			e.callHost("nil_cell_get")
		}
	case mir.TempOperand:
		name := fmt.Sprintf("t_%d", o.ID)
		if _, ok := e.loc.index[name]; !ok {
			e.i64Const(0)
			return
		}
		e.localGetSlot(name)
	default:
		e.i64Const(0)
	}
}

// emitConst pushes a constant in the tagged-word ABI.
func (e *watEmitter) emitConst(value interface{}) {
	switch v := value.(type) {
	case int64:
		if word, ok := inlineInt(v); ok {
			e.i64Const(word)
		} else {
			e.i64Const(v)
			e.callHost("nil_int")
		}
	case int:
		if word, ok := inlineInt(int64(v)); ok {
			e.i64Const(word)
		} else {
			e.i64Const(int64(v))
			e.callHost("nil_int")
		}
	case float64:
		fmt.Fprintf(&e.out, "    f64.const %g\n", v)
		e.callHost("nil_float")
	case bool:
		if v {
			e.i64Const(tagTrue)
		} else {
			e.i64Const(tagFalse)
		}
	case string:
		off := e.layout.strings.intern(v)
		e.i32Const(int64(off))
		e.i32Const(int64(len(v)))
		e.callHost("nil_string")
	case nil:
		e.i64Const(tagNil)
	default:
		e.i64Const(tagNil)
	}
}

// inlineInt reports whether an integer can ride in the tagged word itself.
// This mirrors nil_int_new in runtime/core/src/value.c: the low three bits
// must be clear so the tag can occupy them.
func inlineInt(v int64) (int64, bool) {
	if v&tagMask != 0 {
		return 0, false
	}
	return v | tagInt, true
}

// binaryHostOp maps a MIR binary operator to the host call that implements it.
func binaryHostOp(op string) (string, bool) {
	switch op {
	case "+":
		return "nil_add", true
	case "-":
		return "nil_sub", true
	case "*":
		return "nil_mul", true
	case "/":
		return "nil_div", true
	case "%":
		return "nil_mod", true
	case "==":
		return "nil_eq", true
	case "!=":
		return "nil_ne", true
	case "<":
		return "nil_lt", true
	case "<=":
		return "nil_le", true
	case ">":
		return "nil_gt", true
	case ">=":
		return "nil_ge", true
	case "&&":
		return "nil_and", true
	case "||":
		return "nil_or", true
	case "[]", ".":
		return "nil_index_get", true
	default:
		return "", false
	}
}

// isKnownBuiltin reports whether the host runtime implements a builtin. A name
// outside this set fails compilation rather than emitting a call that would
// trap at run time.
func isKnownBuiltin(name string) bool {
	_, ok := knownBuiltins[name]
	return ok
}

var knownBuiltins = map[string]bool{
	"len": true, "first": true, "last": true, "rest": true,
	"push": true, "append": true, "reverse": true, "sort": true,
	"keys": true, "values": true, "hasKey": true, "indexOf": true, "set": true,
	"get": true, "substr": true, "str": true, "int": true, "type": true,
	"lower": true, "upper": true, "trim": true, "split": true, "join": true,
	"contains": true, "hasPrefix": true, "hasSuffix": true, "replace": true,
	"assert": true,
	"isNull": true, "isSome": true, "isNone": true, "isOk": true, "isErr": true,
	"unwrap": true, "unwrapOr": true, "errValue": true,
	"Some": true, "None": true, "Ok": true, "Err": true,
	"print": true, "println": true, "puts": true, "unreachable": true,
	"time": true, "random": true, "sleep": true,
	"signal": true, "sget": true, "sset": true, "sver": true, "cancel": true,
	"store": true, "store_get": true, "store_set": true,
	"reactiveArray": true, "ra_push": true, "ra_len": true,
	"ra_get": true, "ra_set": true, "batch_begin": true, "batch_end": true,
}

// watEscape renders a string for a WAT data segment.
func watEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 || c > 0x7e {
				fmt.Fprintf(&b, `\%.2x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// emitInvokeWAT renders the dispatcher a closure call re-enters through.
func emitInvokeWAT(layout *moduleLayout) string {
	var b strings.Builder
	b.WriteString("  (func $__nil_invoke (export \"__nil_invoke\") (param $fnid i32) (param $closure i64) (param $args i64) (result i64)\n")
	for i, name := range layout.userNames {
		fn := layout.prog.Functions[name]
		b.WriteString("    local.get $fnid\n")
		fmt.Fprintf(&b, "    i32.const %d\n", i)
		b.WriteString("    i32.eq\n")
		b.WriteString("    if (result i64)\n")
		if layout.isClosure[name] {
			b.WriteString("      local.get $closure\n")
		}
		for arg := range fn.Params {
			b.WriteString("      local.get $args\n")
			fmt.Fprintf(&b, "      i32.const %d\n", arg)
			b.WriteString("      call $__imp_nil_array_at\n")
		}
		fmt.Fprintf(&b, "      call $%s\n", layout.watNames[name])
		b.WriteString("    else\n")
	}
	b.WriteString("      i64.const 0 ;; unknown closure id\n")
	for range layout.userNames {
		b.WriteString("    end\n")
	}
	b.WriteString("  )\n\n")
	return b.String()
}

// CompileToBinary generates standard WebAssembly binary (.wasm).
func (c *Compiler) CompileToBinary(prog *mir.Program) ([]byte, error) {
	layout := newLayout(prog)
	var buf bytes.Buffer

	buf.Write([]byte{0x00, 0x61, 0x73, 0x6d})
	buf.Write([]byte{0x01, 0x00, 0x00, 0x00})

	// Type section.
	typeSec := encodeSection(1, func(b *bytes.Buffer) {
		writeVarUint(b, uint64(len(layout.types)))
		for _, t := range layout.types {
			b.WriteByte(0x60)
			writeVarUint(b, uint64(len(t.params)))
			b.Write(t.params)
			writeVarUint(b, uint64(len(t.results)))
			b.Write(t.results)
		}
	})
	buf.Write(typeSec)

	// Import section.
	importSec := encodeSection(2, func(b *bytes.Buffer) {
		writeVarUint(b, uint64(len(wasmImports)))
		for i, imp := range wasmImports {
			writeString(b, "env")
			writeString(b, imp.name)
			b.WriteByte(0x00)
			if i == 0 {
				writeVarUint(b, 0)
			} else {
				writeVarUint(b, uint64(layout.importType[i-1]))
			}
		}
	})
	buf.Write(importSec)

	// Function section.
	funcSec := encodeSection(3, func(b *bytes.Buffer) {
		writeVarUint(b, uint64(len(layout.userNames)+boolInt(prog.Main != nil)+2))
		for _, name := range layout.userNames {
			writeVarUint(b, uint64(layout.typeOf(name)))
		}
		if prog.Main != nil {
			writeVarUint(b, uint64(layout.mainType))
		}
		writeVarUint(b, uint64(layout.invokeType))
		writeVarUint(b, uint64(layout.abiType))
	})
	buf.Write(funcSec)

	// Memory section.
	memorySec := encodeSection(5, func(b *bytes.Buffer) {
		writeVarUint(b, 1)
		b.WriteByte(0x00)
		writeVarUint(b, uint64(layout.initialPages))
	})
	buf.Write(memorySec)

	// Global section: user globals, the call-depth counter, then the
	// immutable header-address global.
	globalSec := encodeSection(6, func(b *bytes.Buffer) {
		writeVarUint(b, uint64(len(layout.globals)+2))
		for range layout.globals {
			b.WriteByte(vtI64)
			b.WriteByte(0x01)
			b.WriteByte(opI64Const)
			writeVarInt(b, 0)
			b.WriteByte(opEnd)
		}
		b.WriteByte(vtI64)
		b.WriteByte(0x01)
		b.WriteByte(opI64Const)
		writeVarInt(b, 0)
		b.WriteByte(opEnd)
		b.WriteByte(vtI32)
		b.WriteByte(0x00)
		b.WriteByte(opI32Const)
		writeVarInt(b, int64(layout.hdrAddr))
		b.WriteByte(opEnd)
	})
	buf.Write(globalSec)

	// Export section. Globals are exported so the host GC can read them
	// as roots; __nil_hdr locates the allocator header.
	exportSec := encodeSection(7, func(b *bytes.Buffer) {
		count := 3 + boolInt(prog.Main != nil) + len(layout.globals) + 2
		writeVarUint(b, uint64(count))
		writeString(b, "memory")
		b.WriteByte(0x02)
		writeVarUint(b, 0)
		if prog.Main != nil {
			writeString(b, "main")
			b.WriteByte(0x00)
			writeVarUint(b, uint64(layout.mainIndex))
		}
		writeString(b, "__nil_invoke")
		b.WriteByte(0x00)
		writeVarUint(b, uint64(layout.invokeIdx))
		writeString(b, "__nil_abi")
		b.WriteByte(0x00)
		writeVarUint(b, uint64(layout.abiIdx))
		for i := range layout.globals {
			writeString(b, fmt.Sprintf("__nil_g%d", i))
			b.WriteByte(0x03)
			writeVarUint(b, uint64(i))
		}
		writeString(b, "__nil_depth")
		b.WriteByte(0x03)
		writeVarUint(b, uint64(layout.depthGlobal))
		writeString(b, "__nil_hdr")
		b.WriteByte(0x03)
		writeVarUint(b, uint64(layout.hdrGlobal))
	})
	buf.Write(exportSec)

	// Code section.
	var bodies bytes.Buffer
	for _, name := range layout.userNames {
		if err := emitFuncBody(&bodies, layout.prog.Functions[name], layout, layout.isClosure[name]); err != nil {
			return nil, err
		}
	}
	if prog.Main != nil {
		if err := emitFuncBody(&bodies, prog.Main, layout, false); err != nil {
			return nil, err
		}
	}
	bodies.Write(emitInvokeBody(layout))
	bodies.Write(emitABIBody())
	codeSec := encodeSection(10, func(b *bytes.Buffer) {
		writeVarUint(b, uint64(len(layout.userNames)+boolInt(prog.Main != nil)+2))
		b.Write(bodies.Bytes())
	})
	buf.Write(codeSec)

	// Data section: string literals at 0, then the allocator header block.
	dataSec := encodeSection(11, func(b *bytes.Buffer) {
		segments := 1
		if len(layout.strings.bytes) > 0 {
			segments++
		}
		writeVarUint(b, uint64(segments))
		if len(layout.strings.bytes) > 0 {
			b.WriteByte(0x00)
			b.WriteByte(opI32Const)
			writeVarInt(b, 0)
			b.WriteByte(opEnd)
			writeVarUint(b, uint64(len(layout.strings.bytes)))
			b.Write(layout.strings.bytes)
		}
		header := layout.headerInitBytes()
		b.WriteByte(0x00)
		b.WriteByte(opI32Const)
		writeVarInt(b, int64(layout.hdrAddr))
		b.WriteByte(opEnd)
		writeVarUint(b, uint64(len(header)))
		b.Write(header)
	})
	buf.Write(dataSec)

	return buf.Bytes(), nil
}

// emitFuncBody writes one code entry: locals followed by the body and end.
func emitFuncBody(b *bytes.Buffer, fn *mir.Function, layout *moduleLayout, closure bool) error {
	loc := newLocals(closure)
	loc.allocate(fn)
	e := &binEmitter{
		layout: layout,
		loc:    loc,
	}
	if len(fn.Blocks) > 0 {
		e.emitBody(fn)
		if e.err != nil {
			return e.err
		}
	}
	var body bytes.Buffer
	if n := loc.count(); n > 0 {
		writeVarUint(&body, 1)
		writeVarUint(&body, uint64(n))
		body.WriteByte(vtI64)
	} else {
		writeVarUint(&body, 0)
	}
	body.Write(e.out.Bytes())
	writeVarInt(&body, 0)
	body.WriteByte(opEnd)

	writeVarUint(b, uint64(body.Len()))
	b.Write(body.Bytes())
	return nil
}

// emitABIBody writes the __nil_abi function: (func (result i32) i32.const N).
func emitABIBody() []byte {
	var body bytes.Buffer
	writeVarUint(&body, 0) // no locals
	body.WriteByte(opI32Const)
	writeVarInt(&body, wasmHostABIVersion)
	body.WriteByte(opEnd)
	var out bytes.Buffer
	writeVarUint(&out, uint64(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

// emitInvokeBody writes the closure dispatcher.
func emitInvokeBody(layout *moduleLayout) []byte {
	var body bytes.Buffer
	writeVarUint(&body, 0) // no locals; params are 0,1,2
	for i, name := range layout.userNames {
		fn := layout.prog.Functions[name]
		body.WriteByte(opLocalGet)
		writeVarUint(&body, 0)
		body.WriteByte(opI32Const)
		writeVarInt(&body, int64(i))
		body.WriteByte(opI32Eq)
		body.WriteByte(opIf)
		body.WriteByte(vtI64)
		if layout.isClosure[name] {
			body.WriteByte(opLocalGet)
			writeVarUint(&body, 1)
		}
		for arg := range fn.Params {
			body.WriteByte(opLocalGet)
			writeVarUint(&body, 2)
			body.WriteByte(opI32Const)
			writeVarInt(&body, int64(arg))
			body.WriteByte(opCall)
			writeVarUint(&body, uint64(importIndex("nil_array_at")))
		}
		body.WriteByte(opCall)
		writeVarUint(&body, uint64(layout.funcIndex[name]))
		body.WriteByte(opElse)
	}
	body.WriteByte(opI64Const)
	writeVarInt(&body, 0)
	for range layout.userNames {
		body.WriteByte(opEnd)
	}
	body.WriteByte(opEnd)

	var out bytes.Buffer
	writeVarUint(&out, uint64(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

// binEmitter mirrors watEmitter into opcodes.
type binEmitter struct {
	layout *moduleLayout
	loc    *locals
	out    bytes.Buffer
	err    error
}

func (e *binEmitter) fail(format string, args ...interface{}) {
	if e.err == nil {
		e.err = fmt.Errorf(format, args...)
	}
}

func (e *binEmitter) callHost(name string) {
	e.out.WriteByte(opCall)
	writeVarUint(&e.out, uint64(importIndex(name)))
}

func (e *binEmitter) callUser(name string) {
	e.out.WriteByte(opCall)
	writeVarUint(&e.out, uint64(e.layout.funcIndex[name]))
}

func (e *binEmitter) i32Const(v int64) {
	e.out.WriteByte(opI32Const)
	writeVarInt(&e.out, v)
}

func (e *binEmitter) i64Const(v int64) {
	e.out.WriteByte(opI64Const)
	writeVarInt(&e.out, v)
}

func (e *binEmitter) fpIndex() uint64 { return uint64(e.loc.index["__fp"]) }
func (e *binEmitter) spillIndex() uint64 {
	return uint64(e.loc.index["__spill"])
}

// Locals live in call-frame slots in linear memory (see emitFrameAlloc);
// these are the binary mirrors of the WAT helpers.
func (e *binEmitter) localGet(slot string) {
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, e.fpIndex())
	e.i64Const(int64(e.loc.index[slot] * 8))
	e.out.WriteByte(opI64Add)
	e.out.WriteByte(opI32WrapI64)
	e.out.WriteByte(opI64Load)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)
}

func (e *binEmitter) localSet(slot string) {
	e.out.WriteByte(opLocalSet)
	writeVarUint(&e.out, e.spillIndex())
	e.storeSpillToSlot(slot)
}

func (e *binEmitter) storeSpillToSlot(slot string) {
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, e.fpIndex())
	e.i64Const(int64(e.loc.index[slot] * 8))
	e.out.WriteByte(opI64Add)
	e.out.WriteByte(opI32WrapI64)
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, e.spillIndex())
	e.out.WriteByte(opI64Store)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)
}

func (e *binEmitter) drop() { e.out.WriteByte(opDrop) }

func (e *binEmitter) emitCond(op mir.Operand) {
	e.emitOperand(op)
	e.callHost("nil_truthy")
}

func (e *binEmitter) emitDepthGuard() {
	e.out.WriteByte(opGlobalGet)
	writeVarUint(&e.out, uint64(e.layout.depthGlobal))
	e.i64Const(1)
	e.out.WriteByte(opI64Add)
	e.out.WriteByte(opGlobalSet)
	writeVarUint(&e.out, uint64(e.layout.depthGlobal))
	e.out.WriteByte(opGlobalGet)
	writeVarUint(&e.out, uint64(e.layout.depthGlobal))
	e.i64Const(wasmMaxCallDepth)
	e.out.WriteByte(opI64GtS)
	e.out.WriteByte(opIf)
	e.out.WriteByte(btEmpty)
	e.i32Const(int64(e.layout.depthMsgOff))
	e.i32Const(int64(len(depthExceededText)))
	e.callHost("nil_panic")
	e.out.WriteByte(opUnreachable)
	e.out.WriteByte(opEnd)
}

func (e *binEmitter) emitDepthDecrement() {
	e.out.WriteByte(opGlobalGet)
	writeVarUint(&e.out, uint64(e.layout.depthGlobal))
	e.i64Const(1)
	e.out.WriteByte(opI64Sub)
	e.out.WriteByte(opGlobalSet)
	writeVarUint(&e.out, uint64(e.layout.depthGlobal))
}

// emitFrameAlloc is the binary mirror of watEmitter.emitFrameAlloc.
func (e *binEmitter) emitFrameAlloc() {
	slots := len(e.loc.index)
	hdr := e.layout.hdrAddr
	frameIdx := uint64(e.loc.index["__frame"])
	fpIdx := e.fpIndex()
	loadI64At := func(addr uint32) {
		e.i32Const(int64(addr))
		e.out.WriteByte(opI32Load)
		writeVarUint(&e.out, 2)
		writeVarUint(&e.out, 0)
		e.out.WriteByte(opI64ExtendI32U)
	}
	storeAtFramePlus := func(offset int64, value func()) {
		e.out.WriteByte(opLocalGet)
		writeVarUint(&e.out, frameIdx)
		if offset != 0 {
			e.i64Const(offset)
			e.out.WriteByte(opI64Add)
		}
		e.out.WriteByte(opI32WrapI64)
		value()
		e.out.WriteByte(opI64Store)
		writeVarUint(&e.out, 3)
		writeVarUint(&e.out, 0)
	}

	loadI64At(hdr + hdrFrameBump)
	e.out.WriteByte(opLocalSet)
	writeVarUint(&e.out, frameIdx)

	// Bounds check: the frame must fit before the region limit.
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, frameIdx)
	e.i64Const(int64(16 + slots*8))
	e.out.WriteByte(opI64Add)
	e.i32Const(int64(hdr + hdrFrameLimit))
	e.out.WriteByte(opI32Load)
	writeVarUint(&e.out, 2)
	writeVarUint(&e.out, 0)
	e.out.WriteByte(opI64ExtendI32U)
	e.out.WriteByte(opI64GtS)
	e.out.WriteByte(opIf)
	e.out.WriteByte(btEmpty)
	e.i32Const(int64(e.layout.frameMsgOff))
	e.i32Const(int64(len("frame stack overflow")))
	e.callHost("nil_panic")
	e.out.WriteByte(opUnreachable)
	e.out.WriteByte(opEnd)

	storeAtFramePlus(0, func() { loadI64At(hdr + hdrStackTop) })
	storeAtFramePlus(8, func() { e.i64Const(int64(slots)) })

	// zero slots
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, frameIdx)
	e.i64Const(16)
	e.out.WriteByte(opI64Add)
	e.out.WriteByte(opI32WrapI64)
	e.i32Const(0)
	e.i32Const(int64(slots * 8))
	e.out.WriteByte(0xfc)
	e.out.WriteByte(0x0b)
	e.out.WriteByte(0x00)

	// frameBump = frame + 16 + slots*8
	e.i32Const(int64(hdr + hdrFrameBump))
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, frameIdx)
	e.i64Const(int64(16 + slots*8))
	e.out.WriteByte(opI64Add)
	e.out.WriteByte(opI64Store)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)

	// stackTop = frame
	e.i32Const(int64(hdr + hdrStackTop))
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, frameIdx)
	e.out.WriteByte(opI64Store)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)

	// fp = frame + 16
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, frameIdx)
	e.i64Const(16)
	e.out.WriteByte(opI64Add)
	e.out.WriteByte(opLocalSet)
	writeVarUint(&e.out, fpIdx)

	// mirror parameters (param locals are slots 0..params-1)
	for idx := 0; idx < e.loc.params; idx++ {
		e.out.WriteByte(opLocalGet)
		writeVarUint(&e.out, fpIdx)
		e.i64Const(int64(idx * 8))
		e.out.WriteByte(opI64Add)
		e.out.WriteByte(opI32WrapI64)
		e.out.WriteByte(opLocalGet)
		writeVarUint(&e.out, uint64(idx))
		e.out.WriteByte(opI64Store)
		writeVarUint(&e.out, 3)
		writeVarUint(&e.out, 0)
	}
}

// emitFramePop is the binary mirror of watEmitter.emitFramePop.
func (e *binEmitter) emitFramePop() {
	hdr := e.layout.hdrAddr
	fpIdx := e.fpIndex()
	// stackTop = savedFP
	e.i32Const(int64(hdr + hdrStackTop))
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, fpIdx)
	e.i64Const(16)
	e.out.WriteByte(opI64Sub)
	e.out.WriteByte(opI32WrapI64)
	e.out.WriteByte(opI64Load)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)
	e.out.WriteByte(opI64Store)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)
	// frameBump = fp - 16
	e.i32Const(int64(hdr + hdrFrameBump))
	e.out.WriteByte(opLocalGet)
	writeVarUint(&e.out, fpIdx)
	e.i64Const(16)
	e.out.WriteByte(opI64Sub)
	e.out.WriteByte(opI64Store)
	writeVarUint(&e.out, 3)
	writeVarUint(&e.out, 0)
}

func (e *binEmitter) emitBody(fn *mir.Function) {
	e.emitDepthGuard()
	e.emitFrameAlloc()
	pc := e.loc.pc()
	index := make(map[string]int, len(fn.Blocks))
	for i, bb := range fn.Blocks {
		index[bb.ID] = i
	}
	e.i64Const(0)
	e.localSet(pc)
	e.out.WriteByte(opLoop)
	e.out.WriteByte(btEmpty)
	e.callHost("nil_gc_point")
	e.out.WriteByte(opBlock)
	e.out.WriteByte(btEmpty)
	for i, bb := range fn.Blocks {
		e.localGet(pc)
		e.i64Const(int64(i))
		e.out.WriteByte(opI64Eq)
		e.out.WriteByte(opIf)
		e.out.WriteByte(btEmpty)
		e.emitInstructions(bb)
		e.emitTerminator(fn, i, index, pc)
		e.out.WriteByte(opEnd)
	}
	e.out.WriteByte(opBr)
	writeVarUint(&e.out, 1) // $exit
	e.out.WriteByte(opEnd)
	e.out.WriteByte(opEnd)
	// Falling out of the dispatch loop is a return of the caller's zero.
	e.emitFramePop()
	e.emitDepthDecrement()
}

func (e *binEmitter) emitTerminator(fn *mir.Function, position int, index map[string]int, pc string) {
	setPC := func(block string) {
		target, ok := index[block]
		if !ok {
			e.fail("wasm: jump to unknown block %q", block)
			return
		}
		e.i64Const(int64(target))
		e.localSet(pc)
	}
	switch term := fn.Blocks[position].Terminator.(type) {
	case mir.ReturnTerminator:
		e.emitFramePop()
		e.emitDepthDecrement()
		if term.Value != nil {
			e.emitOperand(term.Value)
		} else {
			e.i64Const(0)
		}
		e.out.WriteByte(opReturn)
	case mir.JumpTerminator:
		setPC(term.Target)
		e.out.WriteByte(opBr)
		writeVarUint(&e.out, 2) // $dispatch
	case mir.BranchTerminator:
		e.emitCond(term.Cond)
		e.out.WriteByte(opI32WrapI64)
		e.out.WriteByte(opIf)
		e.out.WriteByte(btEmpty)
		setPC(term.TrueTarget)
		e.out.WriteByte(opElse)
		setPC(term.FalseTarget)
		e.out.WriteByte(opEnd)
		e.out.WriteByte(opBr)
		writeVarUint(&e.out, 2)
	default:
		if position+1 < len(fn.Blocks) {
			e.i64Const(int64(position + 1))
			e.localSet(pc)
			e.out.WriteByte(opBr)
			writeVarUint(&e.out, 2)
		} else {
			e.out.WriteByte(opBr)
			writeVarUint(&e.out, 1)
		}
	}
}

func (e *binEmitter) emitInstructions(bb *mir.BasicBlock) {
	if bb == nil {
		return
	}
	for _, inst := range bb.Instructions {
		e.emitInstruction(inst)
	}
}

func (e *binEmitter) emitInstruction(inst mir.Instruction) {
	switch i := inst.(type) {
	case mir.StoreVarInst:
		e.emitStoreVar(i)
	case mir.LoadVarInst:
		e.emitLoadVar(i)
	case mir.AssignInst:
		e.emitOperand(i.Src)
		e.localSet(mustSlot(e.loc, i.Dest))
	case mir.BinaryOpInst:
		e.emitBinaryOp(i)
	case mir.UnaryOpInst:
		e.emitUnaryOp(i)
	case mir.SelectInst:
		e.emitCond(i.Cond)
		e.out.WriteByte(opI32WrapI64)
		e.out.WriteByte(opIf)
		e.out.WriteByte(vtI64)
		e.emitOperand(i.True)
		e.out.WriteByte(opElse)
		e.emitOperand(i.False)
		e.out.WriteByte(opEnd)
		e.localSet(mustSlot(e.loc, i.Dest))
	case mir.CallInst:
		e.emitCall(i)
	case mir.CallValueInst:
		e.emitCallValue(i)
	case mir.AggregateInst:
		e.emitAggregate(i)
	case mir.SetIndexInst:
		e.emitSetIndex(i)
	case mir.LoadFreeInst:
		if !e.loc.closure {
			e.fail("wasm: getfree in a function with no closure")
			return
		}
		e.localGet("p___closure")
		e.i32Const(int64(i.Index))
		e.callHost("nil_closure_get")
		e.localSet(mustSlot(e.loc, i.Dest))
	case mir.StoreFreeInst:
		if !e.loc.closure {
			e.fail("wasm: setfree in a function with no closure")
			return
		}
		e.localGet("p___closure")
		e.i32Const(int64(i.Index))
		e.emitOperand(i.Src)
		e.callHost("nil_closure_set")
		e.drop()
	case mir.LoadFreeCellInst:
		if !e.loc.closure {
			e.fail("wasm: getfreecell in a function with no closure")
			return
		}
		e.localGet("p___closure")
		e.i32Const(int64(i.Index))
		e.callHost("nil_closure_cell")
		e.localSet(mustSlot(e.loc, i.Dest))
	case mir.BoxLocalInst:
		e.emitBoxLocal(i)
	case mir.ClosureInst:
		e.emitClosure(i)
	case mir.TaskInst:
		e.emitOperand(i.Closure)
		e.callHost("nil_task_new")
		e.localSet(mustSlot(e.loc, i.Dest))
	case mir.AwaitInst:
		e.emitOperand(i.Future)
		e.callHost("nil_await")
		e.localSet(mustSlot(e.loc, i.Dest))
	default:
		e.fail("wasm: unsupported MIR instruction %T (experimental backend)", inst)
	}
}

func (e *binEmitter) emitLoadVar(i mir.LoadVarInst) {
	if !i.Local && e.layout.boxedGlobals[i.Name] {
		e.out.WriteByte(opGlobalGet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		e.callHost("nil_cell_get")
		e.localSet(mustSlot(e.loc, i.Dest))
		return
	}
	if !i.Local && e.layout.globalSet[i.Name] {
		e.out.WriteByte(opGlobalGet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		e.localSet(mustSlot(e.loc, i.Dest))
		return
	}
	slot := e.loc.varSlot(i.Name)
	if _, ok := e.loc.index[slot]; !ok {
		if i.Name == "None" {
			e.callHost("nil_none")
			e.localSet(mustSlot(e.loc, i.Dest))
			return
		}
		e.i64Const(0)
		e.localSet(mustSlot(e.loc, i.Dest))
		return
	}
	e.localGet(slot)
	if e.loc.boxed[slot] {
		e.callHost("nil_cell_get")
	}
	e.localSet(mustSlot(e.loc, i.Dest))
}

func (e *binEmitter) emitStoreVar(i mir.StoreVarInst) {
	if !i.Local && e.layout.boxedGlobals[i.Name] {
		e.out.WriteByte(opGlobalGet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		e.emitOperand(i.Src)
		e.callHost("nil_cell_set")
		e.out.WriteByte(opGlobalSet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		return
	}
	if !i.Local && e.layout.globalSet[i.Name] {
		e.emitOperand(i.Src)
		e.out.WriteByte(opGlobalSet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		return
	}
	slot := e.loc.varSlot(i.Name)
	if _, ok := e.loc.index[slot]; !ok {
		e.loc.index[slot] = len(e.loc.index)
	}
	if e.loc.boxed[slot] {
		e.localGet(slot)
		e.emitOperand(i.Src)
		e.callHost("nil_cell_set")
		e.drop()
		return
	}
	e.emitOperand(i.Src)
	e.localSet(slot)
}

func (e *binEmitter) emitBoxLocal(i mir.BoxLocalInst) {
	if e.layout.boxedGlobals[i.Name] && e.loc.boxed[e.loc.varSlot(i.Name)] {
		e.out.WriteByte(opGlobalGet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		e.out.WriteByte(opLocalSet)
		writeVarUint(&e.out, e.spillIndex())
		e.storeSpillToSlot(mustSlot(e.loc, i.Dest))
		return
	}
	if e.layout.boxedGlobals[i.Name] {
		e.out.WriteByte(opGlobalGet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		e.callHost("nil_cell_new")
		e.out.WriteByte(opLocalSet)
		writeVarUint(&e.out, e.spillIndex())
		e.storeSpillToSlot(mustSlot(e.loc, i.Dest))
		e.localGet(mustSlot(e.loc, i.Dest))
		e.out.WriteByte(opGlobalSet)
		writeVarUint(&e.out, uint64(e.layout.globalIdx[i.Name]))
		e.loc.boxed[e.loc.varSlot(i.Name)] = true
		return
	}
	slot := e.loc.varSlot(i.Name)
	dest := mustSlot(e.loc, i.Dest)
	if e.loc.boxed[slot] {
		e.localGet(slot)
		e.localSet(dest)
		return
	}
	e.localGet(slot)
	e.callHost("nil_cell_new")
	e.out.WriteByte(opLocalSet)
	writeVarUint(&e.out, e.spillIndex())
	e.storeSpillToSlot(dest)
	e.localGet(dest)
	e.localSet(slot)
	e.loc.boxed[slot] = true
}

func (e *binEmitter) emitAggregate(i mir.AggregateInst) {
	dest := mustSlot(e.loc, i.Dest)
	if i.Hash {
		if len(i.Elems)%2 != 0 {
			e.fail("wasm: hash literal has an odd number of elements")
			return
		}
		e.i32Const(int64(len(i.Elems) / 2))
		e.callHost("nil_map_new")
		e.localSet(dest)
		for j := 0; j+1 < len(i.Elems); j += 2 {
			e.localGet(dest)
			e.emitOperand(i.Elems[j])
			e.emitOperand(i.Elems[j+1])
			e.callHost("nil_map_set")
			e.drop()
		}
		return
	}
	e.i32Const(int64(len(i.Elems)))
	e.callHost("nil_array_new")
	e.localSet(dest)
	for _, elem := range i.Elems {
		e.localGet(dest)
		e.emitOperand(elem)
		e.callHost("nil_array_push")
		e.drop()
	}
}

func (e *binEmitter) emitSetIndex(i mir.SetIndexInst) {
	e.emitOperand(i.Container)
	e.emitOperand(i.Key)
	e.emitOperand(i.Value)
	e.callHost("nil_index_set")
	if i.Dest != nil {
		e.localSet(mustSlot(e.loc, i.Dest))
	} else {
		e.drop()
	}
}

func (e *binEmitter) emitClosure(i mir.ClosureInst) {
	caps := e.loc.scratch("caps")
	e.i32Const(int64(len(i.Free)))
	e.callHost("nil_array_new")
	e.localSet(caps)
	for _, free := range i.Free {
		e.localGet(caps)
		e.emitOperand(free)
		e.callHost("nil_array_push")
		e.drop()
	}
	fnIdx, ok := e.layout.closureID(i.Fn)
	if !ok {
		e.fail("wasm: closure over undefined function %q", i.Fn)
		return
	}
	e.i32Const(int64(fnIdx))
	e.localGet(caps)
	e.callHost("nil_closure_new")
	e.localSet(mustSlot(e.loc, i.Dest))
}

func (e *binEmitter) emitArgsArray(args []mir.Operand) string {
	scratch := e.loc.scratch("args")
	e.i32Const(int64(len(args)))
	e.callHost("nil_array_new")
	e.localSet(scratch)
	for _, arg := range args {
		e.localGet(scratch)
		e.emitOperand(arg)
		e.callHost("nil_array_push")
		e.drop()
	}
	return scratch
}

func (e *binEmitter) emitCall(i mir.CallInst) {
	if _, ok := e.layout.funcIndex[i.Callee]; ok {
		fn := e.layout.prog.Functions[i.Callee]
		if e.layout.isClosure[i.Callee] {
			if len(fn.Free) > 0 {
				e.fail("wasm: direct call to closure %q with captured variables", i.Callee)
				return
			}
			e.i64Const(0)
		}
		for _, arg := range i.Args {
			e.emitOperand(arg)
		}
		e.callUser(i.Callee)
		e.finishCallValue(i.Dest)
		return
	}
	if !isKnownBuiltin(i.Callee) {
		e.fail("wasm: unimplemented builtin %q (experimental backend)", i.Callee)
		return
	}
	args := e.emitArgsArray(i.Args)
	off := e.layout.strings.intern(i.Callee)
	e.i32Const(int64(off))
	e.i32Const(int64(len(i.Callee)))
	e.localGet(args)
	e.callHost("nil_builtin")
	e.finishCallValue(i.Dest)
}

func (e *binEmitter) emitCallValue(i mir.CallValueInst) {
	args := e.emitArgsArray(i.Args)
	e.emitOperand(i.Callee)
	e.localGet(args)
	e.callHost("nil_call")
	e.finishCallValue(i.Dest)
}

func (e *binEmitter) finishCallValue(dest mir.Operand) {
	if dest != nil {
		e.localSet(mustSlot(e.loc, dest))
	} else {
		e.drop()
	}
}

func (e *binEmitter) emitBinaryOp(i mir.BinaryOpInst) {
	name, ok := binaryHostOp(i.Op)
	if !ok {
		e.fail("wasm: unsupported binary operator %q", i.Op)
		return
	}
	e.emitOperand(i.Left)
	e.emitOperand(i.Right)
	e.callHost(name)
	e.localSet(mustSlot(e.loc, i.Dest))
}

func (e *binEmitter) emitUnaryOp(i mir.UnaryOpInst) {
	name := "nil_not"
	if i.Op == "-" {
		name = "nil_neg"
	} else if i.Op != "!" {
		e.fail("wasm: unsupported unary operator %q", i.Op)
		return
	}
	e.emitOperand(i.Right)
	e.callHost(name)
	e.localSet(mustSlot(e.loc, i.Dest))
}

func (e *binEmitter) emitOperand(op mir.Operand) {
	switch o := op.(type) {
	case mir.ConstOperand:
		e.emitConst(o.Value)
	case mir.VarOperand:
		if idx, ok := e.layout.closureID(o.Name); ok {
			e.i32Const(int64(idx))
			e.callHost("nil_function")
			return
		}
		if o.Name == "None" && !e.layout.globalSet[o.Name] {
			e.callHost("nil_none")
			return
		}
		slot := e.loc.varSlot(o.Name)
		if _, ok := e.loc.index[slot]; !ok {
			e.i64Const(0)
			return
		}
		e.localGet(slot)
		if e.loc.boxed[slot] {
			e.callHost("nil_cell_get")
		}
	case mir.TempOperand:
		name := fmt.Sprintf("t_%d", o.ID)
		if _, ok := e.loc.index[name]; !ok {
			e.i64Const(0)
			return
		}
		e.localGet(name)
	default:
		e.i64Const(0)
	}
}

func (e *binEmitter) emitConst(value interface{}) {
	switch v := value.(type) {
	case int64:
		if word, ok := inlineInt(v); ok {
			e.i64Const(word)
		} else {
			e.i64Const(v)
			e.callHost("nil_int")
		}
	case int:
		if word, ok := inlineInt(int64(v)); ok {
			e.i64Const(word)
		} else {
			e.i64Const(int64(v))
			e.callHost("nil_int")
		}
	case float64:
		e.out.WriteByte(opF64Const)
		var scratch [8]byte
		binary.LittleEndian.PutUint64(scratch[:], math.Float64bits(v))
		e.out.Write(scratch[:])
		e.callHost("nil_float")
	case bool:
		if v {
			e.i64Const(tagTrue)
		} else {
			e.i64Const(tagFalse)
		}
	case string:
		off := e.layout.strings.intern(v)
		e.i32Const(int64(off))
		e.i32Const(int64(len(v)))
		e.callHost("nil_string")
	case nil:
		e.i64Const(tagNil)
	default:
		e.i64Const(tagNil)
	}
}

func encodeSection(id byte, writeContent func(b *bytes.Buffer)) []byte {
	var content bytes.Buffer
	writeContent(&content)

	var sec bytes.Buffer
	sec.WriteByte(id)
	writeVarUint(&sec, uint64(content.Len()))
	sec.Write(content.Bytes())
	return sec.Bytes()
}

func writeVarUint(b *bytes.Buffer, val uint64) {
	for {
		bByte := byte(val & 0x7F)
		val >>= 7
		if val != 0 {
			bByte |= 0x80
		}
		b.WriteByte(bByte)
		if val == 0 {
			break
		}
	}
}

func writeVarInt(b *bytes.Buffer, val int64) {
	more := true
	for more {
		bByte := byte(val & 0x7F)
		val >>= 7
		sign := bByte & 0x40
		if (val == 0 && sign == 0) || (val == -1 && sign != 0) {
			more = false
		} else {
			bByte |= 0x80
		}
		b.WriteByte(bByte)
	}
}

func writeString(b *bytes.Buffer, s string) {
	writeVarUint(b, uint64(len(s)))
	b.WriteString(s)
}

func (c *Compiler) Compile(prog *mir.Program) (*WasmModule, error) {
	wat, err := c.CompileToWAT(prog)
	if err != nil {
		return nil, err
	}
	bin, err := c.CompileToBinary(prog)
	if err != nil {
		return nil, err
	}
	return &WasmModule{
		WAT:    wat,
		Binary: bin,
	}, nil
}
