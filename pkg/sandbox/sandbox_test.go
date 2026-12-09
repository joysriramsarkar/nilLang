package sandbox

import (
	"strings"
	"testing"
)

func TestRunPassesASimpleSuite(t *testing.T) {
	response, err := Run(Request{
		SourceCode:    `fn double(n) { return n * 2; }`,
		Tests:         `assert(double(3) == 6, "double");`,
		TimeoutMillis: 5000,
		StepLimit:     1_000_000,
		MemoryLimit:   16 << 20,
		LiveHeapLimit: 16 << 20,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !response.Passed {
		t.Fatalf("a valid suite was refused: %s", response.Message)
	}
	if response.Executed != 1 {
		t.Fatalf("executed = %d, want 1", response.Executed)
	}
}

func TestRunDeniesFilesystemAccess(t *testing.T) {
	response, err := Run(Request{
		SourceCode:    `let seed = 1;`,
		Tests:         `let text = readFile("/etc/passwd"); assert(len(text) > 0);`,
		TimeoutMillis: 5000,
		StepLimit:     1_000_000,
		MemoryLimit:   16 << 20,
		LiveHeapLimit: 16 << 20,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if response.Passed {
		t.Fatal("the child read a host file without a Filesystem grant")
	}
	lowered := strings.ToLower(response.Message)
	if !strings.Contains(lowered, "capability") && !strings.Contains(lowered, "filesystem") {
		t.Fatalf("refusal does not mention the missing capability: %q", response.Message)
	}
}

func TestRunDeniesProcessExecution(t *testing.T) {
	response, err := Run(Request{
		SourceCode:    `let seed = 1;`,
		Tests:         `let code = exec("true"); assert(code == 0);`,
		TimeoutMillis: 5000,
		StepLimit:     1_000_000,
		MemoryLimit:   16 << 20,
		LiveHeapLimit: 16 << 20,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if response.Passed {
		t.Fatal("the child executed a host process without a Process grant")
	}
	lowered := strings.ToLower(response.Message)
	if !strings.Contains(lowered, "capability") && !strings.Contains(lowered, "process") {
		t.Fatalf("refusal does not mention the missing capability: %q", response.Message)
	}
}

func TestRunTimesOutARunawaySuite(t *testing.T) {
	response, err := Run(Request{
		SourceCode:    `fn spin() { let i = 0; while (true) { i = i + 1; } }`,
		Tests:         `spin(); assert(true);`,
		TimeoutMillis: 100,
		StepLimit:     100_000_000,
		MemoryLimit:   16 << 20,
		LiveHeapLimit: 16 << 20,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if response.Passed {
		t.Fatal("a non-terminating suite was reported as passing")
	}
	if !response.TimedOut {
		t.Fatalf("timed_out = false, message = %q", response.Message)
	}
}

func TestRunRejectsAnOversizedRequestBeforeStarting(t *testing.T) {
	request := Request{Tests: strings.Repeat("x", MaxRequestBytes+1)}
	if _, err := Run(request); err == nil {
		t.Fatal("an oversized request was accepted")
	}
}
