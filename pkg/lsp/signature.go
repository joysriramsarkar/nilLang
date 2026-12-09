package lsp

import (
	"regexp"
	"strings"
)

var signaturePattern = regexp.MustCompile(`^\s*fn\s+([\p{L}_][\p{L}\p{N}_]*)\s*\(([^)]*)\)`)

// ComputeSignatureHelp finds the call whose argument list the cursor is in and
// returns the declared signature of its callee.
//
// It is line-based for the same reason navigation is: the server must answer
// mid-keystroke, when the document may not parse.
func ComputeSignatureHelp(content string, pos Position) *SignatureHelp {
	lines := strings.Split(content, "\n")
	if pos.Line < 0 || pos.Line >= len(lines) {
		return nil
	}
	line := lines[pos.Line]
	col := pos.Character
	if col < 0 {
		col = 0
	}
	if col > len(line) {
		col = len(line)
	}

	callee, open, ok := callBeforeCursor(line, col)
	if !ok {
		return nil
	}
	params, found := declaredParams(lines, callee)
	if !found {
		params, found = builtinParams(callee)
	}
	if !found {
		return nil
	}

	sig := SignatureInformation{Label: callee + "(" + strings.Join(params, ", ") + ")"}
	for _, p := range params {
		sig.Parameters = append(sig.Parameters, ParameterInformation{Label: p})
	}

	return &SignatureHelp{
		Signatures:      []SignatureInformation{sig},
		ActiveSignature: 0,
		ActiveParameter: activeParameter(line[open+1 : col]),
	}
}

// callBeforeCursor returns the identifier immediately before the innermost
// unclosed '(' at or before col.
func callBeforeCursor(line string, col int) (callee string, open int, ok bool) {
	depth := 0
	open = -1
	for i := col - 1; i >= 0; i-- {
		switch line[i] {
		case ')':
			depth++
		case '(':
			if depth == 0 {
				open = i
				i = -1
				continue
			}
			depth--
		}
	}
	if open < 0 {
		return "", 0, false
	}

	end := open
	for end > 0 && isSpace(line[end-1]) {
		end--
	}
	start := end
	for start > 0 && isWordChar(rune(line[start-1])) {
		start--
	}
	if start == end {
		return "", 0, false
	}
	return line[start:end], open, true
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

func declaredParams(lines []string, callee string) ([]string, bool) {
	for _, line := range lines {
		m := signaturePattern.FindStringSubmatch(line)
		if m == nil || m[1] != callee {
			continue
		}
		raw := strings.TrimSpace(m[2])
		if raw == "" {
			return nil, true
		}
		parts := strings.Split(raw, ",")
		params := make([]string, 0, len(parts))
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				params = append(params, p)
			}
		}
		return params, true
	}
	return nil, false
}

// builtinSignatures is the builtin surface signature help can answer for even
// when no declaration exists in the document. It mirrors the contracts in
// docs/spec/TYPE_SYSTEM.md; a builtin absent here simply gets no help rather
// than a guessed shape.
var builtinSignatures = map[string][]string{
	"print":     {"...values: Any"},
	"println":   {"...values: Any"},
	"puts":      {"...values: Any"},
	"len":       {"container: Array<T> | Hash<K, V> | String"},
	"first":     {"items: Array<T>"},
	"last":      {"items: Array<T>"},
	"rest":      {"items: Array<T>"},
	"push":      {"items: Array<T>", "item: T"},
	"append":    {"items: Array<T>", "item: T"},
	"reverse":   {"items: Array<T>"},
	"sort":      {"items: Array<T>"},
	"indexOf":   {"items: Array<T>", "value: T"},
	"keys":      {"table: Hash<K, V>"},
	"values":    {"table: Hash<K, V>"},
	"hasKey":    {"table: Hash<K, V>", "key: K"},
	"get":       {"container: Array<T> | Hash<K, V>", "index: Int | K"},
	"str":       {"value: Any"},
	"int":       {"value: Any"},
	"type":      {"value: Any"},
	"time":      {},
	"sleep":     {"milliseconds: Int"},
	"random":    {},
	"assert":    {"condition: Bool", "message: String"},
	"readFile":  {"path: String"},
	"writeFile": {"path: String", "content: String"},
	"listDir":   {"path: String"},
	"split":     {"text: String", "separator: String"},
	"join":      {"items: Array<String>", "separator: String"},
	"contains":  {"text: String", "needle: String"},
	"hasPrefix": {"text: String", "prefix: String"},
	"hasSuffix": {"text: String", "suffix: String"},
	"replace":   {"text: String", "old: String", "replacement: String"},
	"substr":    {"text: String", "start: Int", "length: Int"},
	"lower":     {"text: String"},
	"upper":     {"text: String"},
	"trim":      {"text: String"},
	"exec":      {"command: String", "...arguments: String"},
	"Ok":        {"value: T"},
	"Err":       {"error: E"},
	"Some":      {"value: T"},
	"None":      {},
	"unwrap":    {"value: ?T | Result<T, E>"},
	"unwrapOr":  {"value: ?T | Result<T, E>", "fallback: T"},
	"isOk":      {"value: Result<T, E>"},
	"isErr":     {"value: Result<T, E>"},
	"isSome":    {"value: ?T"},
	"isNone":    {"value: ?T"},
}

func builtinParams(callee string) ([]string, bool) {
	params, ok := builtinSignatures[callee]
	return params, ok
}

// activeParameter counts top-level commas in the argument text before the
// cursor. Nested calls and literals do not advance the parameter index.
func activeParameter(args string) int {
	depth := 0
	count := 0
	inString := false
	for i := 0; i < len(args); i++ {
		c := args[i]
		if inString {
			if c == '"' && (i == 0 || args[i-1] != '\\') {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}
