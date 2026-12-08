package main

import (
	"strings"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/capability"
	"github.com/joysriramsarkar/nilLang/compiler/compiler"
	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/pkg/bundle"
)

func TestParseAndCheckRejectsInvalidSourceBeforeEvaluation(t *testing.T) {
	_, syntaxErrors, typeErrors := parseAndCheck("missing = 1;", nil)
	if len(syntaxErrors) != 0 {
		t.Fatalf("expected type error, got syntax errors: %v", syntaxErrors)
	}
	if len(typeErrors) == 0 {
		t.Fatal("expected undeclared assignment to fail type checking")
	}
	if !strings.Contains(typeErrors[0], "E0102") {
		t.Fatalf("expected E0102, got: %v", typeErrors)
	}
}

func TestParseAndCheckAcceptsValidSource(t *testing.T) {
	_, syntaxErrors, typeErrors := parseAndCheck("let answer = 40 + 2; answer;", nil)
	if len(syntaxErrors) != 0 || len(typeErrors) != 0 {
		t.Fatalf("valid source rejected: syntax=%v type=%v", syntaxErrors, typeErrors)
	}
}

func TestBundlePermissionsFailClosed(t *testing.T) {
	if got := bundlePermissions(nil); len(got) != 0 {
		t.Fatalf("nil manifest must grant nothing, got %v", got)
	}

	empty := bundle.NewManifest("app", "0.1.0", "")
	if got := bundlePermissions(empty); len(got) != 0 {
		t.Fatalf("manifest without permissions must grant nothing, got %v", got)
	}

	declared := bundle.NewManifest("app", "0.1.0", "")
	declared.Permissions = []string{"stdout"}
	got := bundlePermissions(declared)
	if len(got) != 1 || got[0] != "stdout" {
		t.Fatalf("expected declared permissions, got %v", got)
	}

	// The caller must not be able to mutate the manifest through the slice.
	got[0] = "filesystem"
	if declared.Permissions[0] != "stdout" {
		t.Fatal("bundlePermissions returned a slice aliasing the manifest")
	}
}

func TestParseAndCheckEnforcesGrantedCapabilities(t *testing.T) {
	// A `requires` clause is a static claim, and the front end must see the
	// bundle's grants or every such function is reported as ungranted.
	source := `fn shout() requires "stdout" { puts("hi"); } shout();`

	_, syntaxErrors, typeErrors := parseAndCheck(source, nil)
	if len(syntaxErrors) != 0 {
		t.Fatalf("unexpected syntax errors: %v", syntaxErrors)
	}
	if len(typeErrors) == 0 {
		t.Fatal("expected an ungranted `requires` clause to be rejected")
	}
	if !strings.Contains(strings.Join(typeErrors, " "), "E0201") {
		t.Fatalf("expected E0201 capability denial, got: %v", typeErrors)
	}

	_, syntaxErrors, typeErrors = parseAndCheck(source, []string{"stdout"})
	if len(syntaxErrors) != 0 || len(typeErrors) != 0 {
		t.Fatalf("declared capability still rejected: syntax=%v type=%v", syntaxErrors, typeErrors)
	}
}

func TestRunBytecodeEnforcesBundlePermissions(t *testing.T) {
	bytecode := compileForTest(t, `puts("hello");`)

	err := runBytecode(bytecode, nil)
	if err == nil {
		t.Fatal("expected a gated native call to be refused without permissions")
	}
	if _, denied := capability.AsDenied(err); !denied {
		t.Fatalf("expected a capability denial, got: %v", err)
	}

	if err := runBytecode(compileForTest(t, `puts("hello");`), []string{"stdout"}); err != nil {
		t.Fatalf("declared permission still denied: %v", err)
	}
}

func compileForTest(t *testing.T, source string) *compiler.Bytecode {
	t.Helper()

	res := frontend.Check(source, frontend.Options{})
	if len(res.ParseErrors) > 0 {
		t.Fatalf("parse errors: %v", res.ParseErrors)
	}
	if !res.OK {
		t.Fatalf("type errors: %v", res.Diagnostics)
	}

	comp := compiler.New()
	if err := comp.Compile(res.Program); err != nil {
		t.Fatalf("compile: %v", err)
	}
	return comp.Bytecode()
}
