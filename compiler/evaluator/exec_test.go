package evaluator

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/joysriramsarkar/nilLang/compiler/object"
)

// TestExecTimeoutKillsAChildThatNeverExits pins the difference between a
// wall-clock deadline outside the evaluator and one that can reach a blocking
// host call: the external deadline cannot interrupt cmd.Run, so exec owns its
// own context.
func TestExecTimeoutKillsAChildThatNeverExits(t *testing.T) {
	previous := execTimeout
	execTimeout = 50 * time.Millisecond
	defer func() { execTimeout = previous }()

	var args []object.Object
	if runtime.GOOS == "windows" {
		args = []object.Object{
			&object.String{Value: "cmd.exe"},
			&object.String{Value: "/c"},
			&object.String{Value: "ping -n 5 127.0.0.1 >nul"},
		}
	} else {
		args = []object.Object{
			&object.String{Value: "sh"},
			&object.String{Value: "-c"},
			&object.String{Value: "sleep 5"},
		}
	}

	result := Builtins["exec"].Fn(args...)
	if result.Type() != object.ERROR_OBJ {
		t.Fatalf("exec returned %#v, want an error", result)
	}
	if !strings.Contains(result.Inspect(), "timed out") {
		t.Fatalf("exec error %q does not mention the timeout", result.Inspect())
	}
}
