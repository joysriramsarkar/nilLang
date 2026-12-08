package lsp

import "testing"

const outlineDoc = `let counter = 0;
fn inc() { counter = counter + 1; }
struct Point { x: Int }
enum Color { Red, Green }
`

func TestDocumentSymbolsOutline(t *testing.T) {
	symbols := ComputeDocumentSymbols(outlineDoc)
	want := []struct {
		name string
		kind int
		line int
	}{
		{"counter", symbolKindVariable, 0},
		{"inc", symbolKindFunction, 1},
		{"Point", symbolKindStruct, 2},
		{"Color", symbolKindEnum, 3},
	}
	if len(symbols) != len(want) {
		t.Fatalf("got %d symbols, want %d: %+v", len(symbols), len(want), symbols)
	}
	for i, w := range want {
		if symbols[i].Name != w.name || symbols[i].Kind != w.kind || symbols[i].Range.Start.Line != w.line {
			t.Errorf("symbol %d = %+v, want name=%s kind=%d line=%d", i, symbols[i], w.name, w.kind, w.line)
		}
		if symbols[i].SelectionRange.Start.Character >= symbols[i].SelectionRange.End.Character {
			t.Errorf("symbol %d has an empty selection range: %+v", i, symbols[i])
		}
	}
}

func TestWorkspaceSymbolsFilterAcrossDocuments(t *testing.T) {
	docs := map[string]string{
		"file:///a.nil": "let counter = 0;\nfn inc() { counter = counter + 1; }",
		"file:///b.nil": "fn dec() { }\nfn disabled() { }",
	}

	all := ComputeWorkspaceSymbols(docs, "")
	if len(all) != 4 {
		t.Fatalf("got %d workspace symbols, want 4: %+v", len(all), all)
	}

	onlyIn := ComputeWorkspaceSymbols(docs, "INC")
	if len(onlyIn) != 1 || onlyIn[0].Name != "inc" || onlyIn[0].Location.URI != "file:///a.nil" {
		t.Fatalf("query inc returned %+v", onlyIn)
	}

	if got := ComputeWorkspaceSymbols(docs, "nothing-here"); len(got) != 0 {
		t.Fatalf("unknown query returned %+v", got)
	}
}
