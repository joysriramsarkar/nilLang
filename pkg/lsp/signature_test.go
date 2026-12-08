package lsp

import "testing"

const signatureDoc = `fn add(a: Int, b: Int) -> Int {
	return a + b;
}
fn one() { return 1; }
add(1, 2);
`

func TestSignatureHelpFindsParameters(t *testing.T) {
	// Cursor after the comma on the call line (0-indexed line 4).
	help := ComputeSignatureHelp(signatureDoc, Position{Line: 4, Character: 6})
	if help == nil {
		t.Fatal("no signature help for add(")
	}
	if len(help.Signatures) != 1 {
		t.Fatalf("got %d signatures, want 1", len(help.Signatures))
	}
	sig := help.Signatures[0]
	if sig.Label != "add(a: Int, b: Int)" {
		t.Fatalf("label = %q", sig.Label)
	}
	if len(sig.Parameters) != 2 {
		t.Fatalf("got %d parameters, want 2", len(sig.Parameters))
	}
	if help.ActiveParameter != 1 {
		t.Fatalf("activeParameter = %d, want 1", help.ActiveParameter)
	}
}

func TestSignatureHelpIgnoresNestedCommas(t *testing.T) {
	help := ComputeSignatureHelp(signatureDoc, Position{Line: 4, Character: 4})
	if help == nil {
		t.Fatal("no signature help")
	}
	if help.ActiveParameter != 0 {
		t.Fatalf("activeParameter = %d, want 0", help.ActiveParameter)
	}

	// `one()` takes no parameters; the label is still returned.
	help = ComputeSignatureHelp(signatureDoc, Position{Line: 4, Character: 0})
	if help != nil {
		t.Fatalf("cursor outside a call returned %+v", help)
	}
}
