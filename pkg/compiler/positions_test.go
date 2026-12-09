package compiler

import "testing"

// TestMIRBytecodeCarriesSourceLines pins the debug table for the default path.
// A breakpoint is only meaningful if the offender's position reaches the
// bytecode; MIR instructions carry no token, so the extent travels through the
// parser's span table, HIR's expression spans and the emitter's position table.
func TestMIRBytecodeCarriesSourceLines(t *testing.T) {
	pipeline := NewPipeline("let x = 1 + 2;\n    let y = x + 3;\n    y;", "positions.nil")
	if err := pipeline.Compile(); err != nil {
		t.Fatalf("compile: %v", err)
	}
	bytecode := pipeline.GetBytecode()
	if bytecode == nil {
		t.Fatal("no bytecode")
	}
	if len(bytecode.Positions) == 0 {
		t.Fatal("MIR bytecode has no source positions")
	}

	seen := make(map[int]bool)
	statementColumns := make(map[int]bool)
	expressionSpans := 0
	for _, pos := range bytecode.Positions {
		seen[pos.Line] = true
		if pos.Column == 5 {
			statementColumns[pos.Line] = true
		}
		if pos.Column == 9 && pos.EndColumn == 14 {
			expressionSpans++
		}
	}
	for _, line := range []int{1, 2, 3} {
		if !seen[line] {
			t.Errorf("no bytecode position for source line %d: %v", line, bytecode.Positions)
		}
	}

	// Statement-level columns still reach the table.
	for _, line := range []int{2, 3} {
		if !statementColumns[line] {
			t.Errorf("no statement column 5 on line %d: %v", line, bytecode.Positions)
		}
	}

	// `1 + 2` and `x + 3` start at column 9 and end at column 14 (exclusive).
	// Getting both means the position is the expression's, not its statement's.
	if expressionSpans == 0 {
		t.Fatalf("no expression extent reached the bytecode: %v", bytecode.Positions)
	}
	for _, pos := range bytecode.Positions {
		if pos.Line == 1 && pos.Column == 9 && pos.EndColumn == 14 {
			return
		}
	}
	t.Fatalf("line 1 has no 9..14 expression extent: %v", bytecode.Positions)
}
