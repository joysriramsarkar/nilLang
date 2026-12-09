package mir

import (
	"fmt"

	"github.com/joysriramsarkar/nilLang/compiler/hir"
)

// lowerClosure lowers an anonymous function or a nested named function.
//
// MIR has no closure-creation instruction, so a function value was previously
// either refused or, before that, emitted as a name with nothing behind it. A
// closure is now created explicitly: its captured values are evaluated in the
// enclosing function and passed to OpClosure, and reads in the body become
// OpGetFree.
//
// Captures are by value. A closure that writes one of them is refused rather
// than silently mutating a copy; mutable capture needs shared cells and is the
// next step.
func (l *Lowerer) lowerClosure(e *hir.FnLit) Operand {
	fnName := e.Name
	if fnName == "" {
		fnName = fmt.Sprintf("fn_anon_%d", l.tempCounter)
		l.tempCounter++
	} else if _, taken := l.currentProg.Functions[fnName]; taken {
		fnName = fmt.Sprintf("%s$%d", fnName, l.tempCounter)
		l.tempCounter++
	}

	captures, captureNames, freeIdx, refused := l.captureFor(e.Params, e.Body)
	if refused != "" {
		l.currentProg.NoteUnsupported(refused)
		return ConstOperand{Value: nil}
	}

	fn := &Function{
		Name:   fnName,
		Params: e.Params,
		Blocks: []*BasicBlock{},
		Free:   captureNames,
		IsPure: e.IsPure,
	}
	l.currentProg.Functions[fnName] = fn
	if l.closureFns == nil {
		l.closureFns = make(map[string]bool)
	}
	l.closureFns[fnName] = true
	l.lowerClosureBody(fn, e.Params, e.Body, freeIdx)

	dest := l.newTemp()
	l.emit(ClosureInst{Dest: dest, Fn: fnName, Free: captures})

	if e.Name != "" {
		// A nested named function is a local binding holding the closure. Binding
		// it here is what makes a later call go through CallValueInst instead of
		// a direct call to a function with the captured ABI — the direct call
		// passed one argument where the closure expects closure+args+count.
		declared := l.declare(e.Name)
		l.emit(StoreVarInst{Name: declared, Src: dest, Local: l.localScope()})
	}
	return dest
}

// lowerTask lowers `task { ... }` into a closure plus OpTask.
func (l *Lowerer) lowerTask(e *hir.TaskExpr) Operand {
	fnName := fmt.Sprintf("task_anon_%d", l.tempCounter)
	l.tempCounter++

	captures, captureNames, freeIdx, refused := l.captureFor(nil, e.Body)
	if refused != "" {
		l.currentProg.NoteUnsupported(refused)
		return ConstOperand{Value: nil}
	}

	fn := &Function{
		Name:   fnName,
		Params: []string{},
		Blocks: []*BasicBlock{},
		Free:   captureNames,
	}
	l.currentProg.Functions[fnName] = fn
	if l.closureFns == nil {
		l.closureFns = make(map[string]bool)
	}
	l.closureFns[fnName] = true
	l.lowerClosureBody(fn, nil, e.Body, freeIdx)

	closure := l.newTemp()
	l.emit(ClosureInst{Dest: closure, Fn: fnName, Free: captures})

	dest := l.newTemp()
	l.emit(TaskInst{Dest: dest, Closure: closure})
	return dest
}

// captureFor evaluates the values a closure captures and returns their free
// indices. A name that resolves to neither an enclosing local nor a free
// variable of the enclosing closure is global, and is read directly rather than
// captured.
func (l *Lowerer) captureFor(params []string, body *hir.BlockStmt) (
	ops []Operand, names []string, freeIdx map[string]int, refused string,
) {
	freeIdx = make(map[string]int)

	for _, name := range hir.CapturedVariables(params, body) {
		if v, ok := l.lookup(name); ok {
			t := l.newTemp()
			l.emit(BoxLocalInst{Dest: t, Name: v})
			ops = append(ops, t)
		} else if idx, ok := l.free[name]; ok {
			t := l.newTemp()
			// Pass the enclosing closure's cell, not a copy: a write in the
			// nested closure must reach the same binding.
			l.emit(LoadFreeCellInst{Dest: t, Index: idx})
			ops = append(ops, t)
		} else {
			// Global: the closure reads and writes it directly.
			continue
		}
		freeIdx[name] = len(ops) - 1
		names = append(names, name)
	}

	return ops, names, freeIdx, ""
}

func (l *Lowerer) lowerClosureBody(fn *Function, params []string, body *hir.BlockStmt, freeIdx map[string]int) {
	prevFn := l.currentFn
	prevBB := l.currentBlock
	prevScopes := l.scopes
	prevFree := l.free
	prevStatement := l.lastStatement
	prevInMain := l.inMain

	l.currentFn = fn
	l.inMain = false
	l.currentBlock = l.newBlock("bb_entry")
	// A function body is a new lexical scope. Keeping the enclosing scopes on
	// the stack made an outer local look like a local of this function, so a
	// nested closure lowered it as a load instead of a free-variable read.
	l.scopes = nil
	l.pushScope()
	for _, p := range params {
		l.bind(p)
	}
	l.free = freeIdx

	var bodyValue Operand
	if body != nil {
		for _, st := range body.Statements {
			l.lastStatement = nil
			l.lowerStatement(st)
			bodyValue = l.lastStatement
		}
	}
	if l.currentBlock != nil && l.currentBlock.Terminator == nil {
		l.terminate(ReturnTerminator{Value: bodyValue})
	}

	l.scopes = prevScopes
	l.free = prevFree
	l.currentFn = prevFn
	l.currentBlock = prevBB
	l.lastStatement = prevStatement
	l.inMain = prevInMain
}
