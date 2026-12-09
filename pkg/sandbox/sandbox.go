// Package sandbox runs a Verified-Novelty proposal's tests in an isolated child
// process.
//
// # Why a child process and not a goroutine
//
// A goroutine shares the process with the verifier: a panic, an out-of-memory
// kill, or a native call that ignores the evaluator's cancellation checks takes
// the whole verifier with it. The child boundary converts each of those into an
// exit status the parent can report.
//
// # Why re-exec instead of a separate binary
//
// The sandbox has to be present in whatever binary embeds it: the `nil` CLI, a
// test binary, an Alap server. os.Executable() is that binary, so the parent
// re-executes itself with an environment marker and an init hook in this package
// runs the child side before main. A separate helper binary would have to be
// installed next to every embedder, and a missing helper would turn a security
// feature into a runtime error.
//
// # What the child inherits
//
// A fresh temporary working directory and a minimal environment. The capability
// gate is the verifier allowlist, re-applied in the child rather than trusted
// from the parent. Unix additionally gets resource limits and (on Linux) a
// seccomp filter; Windows gets a Job Object. The parent always enforces its own
// wall-clock deadline and kills the process tree if the child ignores it.
package sandbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// childEnv marks the re-executed child. It is set only by Run.
const childEnv = "NILLANG_SANDBOX_CHILD"

// parentGrace is added to the child's own deadline. The child reports a timeout
// cleanly first; this is the backstop for a child that is blocked somewhere the
// in-child timer cannot reach.
const parentGrace = 5 * time.Second

// MaxRequestBytes bounds the source and test text before either is parsed.
// Parsing an unbounded string is itself an allocation the child cannot undo.
const MaxRequestBytes = 4 << 20

// Request is everything the child needs to run one proposal's suite.
type Request struct {
	SourceCode   string   `json:"source_code"`
	Tests        string   `json:"tests"`
	Capabilities []string `json:"capabilities,omitempty"`

	TimeoutMillis int64  `json:"timeout_millis"`
	StepLimit     uint64 `json:"step_limit,omitempty"`
	MemoryLimit   uint64 `json:"memory_limit,omitempty"`
	LiveHeapLimit uint64 `json:"live_heap_limit,omitempty"`
}

// Response is the child's report. An empty Message with Passed false is a bug
// in the child, not a verdict.
type Response struct {
	Passed       bool   `json:"passed"`
	Message      string `json:"message,omitempty"`
	Executed     int64  `json:"executed,omitempty"`
	TimedOut     bool   `json:"timed_out,omitempty"`
	HeapExceeded bool   `json:"heap_exceeded,omitempty"`
	Panicked     bool   `json:"panicked,omitempty"`
}

// Run executes req in a sandboxed child and returns its verdict.
//
// A failure to start the child is returned as an error, never as a passing
// verdict. The verifier's caller decides which stage that becomes; the default
// in the oracle is a stage-4 refusal.
func Run(req Request) (Response, error) {
	if len(req.SourceCode)+len(req.Tests) > MaxRequestBytes {
		return Response{}, fmt.Errorf("sandbox: request is %d bytes, limit is %d",
			len(req.SourceCode)+len(req.Tests), MaxRequestBytes)
	}
	if req.TimeoutMillis <= 0 {
		req.TimeoutMillis = 30_000
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return Response{}, fmt.Errorf("sandbox: encode request: %w", err)
	}

	executable, err := os.Executable()
	if err != nil {
		return Response{}, fmt.Errorf("sandbox: locate current binary: %w", err)
	}

	workDir, err := os.MkdirTemp("", "nil-sandbox-")
	if err != nil {
		return Response{}, fmt.Errorf("sandbox: create working directory: %w", err)
	}
	defer os.RemoveAll(workDir)

	cmd := exec.Command(executable)
	cmd.Dir = workDir
	cmd.Env = childEnvironment(workDir)
	cmd.Stdin = bytes.NewReader(payload)

	stdout := &cappedBuffer{limit: 1 << 20}
	stderr := &cappedBuffer{limit: 16 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	configureCommand(cmd)

	if err := cmd.Start(); err != nil {
		return Response{}, fmt.Errorf("sandbox: start child: %w", err)
	}

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()

	deadline := time.NewTimer(time.Duration(req.TimeoutMillis)*time.Millisecond + parentGrace)
	defer deadline.Stop()

	select {
	case err := <-waited:
		var response Response
		if decodeErr := json.Unmarshal(stdout.Bytes(), &response); decodeErr != nil {
			return Response{}, fmt.Errorf("sandbox: child produced no verdict (err=%v, stderr=%s)",
				err, strings.TrimSpace(stderr.String()))
		}
		if err != nil {
			return Response{}, fmt.Errorf("sandbox: child exited with %v: %s", err,
				strings.TrimSpace(stderr.String()))
		}
		return response, nil

	case <-deadline.C:
		killTree(cmd)
		<-waited
		return Response{
			Passed:   false,
			TimedOut: true,
			Message:  fmt.Sprintf("Sandboxed test execution exceeded %dms", req.TimeoutMillis),
		}, nil
	}
}

// childEnvironment is deliberately small: no inherited secrets, no user paths,
// and a working directory that is empty and removed afterwards.
func childEnvironment(workDir string) []string {
	env := []string{
		childEnv + "=1",
		"HOME=" + workDir,
		"TMPDIR=" + workDir,
		"TMP=" + workDir,
		"TEMP=" + workDir,
		"LANG=C",
		"LC_ALL=C",
		// An empty PATH keeps the child from resolving a helper it should not
		// run; Process is denied by capability as well.
		"PATH=",
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		env = append(env, "SystemRoot="+root, "windir="+root)
	}
	return env
}

// cappedBuffer keeps a bounded tail of what a child writes. stderr is untrusted
// text and may be as large as the program wants to make it.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	written := len(p)
	if b.limit <= 0 {
		return written, nil
	}
	room := b.limit - b.buf.Len()
	if room <= 0 {
		return written, nil
	}
	if len(p) > room {
		p = p[:room]
	}
	_, _ = b.buf.Write(p)
	return written, nil
}

func (b *cappedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *cappedBuffer) String() string { return b.buf.String() }
