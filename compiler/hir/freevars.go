package hir

// free-variable analysis for closures.
//
// A closure may read names it did not bind: parameters and `let`s of the
// enclosing function, or names the enclosing closure itself captured. MIR needs
// that list before it can emit OpClosure, and it must be computed from the
// function's own body rather than guessed from the names that happen to fail a
// lookup later.
//
// # Why nested functions are walked recursively
//
// `fn outer() { let f = fn() { fn inner() { return x; } ... } }` needs `outer`
// to capture `x` even though `outer`'s body never mentions it directly: `inner`
// does, and `inner` can only reach it through `outer`. A direct-only walk would
// miss that and emit a load of a global that does not exist.

// CapturedVariables returns the names a function body reads but does not bind,
// in first-use order.
func CapturedVariables(params []string, body *BlockStmt) []string {
	free := freeVariables(params, body)
	out := make([]string, 0, len(free))
	for name := range free {
		out = append(out, name)
	}
	sortStrings(out)
	return out
}

func freeVariables(params []string, body *BlockStmt) map[string]bool {
	declared := make(map[string]bool, len(params))
	for _, p := range params {
		declared[p] = true
	}
	declareBlock(body, declared)

	used := make(map[string]bool)
	if body != nil {
		for _, st := range body.Statements {
			useStatement(st, used)
		}
	}

	for name := range declared {
		delete(used, name)
	}
	return used
}

// declareBlock records every name the function itself binds. A nested function's
// params and locals belong to that function, not this one, so its body is not
// descended.
func declareBlock(block *BlockStmt, declared map[string]bool) {
	if block == nil {
		return
	}
	for _, st := range block.Statements {
		switch s := st.(type) {
		case *LetStmt:
			declared[s.Name] = true
		case *BlockStmt:
			declareBlock(s, declared)
		case *IfStmt:
			declareBlock(s.Consequence, declared)
			declareBlock(s.Alternative, declared)
		case *WhileStmt:
			for _, pre := range s.PreLoop {
				if let, ok := pre.(*LetStmt); ok {
					declared[let.Name] = true
				}
			}
			declareBlock(s.Body, declared)
		case *ExprStmt:
			declareExpr(s.Expr, declared)
		case *ReturnStmt:
			declareExpr(s.Value, declared)
		case *AssignStmt:
			declareExpr(s.Value, declared)
		}
	}
}

// declareExpr records a nested function's own name (it is bound in the enclosing
// scope) and nothing inside its body.
func declareExpr(expr Expression, declared map[string]bool) {
	switch e := expr.(type) {
	case *FnLit:
		if e.Name != "" {
			declared[e.Name] = true
		}
	case *BinaryExpr:
		declareExpr(e.Left, declared)
		declareExpr(e.Right, declared)
	case *UnaryExpr:
		declareExpr(e.Right, declared)
	case *CallExpr:
		declareExpr(e.Callee, declared)
		for _, a := range e.Args {
			declareExpr(a, declared)
		}
	case *IndexExpr:
		declareExpr(e.Left, declared)
		declareExpr(e.Index, declared)
	case *DotExpr:
		declareExpr(e.Left, declared)
	case *IfExpr:
		declareExpr(e.Condition, declared)
		declareExpr(e.WhenTrue, declared)
		declareExpr(e.WhenFalse, declared)
	case *BlockExpr:
		for _, st := range e.Statements {
			if let, ok := st.(*LetStmt); ok {
				declared[let.Name] = true
			}
		}
	case *ListLit:
		for _, el := range e.Elements {
			declareExpr(el, declared)
		}
	case *MapLit:
		for _, k := range e.Keys {
			declareExpr(k, declared)
		}
		for _, v := range e.Values {
			declareExpr(v, declared)
		}
	case *TaskExpr:
		// The task body is a function; its bindings are its own.
	case *AwaitExpr:
		declareExpr(e.Future, declared)
	}
}

func useStatement(st Statement, used map[string]bool) {
	switch s := st.(type) {
	case *LetStmt:
		useExpr(s.Value, used)
	case *AssignStmt:
		useExpr(s.Target, used)
		useExpr(s.Value, used)
	case *ReturnStmt:
		useExpr(s.Value, used)
	case *ExprStmt:
		useExpr(s.Expr, used)
	case *BlockStmt:
		for _, inner := range s.Statements {
			useStatement(inner, used)
		}
	case *IfStmt:
		useExpr(s.Condition, used)
		for _, inner := range s.Consequence.Statements {
			useStatement(inner, used)
		}
		if s.Alternative != nil {
			for _, inner := range s.Alternative.Statements {
				useStatement(inner, used)
			}
		}
	case *WhileStmt:
		for _, pre := range s.PreLoop {
			useStatement(pre, used)
		}
		useExpr(s.Condition, used)
		if s.Body != nil {
			for _, inner := range s.Body.Statements {
				useStatement(inner, used)
			}
		}
	}
}

func useExpr(expr Expression, used map[string]bool) {
	switch e := expr.(type) {
	case nil:
		return
	case *VarRef:
		used[e.Name] = true
	case *BinaryExpr:
		useExpr(e.Left, used)
		useExpr(e.Right, used)
	case *UnaryExpr:
		useExpr(e.Right, used)
	case *CallExpr:
		useExpr(e.Callee, used)
		for _, a := range e.Args {
			useExpr(a, used)
		}
	case *IndexExpr:
		useExpr(e.Left, used)
		useExpr(e.Index, used)
	case *DotExpr:
		useExpr(e.Left, used)
	case *IfExpr:
		useExpr(e.Condition, used)
		useExpr(e.WhenTrue, used)
		useExpr(e.WhenFalse, used)
	case *BlockExpr:
		for _, st := range e.Statements {
			useStatement(st, used)
		}
	case *ListLit:
		for _, el := range e.Elements {
			useExpr(el, used)
		}
	case *MapLit:
		for _, k := range e.Keys {
			useExpr(k, used)
		}
		for _, v := range e.Values {
			useExpr(v, used)
		}
	case *FnLit:
		for name := range freeVariables(e.Params, e.Body) {
			used[name] = true
		}
	case *TaskExpr:
		for name := range freeVariables(nil, e.Body) {
			used[name] = true
		}
	case *AwaitExpr:
		useExpr(e.Future, used)
	}
}

// sortStrings is a tiny local sort so this file does not pull in the whole
// expression walker's dependencies for one call.
func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
