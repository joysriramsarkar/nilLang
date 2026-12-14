package conformance

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/joysriramsarkar/nilLang/compiler/compiler"
	"github.com/joysriramsarkar/nilLang/compiler/evaluator"
	"github.com/joysriramsarkar/nilLang/compiler/frontend"
	"github.com/joysriramsarkar/nilLang/compiler/object"
	"github.com/joysriramsarkar/nilLang/compiler/vm"
)

// shared-v1.json is copied byte-for-byte into Alap and the OnuronOS Rust
// runtime. The digest pins all three runners to the same semantic contract.
//
//go:embed shared-v1.json
var sharedV1JSON []byte

const sharedV1SHA256 = "d666fa8f42751fb933815bf0dd7e65ec2e570d0b6b9b9126194503a9d3d5252a"

type sharedV1Suite struct {
	Version int `json:"version"`
	Cases   []struct {
		Name       string `json:"name"`
		Expression string `json:"expression"`
		Expected   string `json:"expected"`
	} `json:"cases"`
}

func TestSharedV1Conformance(t *testing.T) {
	if got := fmt.Sprintf("%x", sha256.Sum256(sharedV1JSON)); got != sharedV1SHA256 {
		t.Fatalf("shared-v1 fixture drifted: sha256=%s want=%s", got, sharedV1SHA256)
	}
	var suite sharedV1Suite
	if err := json.Unmarshal(sharedV1JSON, &suite); err != nil {
		t.Fatal(err)
	}
	if suite.Version != 1 || len(suite.Cases) == 0 {
		t.Fatalf("invalid shared-v1 suite: version=%d cases=%d", suite.Version, len(suite.Cases))
	}

	for _, tc := range suite.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			source := fmt.Sprintf("let shared_result = %s; shared_result;", tc.Expression)
			checked := frontend.Check(source, frontend.Options{})
			if !checked.OK {
				t.Fatalf("frontend rejected shared case: %s", checked.ErrSummary())
			}

			evalValue := evaluator.Eval(checked.Lowered, object.NewEnvironment())
			if got := objectToNative(evalValue); !valuesEqual(got, tc.Expected) {
				t.Fatalf("evaluator got %v (%T), want %q", got, got, tc.Expected)
			}

			c := compiler.New()
			if err := c.Compile(checked.Lowered); err != nil {
				t.Fatal(err)
			}
			machine := vm.New(c.Bytecode())
			if err := machine.Run(); err != nil {
				t.Fatal(err)
			}
			if got := objectToNative(machine.LastPoppedStackElem()); !valuesEqual(got, tc.Expected) {
				t.Fatalf("VM got %v (%T), want %q", got, got, tc.Expected)
			}
		})
	}
}
