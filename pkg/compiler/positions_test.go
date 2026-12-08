package compiler

import "testing"

// TestMIRBytecodeCarriesSourceLines pins the debug table for the default path.
// A breakpoint is only meaningful if the offender's line reaches the bytecode;
// MIR instructions carry no token, so the line travels through HIR's line table
// and the emitter's position table.
func TestMIRBytecodeCarriesSourceLines(t *testing.T) {
	pipeline := NewPipeline("let x = 1;\nlet y = x + 1;\ny;", "positions.nil")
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
	for _, pos := range bytecode.Positions {
		seen[pos.Line] = true
	}
	for _, line := range []int{1, 2, 3} {
		if !seen[line] {
			t.Errorf("no bytecode position for source line %d: %v", line, bytecode.Positions)
		}
	}
}
