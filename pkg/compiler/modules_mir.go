package compiler

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/joysriramsarkar/nilLang/compiler/ast"
	"github.com/joysriramsarkar/nilLang/compiler/token"
)

// inlineFileModules expands file-module imports into the importing program.
//
// The AST compiler inlines a module while it compiles, with a symbol-table
// generation per module so two modules can declare the same name. MIR has no
// module generations, so this pass does the expansion before lowering: module
// statements are inserted at the import site, and an `as M` import gets a hash
// of the module's top-level exports so `M.foo` stays an ordinary field access.
//
// Native imports are left in place; the MIR backend has no binding for the
// host-side module tables, so auto mode still falls back to the AST compiler for
// them.
func inlineFileModules(program *ast.Program, sourceDir string) (*ast.Program, error) {
	visited := make(map[string]bool)
	exports := make(map[string][]string)
	return inlineProgram(program, sourceDir, visited, exports, nil)
}

func inlineProgram(program *ast.Program, sourceDir string, visited map[string]bool, exports map[string][]string, stack []string) (*ast.Program, error) {
	if program == nil {
		return nil, nil
	}
	out := &ast.Program{Statements: make([]ast.Statement, 0, len(program.Statements))}

	for _, stmt := range program.Statements {
		imp, ok := stmt.(*ast.ImportStatement)
		if !ok {
			out.Statements = append(out.Statements, stmt)
			continue
		}
		if imp.Path == nil || !isFileModulePath(imp.Path.Value) {
			// Native module: leave it for the AST fallback to bind.
			out.Statements = append(out.Statements, stmt)
			continue
		}

		module, err := ResolveModuleSource(imp.Path.Value, sourceDir)
		if err != nil {
			return nil, err
		}
		key := module.Canonical
		if key == "" {
			key = module.Filename
		}

		for _, active := range stack {
			if active == key {
				chain := append(append([]string{}, stack...), key)
				return nil, fmt.Errorf("E0301: circular dependency detected: %s", strings.Join(chain, " -> "))
			}
		}
		if visited[key] {
			if imp.Alias != nil {
				if names, ok := exports[key]; ok && len(names) > 0 {
					out.Statements = append(out.Statements, aliasHash(imp, names))
				}
			}
			continue
		}
		visited[key] = true

		modProg, err := parseModuleSource(module.Source, module.Filename)
		if err != nil {
			return nil, err
		}
		names := moduleExportNames(modProg)
		exports[key] = names

		inlined, err := inlineProgram(modProg, filepath.Dir(module.Filename), visited, exports, append(stack, key))
		if err != nil {
			return nil, err
		}
		out.Statements = append(out.Statements, inlined.Statements...)

		if imp.Alias != nil && len(names) > 0 {
			out.Statements = append(out.Statements, aliasHash(imp, names))
		}
	}

	return out, nil
}

func isFileModulePath(path string) bool {
	path = strings.TrimSpace(path)
	return strings.HasPrefix(path, ".") || strings.HasPrefix(path, "/") || strings.HasSuffix(path, ".nil")
}

// moduleExportNames lists the top-level values an `as M` import can reach.
func moduleExportNames(program *ast.Program) []string {
	if program == nil {
		return nil
	}
	var names []string
	for _, stmt := range program.Statements {
		switch s := stmt.(type) {
		case *ast.LetStatement:
			if s.Name != nil && s.Name.Value != "" {
				names = append(names, s.Name.Value)
			}
		case *ast.ExpressionStatement:
			if fn, ok := s.Expression.(*ast.FunctionLiteral); ok && fn.Name != "" {
				names = append(names, fn.Name)
			}
		}
	}
	return names
}

// aliasHash builds `let M = {"foo": foo, ...}` for an aliased module import.
func aliasHash(imp *ast.ImportStatement, names []string) ast.Statement {
	tok := imp.Token
	hash := &ast.HashLiteral{
		Token: token.Token{Type: token.LBRACE, Literal: "{"},
		Pairs: make(map[ast.Expression]ast.Expression, len(names)),
	}
	for _, name := range names {
		key := &ast.StringLiteral{Token: tok, Value: name}
		val := &ast.Identifier{Token: tok, Value: name}
		hash.Pairs[key] = val
		hash.OrderedPairs = append(hash.OrderedPairs, ast.HashPairExpr{Key: key, Value: val})
	}
	return &ast.LetStatement{
		Token: tok,
		Name:  &ast.Identifier{Token: tok, Value: imp.Alias.Value},
		Value: hash,
	}
}

// programHasNativeImports reports whether any native module import is left after
// file modules have been expanded.
func programHasNativeImports(program *ast.Program) bool {
	if program == nil {
		return false
	}
	for _, stmt := range program.Statements {
		if imp, ok := stmt.(*ast.ImportStatement); ok {
			if imp.Path == nil || !isFileModulePath(imp.Path.Value) {
				return true
			}
		}
	}
	return false
}
