package hir

import (
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/ast"
	"github.com/joysriramsarkar/nilLang/compiler/token"
)

// TestSyntheticIdentifierSpanCoversItsName pins the fallback span for nodes
// a lowering pass synthesized (no parser span exists for them): an
// identifier's span covers its name instead of collapsing to a point.
func TestSyntheticIdentifierSpanCoversItsName(t *testing.T) {
	ident := &ast.Identifier{
		Token: token.Token{Line: 3, Column: 5},
		Value: "__nil_i",
	}
	span := spanOfExpression(ident)
	if span.StartLine != 3 || span.StartColumn != 5 {
		t.Errorf("start = %d:%d, want 3:5", span.StartLine, span.StartColumn)
	}
	if span.EndLine != 3 || span.EndColumn != 12 {
		t.Errorf("end = %d:%d, want 3:12 (start plus the 7-rune name)",
			span.EndLine, span.EndColumn)
	}
}

// TestSyntheticCompositeSpanCoversItsOperands pins the recursive fallback:
// a synthesized infix node's span ends where its last operand ends.
func TestSyntheticCompositeSpanCoversItsOperands(t *testing.T) {
	left := &ast.Identifier{Token: token.Token{Line: 1, Column: 10}, Value: "abcd"}
	right := &ast.IntegerLiteral{Token: token.Token{Line: 1, Column: 20, Literal: "123"}, Value: 123}
	infix := &ast.InfixExpression{
		Token:    token.Token{Line: 1, Column: 10},
		Left:     left,
		Operator: "+",
		Right:    right,
	}
	span := spanOfExpression(infix)
	if span.StartColumn != 10 {
		t.Errorf("start column = %d, want 10", span.StartColumn)
	}
	// The right operand is a literal leaf: its end is its own token when no
	// identifier width applies, but the composite must at least reach it —
	// never collapse back to the start point.
	if span.EndColumn <= span.StartColumn {
		t.Errorf("composite span collapsed to a point: %+v", span)
	}
	if span.EndColumn < 20 {
		t.Errorf("composite end column = %d, want at least the right operand's 20", span.EndColumn)
	}
}
