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
