package lower

import (
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/ast"
	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
)

// loweredBlock returns the BlockStatement a lowered `for` statement becomes.
func loweredBlock(t *testing.T, source string) (*ast.Program, *ast.BlockStatement) {
	t.Helper()
	prog := parser.New(lexer.New(source)).ParseProgram()
	lowered, err := Program(prog)
	if err != nil {
		t.Fatalf("lowering: %v", err)
	}
	for _, stmt := range lowered.Statements {
		if block, ok := stmt.(*ast.BlockStatement); ok {
			return prog, block
		}
	}
	t.Fatalf("no lowered block in:\n%s", lowered.String())
	return nil, nil
}

func letName(t *testing.T, stmt ast.Statement) *ast.Identifier {
	t.Helper()
	letStmt, ok := stmt.(*ast.LetStatement)
	if !ok {
		t.Fatalf("expected a let statement, got %T", stmt)
	}
	return letStmt.Name
}

// TestForSyntheticIdentifiersCarrySubexpressionTokens pins the span fix:
// the collection identifier stands for the iterable, the cursor for the
// loop variable, and range bound identifiers for their bound expressions —
// not for the enclosing `for` statement.
func TestForSyntheticIdentifiersCarrySubexpressionTokens(t *testing.T) {
	original, block := loweredBlock(t, "let total = 0;\nfor x in xs { total = x; }\n")

	forStmt := original.Statements[1].(*ast.ForStatement)
	iterableTok := forStmt.Iterable.(*ast.Identifier).Token
	valueTok := forStmt.Value.Token

	coll := letName(t, block.Statements[0])
	if !strings.HasPrefix(coll.Value, HiddenLocalPrefix+"coll") {
		t.Fatalf("first lowered let is %q, want the collection", coll.Value)
	}
	if coll.Token.Line != iterableTok.Line || coll.Token.Column != iterableTok.Column {
		t.Errorf("collection token = %d:%d, want the iterable's %d:%d",
			coll.Token.Line, coll.Token.Column, iterableTok.Line, iterableTok.Column)
	}

	cursor := letName(t, block.Statements[1])
	if !strings.HasPrefix(cursor.Value, HiddenLocalPrefix+"i") {
		t.Fatalf("second lowered let is %q, want the cursor", cursor.Value)
	}
	if cursor.Token.Line != valueTok.Line || cursor.Token.Column != valueTok.Column {
		t.Errorf("cursor token = %d:%d, want the loop variable's %d:%d",
			cursor.Token.Line, cursor.Token.Column, valueTok.Line, valueTok.Column)
	}
}

func TestRangeSyntheticIdentifiersCarryBoundTokens(t *testing.T) {
	original, block := loweredBlock(t, "for i in 3..9 { total = i; }\n")

	forStmt := original.Statements[0].(*ast.ForStatement)
	rangeExpr := forStmt.Iterable.(*ast.RangeExpression)

	start := letName(t, block.Statements[0])
	end := letName(t, block.Statements[1])
	if start.Token.Column != rangeExpr.Start.(*ast.IntegerLiteral).Token.Column {
		t.Errorf("start token column = %d, want the start bound's %d",
			start.Token.Column, rangeExpr.Start.(*ast.IntegerLiteral).Token.Column)
	}
	if end.Token.Column != rangeExpr.End.(*ast.IntegerLiteral).Token.Column {
		t.Errorf("end token column = %d, want the end bound's %d",
			end.Token.Column, rangeExpr.End.(*ast.IntegerLiteral).Token.Column)
	}
}
