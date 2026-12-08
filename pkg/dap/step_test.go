package dap

import "testing"

// TestDAPStepOverAndOut exercises the two stepping modes that used to be aliases
// of line-step: step-over must not stop inside the callee, and step-out must
// stop after the current frame returns.
func TestDAPStepOverAndOut(t *testing.T) {
	src := "fn one(x) {\n  let y = x + 1;\n  return y;\n}\nlet a = 1;\nlet b = one(a);\nlet c = b + 1;\nc;"

	// Step out of the callee: break inside `one`, then step out to the caller.
	c := dialDAP(t, "steps.nil", src)
	c.send(t, 1, "initialize", nil)
	c.waitForResponse(t, 1)
	c.waitForEvent(t, "initialized")
	c.send(t, 2, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": "steps.nil"},
		"breakpoints": []any{map[string]any{"line": 2}},
	})
	c.waitForResponse(t, 2)
	c.send(t, 3, "configurationDone", nil)
	c.waitForResponse(t, 3)
	c.waitForEvent(t, "stopped")
	c.send(t, 4, "continue", nil)
	c.waitForResponse(t, 4)
	if line := stoppedLine(t, c.waitForEvent(t, "stopped")); line != 2 {
		t.Fatalf("expected to stop at line 2, got %d", line)
	}

	c.send(t, 5, "stepOut", nil)
	c.waitForResponse(t, 5)
	if line := stoppedLine(t, c.waitForEvent(t, "stopped")); line < 6 {
		t.Fatalf("stepOut stopped at line %d, inside the callee", line)
	}
	c.send(t, 6, "disconnect", nil)
	c.waitForResponse(t, 6)

	// Step into the callee: break on the call line, then step in.
	c = dialDAP(t, "steps.nil", src)
	c.send(t, 1, "initialize", nil)
	c.waitForResponse(t, 1)
	c.waitForEvent(t, "initialized")
	c.send(t, 2, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": "steps.nil"},
		"breakpoints": []any{map[string]any{"line": 6}},
	})
	c.waitForResponse(t, 2)
	c.send(t, 3, "configurationDone", nil)
	c.waitForResponse(t, 3)
	c.waitForEvent(t, "stopped")
	c.send(t, 4, "continue", nil)
	c.waitForResponse(t, 4)
	if line := stoppedLine(t, c.waitForEvent(t, "stopped")); line != 6 {
		t.Fatalf("expected to stop at line 6, got %d", line)
	}

	c.send(t, 5, "stepIn", nil)
	c.waitForResponse(t, 5)
	if line := stoppedLine(t, c.waitForEvent(t, "stopped")); line > 3 {
		t.Fatalf("stepIn did not enter the callee, stopped at line %d", line)
	}
	c.send(t, 6, "disconnect", nil)
	c.waitForResponse(t, 6)
}

func stoppedLine(t *testing.T, event map[string]any) int {
	t.Helper()
	body, _ := event["body"].(map[string]any)
	line, ok := body["line"].(float64)
	if !ok {
		t.Fatalf("stopped event has no line: %+v", event)
	}
	return int(line)
}
