package compiler

import "testing"

// TestMIRBytecodeCarriesSourceLines pins the debug table for the default path.
// A breakpoint is only meaningful if the offender's line reaches the bytecode;
// MIR instructions carry no token, so the line travels through HIR's line table
// and the emitter's position table.
func TestMIRBytecodeCarriesSourceLines(t *testing.T) {
	pipeline := NewPipeline("let x = 1;\n    let y = x + 1;\n    y;", "positions.nil")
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
	columns := make(map[int]int)
	for _, pos := range bytecode.Positions {
		seen[pos.Line] = true
		if pos.Column > 0 {
			columns[pos.Line] = pos.Column
		}
	}
	for _, line := range []int{1, 2, 3} {
		if !seen[line] {
			t.Errorf("no bytecode position for source line %d: %v", line, bytecode.Positions)
		}
	}

	// Statement-level columns reach the debug table too. Without this a
	// breakpoint resolved to the statement's line but column zero, so the
	// front end could not place it at the first token.
	for _, line := range []int{2, 3} {
		if columns[line] != 5 {
			t.Errorf("line %d column = %d, want 5; positions=%v", line, columns[line], bytecode.Positions)
		}
	}
}
