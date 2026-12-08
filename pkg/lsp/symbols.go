package lsp

import (
	"regexp"
	"sort"
	"strings"
)

// Symbol navigation (L9.1): go-to-definition, references, rename.
//
// The implementation is deliberately line-based rather than AST-based: the
// language server must answer even while the file does not parse (the common
// case mid-keystroke), and an AST position is only meaningful for a file
// that compiled. A declaration is a line matching
// `let|const|fn|entity|component|state NAME`; a reference is any
// word-boundary occurrence of NAME.

var declPattern = regexp.MustCompile(`^\s*(?:let|const|fn|entity|component|state|struct|enum|trait|type)\s+([\p{L}_][\p{L}\p{N}_]*)`)

// outlinePattern captures the declaration keyword as well as the name, because
// the outline's SymbolKind is derived from the keyword.
var outlinePattern = regexp.MustCompile(`^\s*(let|const|fn|entity|component|state|struct|enum|trait|type)\s+([\p{L}_][\p{L}\p{N}_]*)`)

// LSP SymbolKind values used by the outline.
const (
	symbolKindClass     = 5
	symbolKindEnum      = 10
	symbolKindInterface = 11
	symbolKindFunction  = 12
	symbolKindVariable  = 13
	symbolKindStruct    = 23
)

// ComputeDocumentSymbols returns the outline of one document.
func ComputeDocumentSymbols(content string) []DocumentSymbol {
	lines := strings.Split(content, "\n")
	out := make([]DocumentSymbol, 0)
	for i, line := range lines {
		m := outlinePattern.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		keyword := line[m[2]:m[3]]
		name := line[m[4]:m[5]]
		start, end := m[4], m[5]
		out = append(out, DocumentSymbol{
			Name:           name,
			Kind:           symbolKindFor(keyword),
			Range:          Range{Start: Position{Line: i, Character: 0}, End: Position{Line: i, Character: len(line)}},
			SelectionRange: Range{Start: Position{Line: i, Character: start}, End: Position{Line: i, Character: end}},
		})
	}
	return out
}

// ComputeWorkspaceSymbols returns matching symbols across every open document.
func ComputeWorkspaceSymbols(documents map[string]string, query string) []SymbolInformation {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]SymbolInformation, 0)

	uris := make([]string, 0, len(documents))
	for uri := range documents {
		uris = append(uris, uri)
	}
	sort.Strings(uris)

	for _, uri := range uris {
		for _, symbol := range ComputeDocumentSymbols(documents[uri]) {
			if query != "" && !strings.Contains(strings.ToLower(symbol.Name), query) {
				continue
			}
			out = append(out, SymbolInformation{
				Name:     symbol.Name,
				Kind:     symbol.Kind,
				Location: Location{URI: uri, Range: symbol.Range},
			})
		}
	}
	return out
}

func symbolKindFor(keyword string) int {
	switch keyword {
	case "fn":
		return symbolKindFunction
	case "struct", "entity":
		return symbolKindStruct
	case "enum":
		return symbolKindEnum
	case "trait":
		return symbolKindInterface
	case "component", "type":
		return symbolKindClass
	default:
		return symbolKindVariable
	}
}

func isWordChar(r rune) bool { return isIdentChar(r) }

// declarationOf returns the 0-indexed line and name range declaring word, or
// -1 when the file declares no such name.
func declarationOf(content, word string) (line int, start, end int, found bool) {
	for i, ln := range strings.Split(content, "\n") {
		m := declPattern.FindStringSubmatchIndex(ln)
		if m == nil {
			continue
		}
		name := ln[m[2]:m[3]]
		if name == word {
			return i, m[2], m[3], true
		}
	}
	return 0, 0, 0, false
}

// occurrences returns every word-boundary occurrence of word with ranges.
func occurrences(content, word string) []Range {
	var out []Range
	for i, ln := range strings.Split(content, "\n") {
		for col := 0; col < len(ln); {
			idx := strings.Index(ln[col:], word)
			if idx < 0 {
				break
			}
			s := col + idx
			e := s + len(word)
			beforeOK := s == 0 || !isWordChar(rune(ln[s-1]))
			afterOK := e >= len(ln) || !isWordChar(rune(ln[e]))
			col = e
			if !beforeOK || !afterOK {
				continue
			}
			out = append(out, Range{
				Start: Position{Line: i, Character: s},
				End:   Position{Line: i, Character: e},
			})
		}
	}
	return out
}

// ComputeDefinition resolves the word under pos to its declaration.
func ComputeDefinition(content string, pos Position, uri string) *Location {
	word, _ := GetWordAtPosition(content, pos.Line, pos.Character)
	if word == "" {
		return nil
	}
	line, s, e, found := declarationOf(content, word)
	if !found {
		return nil
	}
	return &Location{
		URI: uri,
		Range: Range{
			Start: Position{Line: line, Character: s},
			End:   Position{Line: line, Character: e},
		},
	}
}

// ComputeReferences returns the declaration plus every use of the word.
func ComputeReferences(content string, pos Position, uri string) []Location {
	word, _ := GetWordAtPosition(content, pos.Line, pos.Character)
	if word == "" {
		return nil
	}
	var out []Location
	for _, r := range occurrences(content, word) {
		out = append(out, Location{URI: uri, Range: r})
	}
	return out
}

// ComputeRename turns every reference into a TextEdit replacing it.
func ComputeRename(content string, pos Position, newName string) []TextEdit {
	word, _ := GetWordAtPosition(content, pos.Line, pos.Character)
	if word == "" || newName == "" {
		return nil
	}
	var out []TextEdit
	for _, r := range occurrences(content, word) {
		out = append(out, TextEdit{Range: r, NewText: newName})
	}
	return out
}
