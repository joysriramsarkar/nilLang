package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/joysriramsarkar/nilLang/compiler/diagnostics"
	"github.com/joysriramsarkar/nilLang/compiler/formatter"
	"github.com/joysriramsarkar/nilLang/compiler/lexer"
	"github.com/joysriramsarkar/nilLang/compiler/parser"
	"github.com/joysriramsarkar/nilLang/compiler/typecheck"
)

// maxMessageBytes caps a single framed message. The length comes from the
// wire, so allocating it blindly lets one header exhaust memory.
const maxMessageBytes = 8 << 20 // 8 MiB

// maxHeaderLineBytes caps one header line. The body cap above does not
// cover the header block: a peer that never sends '\n' would otherwise
// make the reader buffer a "line" without bound. Legitimate LSP headers
// are a few dozen bytes, so 64 KiB is generous headroom, in the same
// spirit as the body cap.
const maxHeaderLineBytes = 64 << 10 // 64 KiB

// readHeaderLine reads one '\n'-terminated line with a hard length cap.
// bufio's ReadString accumulates internally without a limit, so this
// assembles ReadSlice fragments instead and refuses an over-long line.
func readHeaderLine(br *bufio.Reader) (string, error) {
	var line []byte
	for {
		frag, err := br.ReadSlice('\n')
		line = append(line, frag...)
		if len(line) > maxHeaderLineBytes {
			return "", fmt.Errorf("header line exceeds the %d byte limit", maxHeaderLineBytes)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return "", err
		}
		return string(line), nil
	}
}

type Document struct {
	URI     string
	Version int
	Content string
}

type Server struct {
	reader io.Reader
	writer io.Writer
	mu     sync.Mutex // guards writes to writer

	docsMu    sync.RWMutex
	documents map[string]*Document

	stateMu    sync.Mutex // guards isShutdown, running and writeErr
	isShutdown bool
	running    bool
	writeErr   error // first transport write failure, surfaced by Serve
}

func NewServer(r io.Reader, w io.Writer) *Server {
	return &Server{
		reader:    r,
		writer:    w,
		documents: make(map[string]*Document),
	}
}

// Serve starts the JSON-RPC read/eval/respond loop
func (s *Server) Serve() error {
	s.setRunning(true)
	br := bufio.NewReader(s.reader)

	for s.isRunning() {
		// Read headers. A malformed or missing Content-Length ends the
		// connection: the body that follows cannot be located, so skipping
		// it would desynchronise every later message.
		contentLength := -1
		for {
			line, err := readHeaderLine(br)
			if err != nil {
				if err == io.EOF {
					return s.stickyWriteErr()
				}
				return err
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				// End of headers
				break
			}
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				headerKey := strings.TrimSpace(parts[0])
				headerVal := strings.TrimSpace(parts[1])
				if strings.EqualFold(headerKey, "Content-Length") {
					length, err := strconv.Atoi(headerVal)
					if err != nil || length < 0 {
						return fmt.Errorf("invalid Content-Length %q", headerVal)
					}
					contentLength = length
				}
			}
		}

		if contentLength < 0 {
			return fmt.Errorf("missing Content-Length header")
		}
		if contentLength > maxMessageBytes {
			return fmt.Errorf("Content-Length %d exceeds the %d byte limit", contentLength, maxMessageBytes)
		}

		// Read payload
		body := make([]byte, contentLength)
		if _, err := io.ReadFull(br, body); err != nil {
			return err
		}

		var req Request
		if err := json.Unmarshal(body, &req); err != nil {
			// The stream is at a message boundary, so reporting the parse
			// error and continuing is safe — unlike skipping framing.
			s.sendResponse(nil, nil, &ResponseError{Code: -32700, Message: "Parse error"})
			continue
		}

		s.dispatch(req)
		if err := s.stickyWriteErr(); err != nil {
			return err
		}
	}

	return s.stickyWriteErr()
}

func (s *Server) setRunning(v bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.running = v
}

func (s *Server) isRunning() bool {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.running
}

func (s *Server) setShutdown() {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.isShutdown = true
}

func (s *Server) isShutdownState() bool {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.isShutdown
}

func (s *Server) recordWriteErr(err error) {
	if err == nil {
		return
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.writeErr == nil {
		s.writeErr = err
	}
}

func (s *Server) stickyWriteErr() error {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.writeErr
}

func (s *Server) dispatch(req Request) {
	// A panicking handler (formatter, hover, typechecker over some
	// pathological document) must not take the whole server down: the
	// stream stays framed, so reporting an internal error for this one
	// request and continuing is safe.
	defer func() {
		if r := recover(); r != nil {
			if len(req.ID) > 0 {
				s.sendResponse(req.ID, nil, &ResponseError{
					Code:    -32603,
					Message: fmt.Sprintf("Internal error: %v", r),
				})
			}
		}
	}()

	// After shutdown only exit is answered; anything else is a protocol
	// violation, reported rather than dispatched.
	if req.Method != "exit" && s.isShutdownState() {
		s.sendResponse(req.ID, nil, &ResponseError{Code: -32600, Message: "Invalid request: server is shut down"})
		return
	}
	switch req.Method {
	case "initialize":
		res := InitializeResult{
			Capabilities: ServerCapabilities{
				TextDocumentSync:           1, // Full sync
				DocumentFormattingProvider: true,
				HoverProvider:              true,
				CompletionProvider: &CompletionServerOptions{
					ResolveProvider:   false,
					TriggerCharacters: []string{".", ":"},
				},
				DefinitionProvider:      true,
				ReferencesProvider:      true,
				RenameProvider:          true,
				InlayHintProvider:       true,
				DocumentSymbolProvider:  true,
				WorkspaceSymbolProvider: true,
				SignatureHelpProvider: &SignatureHelpOptions{
					TriggerCharacters: []string{"(", ","},
				},
				CodeActionProvider: true,
				SemanticTokensProvider: &SemanticTokensOptions{
					Legend: SemanticTokensLegend{TokenTypes: SemanticTokenTypes},
					Full:   true,
				},
			},
			ServerInfo: &ServerInfo{
				Name:    "nil-lsp",
				Version: "1.0.0",
			},
		}
		s.sendResponse(req.ID, res, nil)

	case "initialized":
		// Client notification, no reply needed

	case "shutdown":
		s.setShutdown()
		s.sendResponse(req.ID, nil, nil)

	case "exit":
		s.setRunning(false)

	case "textDocument/didOpen":
		var params DidOpenTextDocumentParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.Lock()
			s.documents[params.TextDocument.URI] = &Document{
				URI:     params.TextDocument.URI,
				Version: params.TextDocument.Version,
				Content: params.TextDocument.Text,
			}
			s.docsMu.Unlock()
			s.validateDocument(params.TextDocument.URI, params.TextDocument.Text, &params.TextDocument.Version)
		}

	case "textDocument/didChange":
		var params DidChangeTextDocumentParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			if len(params.ContentChanges) > 0 {
				lastChange := params.ContentChanges[len(params.ContentChanges)-1]
				s.docsMu.Lock()
				s.documents[params.TextDocument.URI] = &Document{
					URI:     params.TextDocument.URI,
					Version: params.TextDocument.Version,
					Content: lastChange.Text,
				}
				s.docsMu.Unlock()
				s.validateDocument(params.TextDocument.URI, lastChange.Text, &params.TextDocument.Version)
			}
		}

	case "textDocument/didClose":
		var params DidCloseTextDocumentParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.Lock()
			delete(s.documents, params.TextDocument.URI)
			s.docsMu.Unlock()
		}

	case "textDocument/formatting":
		var params DocumentFormattingParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			if !ok {
				s.sendResponse(req.ID, []TextEdit{}, nil)
				return
			}

			formatted, err := formatter.Format(doc.Content)
			if err != nil {
				// Don't format if there are syntax errors
				s.sendResponse(req.ID, []TextEdit{}, nil)
				return
			}

			lines := strings.Split(doc.Content, "\n")
			lastLine := len(lines) - 1
			if lastLine < 0 {
				lastLine = 0
			}
			lastChar := len(lines[lastLine])

			edits := []TextEdit{
				{
					Range: Range{
						Start: Position{Line: 0, Character: 0},
						End:   Position{Line: lastLine, Character: lastChar},
					},
					NewText: formatted,
				},
			}
			s.sendResponse(req.ID, edits, nil)
		}

	case "textDocument/hover":
		var params HoverParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			if !ok {
				s.sendResponse(req.ID, nil, nil)
				return
			}

			hover := ComputeHover(doc.Content, params.Position)
			s.sendResponse(req.ID, hover, nil)
		}

	case "textDocument/completion":
		var params CompletionParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			content := ""
			if ok {
				content = doc.Content
			}

			completions := ComputeCompletions(content)
			s.sendResponse(req.ID, completions, nil)
		}

	case "textDocument/definition":
		var params DefinitionParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			if !ok {
				s.sendResponse(req.ID, nil, nil)
				return
			}
			s.sendResponse(req.ID, ComputeDefinition(doc.Content, params.Position, params.TextDocument.URI), nil)
		}

	case "textDocument/references":
		var params ReferencesParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			if !ok {
				s.sendResponse(req.ID, []Location{}, nil)
				return
			}
			refs := ComputeReferences(doc.Content, params.Position, params.TextDocument.URI)
			if refs == nil {
				refs = []Location{}
			}
			s.sendResponse(req.ID, refs, nil)
		}

	case "textDocument/rename":
		var params RenameParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			if !ok {
				s.sendResponse(req.ID, []TextEdit{}, nil)
				return
			}
			edits := ComputeRename(doc.Content, params.Position, params.NewName)
			if edits == nil {
				edits = []TextEdit{}
			}
			s.sendResponse(req.ID, edits, nil)
		}

	case "textDocument/documentSymbol":
		var params struct {
			TextDocument TextDocumentIdentifier `json:"textDocument"`
		}
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()
			if !ok {
				s.sendResponse(req.ID, []DocumentSymbol{}, nil)
				return
			}
			symbols := ComputeDocumentSymbols(doc.Content)
			if symbols == nil {
				symbols = []DocumentSymbol{}
			}
			s.sendResponse(req.ID, symbols, nil)
		}

	case "workspace/symbol":
		var params WorkspaceSymbolParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			documents := make(map[string]string, len(s.documents))
			for uri, doc := range s.documents {
				documents[uri] = doc.Content
			}
			s.docsMu.RUnlock()
			symbols := ComputeWorkspaceSymbols(documents, params.Query)
			if symbols == nil {
				symbols = []SymbolInformation{}
			}
			s.sendResponse(req.ID, symbols, nil)
		}

	case "textDocument/signatureHelp":
		var params struct {
			TextDocument TextDocumentIdentifier `json:"textDocument"`
			Position     Position               `json:"position"`
		}
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()
			if !ok {
				s.sendResponse(req.ID, nil, nil)
				return
			}
			s.sendResponse(req.ID, ComputeSignatureHelp(doc.Content, params.Position), nil)
		}

	case "textDocument/codeAction":
		var params CodeActionParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()
			if !ok {
				s.sendResponse(req.ID, []CodeAction{}, nil)
				return
			}
			formatted, err := formatter.Format(doc.Content)
			if err != nil {
				s.sendResponse(req.ID, []CodeAction{}, nil)
				return
			}
			lines := strings.Split(doc.Content, "\n")
			endLine := len(lines) - 1
			if endLine < 0 {
				endLine = 0
			}
			edit := &WorkspaceEdit{Changes: map[string][]TextEdit{
				params.TextDocument.URI: {{
					Range: Range{
						Start: Position{Line: 0, Character: 0},
						End:   Position{Line: endLine, Character: len(lines[endLine])},
					},
					NewText: formatted,
				}},
			}}
			s.sendResponse(req.ID, []CodeAction{{
				Title: "Format document",
				Kind:  "source.format",
				Edit:  edit,
			}}, nil)
		}

	case "textDocument/inlayHint":
		var params InlayHintParams
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			if !ok {
				s.sendResponse(req.ID, []InlayHint{}, nil)
				return
			}
			hints := ComputeInlayHints(doc.Content)
			if hints == nil {
				hints = []InlayHint{}
			}
			s.sendResponse(req.ID, hints, nil)
		}

	case "textDocument/semanticTokens/full":
		var params struct {
			TextDocument TextDocumentIdentifier `json:"textDocument"`
		}
		if err := json.Unmarshal(req.Params, &params); err == nil {
			s.docsMu.RLock()
			doc, ok := s.documents[params.TextDocument.URI]
			s.docsMu.RUnlock()

			content := ""
			if ok {
				content = doc.Content
			}
			s.sendResponse(req.ID, ComputeSemanticTokens(content), nil)
		}

	default:
		// Unknown request, reply method not found if it has an ID
		if len(req.ID) > 0 {
			s.sendResponse(req.ID, nil, &ResponseError{
				Code:    -32601,
				Message: fmt.Sprintf("Method not found: %s", req.Method),
			})
		}
	}
}

func (s *Server) validateDocument(uri string, content string, version *int) {
	var diags []Diagnostic

	l := lexer.New(content)
	p := parser.New(l)
	prog := p.ParseProgram()

	if len(p.Errors()) > 0 {
		for _, parseErr := range p.Errors() {
			diags = append(diags, Diagnostic{
				Range: Range{
					Start: Position{Line: 0, Character: 0},
					End:   Position{Line: 0, Character: 1},
				},
				Severity: SeverityError,
				// L9.2: syntax diagnostics carry a stable code (L0.2 E0001–E0004
				// family). The parser returns plain strings, so every syntax
				// failure is E0001 (general syntax error) here; the typechecker
				// below reports its own specific codes.
				Code:    "E0001",
				Source:  "nil-parser",
				Message: parseErr,
			})
		}
	} else if prog != nil {
		tc := typecheck.NewChecker()
		tc.CheckProgram(prog)

		for _, d := range tc.Diagnostics {
			startL := d.Span.StartLine - 1
			if startL < 0 {
				startL = 0
			}
			startC := d.Span.StartCol - 1
			if startC < 0 {
				startC = 0
			}
			endL := d.Span.EndLine - 1
			if endL < 0 {
				endL = startL
			}
			endC := d.Span.EndCol - 1
			if endC <= startC && endL == startL {
				endC = startC + 1
			}

			sev := SeverityError
			switch d.Severity {
			case diagnostics.SeverityWarning:
				sev = SeverityWarning
			case diagnostics.SeverityInfo:
				sev = SeverityInformation
			case diagnostics.SeverityHint:
				sev = SeverityHint
			}

			msg := d.Message
			if d.Suggestion != "" {
				msg += "\nSuggestion: " + d.Suggestion
			}

			diags = append(diags, Diagnostic{
				Range: Range{
					Start: Position{Line: startL, Character: startC},
					End:   Position{Line: endL, Character: endC},
				},
				Severity: sev,
				Code:     d.Code,
				Source:   "nil-typecheck",
				Message:  msg,
			})
		}
	}

	if diags == nil {
		diags = []Diagnostic{}
	}

	s.sendNotification("textDocument/publishDiagnostics", PublishDiagnosticsParams{
		URI:         uri,
		Version:     version,
		Diagnostics: diags,
	})
}

func (s *Server) sendResponse(id any, result any, rerr *ResponseError) {
	resp := Response{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
		Error:   rerr,
	}
	s.writeMessage(resp)
}

func (s *Server) sendNotification(method string, params any) {
	notif := Notification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	s.writeMessage(notif)
}

func (s *Server) writeMessage(msg any) {
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(data))
	buf.Write(data)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.writer.Write(buf.Bytes()); err != nil {
		s.recordWriteErr(err)
	}
}
