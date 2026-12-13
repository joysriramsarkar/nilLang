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
